package execution

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	domain "github.com/Juampi095/Orkestria/backend/internal/domain/execution"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

// AITimeout acota cada llamada al modelo. Es menor que MaxNodeDuration a
// propósito: así un modelo lento termina como ai_timeout, un error del nodo
// que el usuario entiende, y no como un corte del motor.
const AITimeout = 25 * time.Second

// Errores que devuelve un AIProvider, para clasificar el fallo del nodo. Un
// timeout es context.DeadlineExceeded, y cualquier otro error se trata como
// una falla pasajera del proveedor.
var (
	// ErrAIRateLimited: se agotó la cuota o el límite de pedidos.
	ErrAIRateLimited = errors.New("AI provider rate limit reached")
	// ErrAIRejected: el proveedor rechazó el pedido y lo volvería a rechazar
	// (credencial inválida, modelo inexistente, contenido bloqueado).
	ErrAIRejected = errors.New("AI provider rejected the request")
	// ErrAIInvalidAnswer: el modelo respondió, pero sin un resultado completo
	// (se cortó por el límite de salida o vino vacío).
	ErrAIInvalidAnswer = errors.New("AI provider returned an unusable answer")
)

// AIProvider es el modelo que usan los nodos ai.* (ADR-007). Classify y
// Extract devuelven la respuesta cruda del modelo, que tiene que ser JSON: es
// entrada no confiable y la valida el dominio (ParseResult), con las mismas
// reglas para todos los proveedores.
type AIProvider interface {
	// Info identifica qué responde: queda en el historial de cada nodo, para
	// distinguir una respuesta simulada de una real.
	Info() AIModel
	Classify(ctx context.Context, task workflow.ClassifyTask) ([]byte, error)
	Extract(ctx context.Context, task workflow.ExtractTask) ([]byte, error)
}

// AIModel identifica al proveedor y al modelo.
type AIModel struct {
	Provider string
	Model    string
}

// Códigos de error de un nodo ai.*.
const (
	CodeAITimeout       = "ai_timeout"
	CodeAIRateLimited   = "ai_rate_limited"
	CodeAIRejected      = "ai_rejected"
	CodeAIUnavailable   = "ai_unavailable"
	CodeAIInvalidOutput = "ai_invalid_output"
)

func (e *Engine) runClassify(ctx context.Context, c domain.Claim, node workflow.Node, out workflow.Outputs) (nodeResult, error) {
	task, err := workflow.EvaluateClassify(node.Config, out)
	if err != nil {
		return nodeResult{}, evaluationFailure(err)
	}
	return runAI(ctx, e, c, task.Input,
		func(ctx context.Context) ([]byte, error) { return e.deps.AI.Classify(ctx, task) }, task.ParseResult)
}

func (e *Engine) runExtract(ctx context.Context, c domain.Claim, node workflow.Node, out workflow.Outputs) (nodeResult, error) {
	task, err := workflow.EvaluateExtract(node.Config, out)
	if err != nil {
		return nodeResult{}, evaluationFailure(err)
	}
	return runAI(ctx, e, c, task.Input,
		func(ctx context.Context) ([]byte, error) { return e.deps.AI.Extract(ctx, task) }, task.ParseResult)
}

// runAI es lo común a los nodos de IA: llamar al modelo con un tope de tiempo,
// clasificar el fallo y validar la respuesta. La entrada guardada es el texto
// que se mandó y qué modelo respondió, también cuando falla.
func runAI[T any](
	ctx context.Context, e *Engine, c domain.Claim, input string,
	call func(context.Context) ([]byte, error), parse func([]byte) (T, error),
) (nodeResult, error) {
	model := e.deps.AI.Info()
	result := nodeResult{
		input: map[string]any{"provider": model.Provider, "model": model.Model, "input": input},
		port:  workflow.PortNext,
	}

	callCtx, cancel := context.WithTimeout(ctx, AITimeout)
	defer cancel()
	raw, err := call(callCtx)
	if err != nil {
		// Igual que en runHTTP: si se cortó el contexto del nodo, el fallo no
		// es del proveedor y decide el motor según la causa.
		if ctx.Err() != nil {
			return result, fmt.Errorf("AI call interrupted: %w", ctx.Err())
		}
		nodeErr := aiFailure(err)
		// La causa va al log, que es del operador. Los proveedores no incluyen
		// el prompt ni la credencial en sus errores.
		e.logAIFailure(ctx, c, nodeErr, err)
		return result, nodeErr
	}
	output, err := parse(raw)
	if err != nil {
		// Permanente (spec §9.2): reintentar gasta otra llamada sin ninguna
		// garantía de que la respuesta sea válida.
		nodeErr := domain.PermanentError(CodeAIInvalidOutput, "the model returned an invalid result: %s", err)
		e.logAIFailure(ctx, c, nodeErr, err)
		return result, nodeErr
	}
	result.output = output
	return result, nil
}

func (e *Engine) logAIFailure(ctx context.Context, c domain.Claim, nodeErr *domain.NodeError, cause error) {
	e.deps.Logger.WarnContext(ctx, "AI node failed",
		slog.String("execution_id", c.Execution.ID),
		slog.String("node_id", c.NodeID),
		slog.String("node_execution_id", c.NodeExecutionID),
		slog.Int("attempt", c.Attempt),
		slog.String("error_code", nodeErr.Code),
		slog.Any("error", cause))
}

// aiFailure clasifica un error de AIProvider. Repetir una llamada al modelo no
// tiene efectos en el exterior, así que todo lo pasajero se reintenta.
func aiFailure(err error) *domain.NodeError {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return domain.RetryableError(CodeAITimeout, "the AI provider did not answer within %s", AITimeout)
	case errors.Is(err, ErrAIRateLimited):
		return domain.RetryableError(CodeAIRateLimited, "the AI provider's request limit was reached")
	case errors.Is(err, ErrAIRejected):
		return domain.PermanentError(CodeAIRejected, "the AI provider rejected the request")
	case errors.Is(err, ErrAIInvalidAnswer):
		return domain.PermanentError(CodeAIInvalidOutput, "the model did not return a complete answer")
	default:
		return domain.RetryableError(CodeAIUnavailable, "the AI provider could not be reached or failed")
	}
}
