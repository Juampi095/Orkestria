package execution

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	domain "github.com/Juampi095/Orkestria/backend/internal/domain/execution"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

// Límites del motor (spec §5.6 y decisión D2).
const (
	// LeaseDuration es cuánto tiempo un worker es dueño del job que tomó. Es
	// fijo y sin heartbeat: ningún nodo tarda más de 30 s.
	LeaseDuration = 60 * time.Second
	// MaxRuntime es la duración máxima de una ejecución, contada desde que un
	// worker tomó su trigger (el tiempo en cola antes de empezar no cuenta).
	MaxRuntime = 10 * time.Minute
	// MaxNodeDuration acota cuánto corre un nodo, lecturas incluidas: el
	// mayor timeout de un nodo es AITimeout (25 s), y el margen hasta
	// LeaseDuration queda para registrar el resultado antes de que otro
	// worker pueda retomar el job.
	MaxNodeDuration = 30 * time.Second
	// CancelPollInterval es cada cuánto un nodo con I/O revisa si se pidió
	// cancelar su ejecución (decisión D3 de M3). Es lo que tarda, como mucho,
	// en cortarse un request en curso.
	CancelPollInterval = 2 * time.Second
)

// errCancelRequested es la causa con la que se corta el contexto de un nodo
// cuando se pide cancelar su ejecución mientras corre.
var errCancelRequested = errors.New("execution cancellation requested")

// Códigos de error que produce el motor; quedan en el historial del nodo.
const (
	CodeExecutionTimeout      = "execution_timeout"
	CodeUnsupportedNode       = "unsupported_node"
	CodeInternalError         = "internal_error"
	CodeInvalidDefinition     = "invalid_definition"
	CodeInvalidTriggerPayload = "invalid_trigger_payload"
)

// JobQueue es la cola durable de jobs vista desde el motor. Las escrituras
// sobre un job tomado devuelven domain.ErrLeaseLost si el worker ya no es su
// dueño.
type JobQueue interface {
	// Claim devuelve nil si no hay trabajo disponible.
	Claim(ctx context.Context, workerID string, now, leaseUntil time.Time) (*domain.Claim, error)
	Complete(ctx context.Context, c domain.Claim, done domain.Completion) error
	Fail(ctx context.Context, c domain.Claim, f domain.Failure) error
	// CancelClaimed cierra como cancelado el nodo de un job tomado cuya
	// ejecución tiene una cancelación pendiente. input nil conserva el que ya
	// tenía el nodo.
	CancelClaimed(ctx context.Context, c domain.Claim, input json.RawMessage, now time.Time) error
	// ExecutionStatus lee el estado actual de una ejecución, sin bloquearla.
	ExecutionStatus(ctx context.Context, executionID string) (domain.Status, error)
	SucceededOutputs(ctx context.Context, executionID string) (map[string]json.RawMessage, error)
	// RecoverExpiredLeases devuelve a la cola, o falla, hasta limit jobs cuyo
	// lease venció; devuelve cuántos recuperó.
	RecoverExpiredLeases(ctx context.Context, now time.Time, maxAttempts, limit int) (int, error)
}

// EngineDependencies agrupa lo que necesita el motor. WorkerID identifica al
// worker en los leases; Now y Jitter se inyectan para tests deterministas
// (Jitter devuelve un valor en [0, 1)). CancelPoll en cero vale
// CancelPollInterval; los tests lo achican para no esperar. Logger recibe lo
// que sirve para diagnosticar pero no va al historial (por ejemplo la causa de
// red de un action.http); nil lo descarta.
type EngineDependencies struct {
	Queue      JobQueue
	Versions   VersionReader
	HTTP       HTTPClient
	AI         AIProvider
	WorkerID   string
	Now        func() time.Time
	Jitter     func() float64
	CancelPoll time.Duration
	Logger     *slog.Logger
}

// Engine procesa los nodos de la cola, de a un job por llamada (spec §5.4).
// No guarda estado entre llamadas: varios Engine con distinto WorkerID pueden
// trabajar en paralelo sobre la misma cola.
type Engine struct {
	deps EngineDependencies
}

func NewEngine(deps EngineDependencies) *Engine {
	if deps.CancelPoll <= 0 {
		deps.CancelPoll = CancelPollInterval
	}
	if deps.Logger == nil {
		deps.Logger = slog.New(slog.DiscardHandler)
	}
	return &Engine{deps: deps}
}

// ProcessNext toma un job y procesa su nodo. Devuelve false si no había
// trabajo. Un error con true indica que el job se tomó pero algo falló al
// procesarlo o al registrar el resultado (por ejemplo domain.ErrLeaseLost):
// el job no se pierde, porque el reaper lo recupera cuando vence el lease.
func (e *Engine) ProcessNext(ctx context.Context) (bool, error) {
	now := e.deps.Now()
	claim, err := e.deps.Queue.Claim(ctx, e.deps.WorkerID, now, now.Add(LeaseDuration))
	if err != nil {
		return false, fmt.Errorf("claim job: %w", err)
	}
	if claim == nil {
		return false, nil
	}
	return true, e.processRecovering(ctx, *claim, now)
}

// processRecovering convierte un panic al procesar el nodo en un fallo
// internal_error reintentable, igual que cualquier falla de infraestructura.
// Sin esto el job quedaría tomado hasta que venza el lease y un panic
// determinista recién fallaría la ejecución después de tres leases. El valor y
// el stack van al error que se loguea, nunca al historial que ve el usuario.
// Si el panic viene de la propia escritura del fallo, el recover del worker
// es la última red.
func (e *Engine) processRecovering(ctx context.Context, c domain.Claim, claimedAt time.Time) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = e.failInternal(ctx, c, fmt.Errorf("node %s panicked: %v\n%s", c.NodeID, v, debug.Stack()))
		}
	}()
	return e.process(ctx, c, claimedAt)
}

func (e *Engine) process(ctx context.Context, c domain.Claim, claimedAt time.Time) error {
	if c.Execution.Status == domain.StatusCancelRequested {
		// La cancelación se pidió mientras el nodo esperaba: no se ejecuta.
		return e.cancel(ctx, c, nil)
	}
	if started := c.Execution.StartedAt; started != nil && claimedAt.Sub(*started) >= MaxRuntime {
		return e.fail(ctx, c, nil, domain.PermanentError(CodeExecutionTimeout,
			"the execution exceeded its maximum runtime of %s", MaxRuntime), domain.DefaultMaxAttempts)
	}

	s, err := e.run(ctx, c)
	var nodeErr *domain.NodeError
	switch {
	case err == nil:
		done := domain.Completion{Input: s.input, Output: s.output, Next: s.next, Now: e.deps.Now()}
		err := e.deps.Queue.Complete(ctx, c, done)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, domain.ErrLeaseLost):
			return fmt.Errorf("complete node %s: %w", c.NodeID, err)
		default:
			// No se pudo guardar el resultado: se registra como fallo en vez de
			// dejar el job trabado hasta que venza el lease.
			return e.failInternal(ctx, c, fmt.Errorf("complete node %s: %w", c.NodeID, err))
		}
	case errors.Is(err, errCancelRequested):
		// Se cortó en vuelo: no es un fallo del nodo ni del motor.
		return e.cancel(ctx, c, s.input)
	case errors.As(err, &nodeErr):
		return e.fail(ctx, c, s.input, nodeErr, s.maxAttempts)
	default:
		return e.failInternal(ctx, c, fmt.Errorf("process node %s: %w", c.NodeID, err))
	}
}

// cancel cierra el nodo como cancelado. input es lo que el nodo llegó a usar
// (en un action.http, el request que se mandó), o nil si no empezó.
func (e *Engine) cancel(ctx context.Context, c domain.Claim, input json.RawMessage) error {
	if err := e.deps.Queue.CancelClaimed(ctx, c, input, e.deps.Now()); err != nil {
		return fmt.Errorf("cancel node %s: %w", c.NodeID, err)
	}
	return nil
}

// failInternal registra una falla de infraestructura, no del nodo: se
// reintenta con el backoff normal. El detalle no va al historial (lo ve el
// usuario); vuelve al llamador para que lo registre en los logs.
func (e *Engine) failInternal(ctx context.Context, c domain.Claim, cause error) error {
	internal := domain.RetryableError(CodeInternalError, "the engine could not process this node")
	if failErr := e.fail(ctx, c, nil, internal, domain.DefaultMaxAttempts); failErr != nil {
		return errors.Join(cause, failErr)
	}
	return cause
}

// reapBatch acota cuántos jobs recupera una pasada del reaper, para que una
// sola transacción larga no frene al resto de los workers.
const reapBatch = 100

// RecoverExpiredLeases recupera los jobs de workers que dejaron de responder
// (spec §5.4, paso 9). Cada recuperación cuenta como un intento (decisión D3).
func (e *Engine) RecoverExpiredLeases(ctx context.Context) (int, error) {
	n, err := e.deps.Queue.RecoverExpiredLeases(ctx, e.deps.Now(), domain.DefaultMaxAttempts, reapBatch)
	if err != nil {
		return n, fmt.Errorf("recover expired leases: %w", err)
	}
	return n, nil
}

// fail registra el fallo de un intento y decide si se reintenta, con los
// intentos que admite el nodo.
func (e *Engine) fail(ctx context.Context, c domain.Claim, input json.RawMessage, nodeErr *domain.NodeError, maxAttempts int) error {
	f := domain.Failure{Input: input, Error: nodeErr, Now: e.deps.Now()}
	if domain.ShouldRetry(nodeErr, c.Attempt, maxAttempts) {
		retryAt := f.Now.Add(domain.RetryDelay(c.Attempt, e.deps.Jitter()))
		f.RetryAt = &retryAt
	}
	if err := e.deps.Queue.Fail(ctx, c, f); err != nil {
		return fmt.Errorf("record failure of node %s: %w", c.NodeID, err)
	}
	return nil
}

// step es el resultado de ejecutar un nodo. input nil se guarda como {}.
// input y maxAttempts valen también cuando el nodo falla.
type step struct {
	input       json.RawMessage
	output      json.RawMessage
	next        *domain.NextNode
	maxAttempts int
}

// run ejecuta el nodo del job y elige el nodo siguiente. Devuelve un
// *domain.NodeError si falló el nodo, u otro error si falló la infraestructura.
func (e *Engine) run(ctx context.Context, c domain.Claim) (step, error) {
	s := step{maxAttempts: domain.DefaultMaxAttempts}
	x := c.Execution
	version, err := e.deps.Versions.GetVersion(ctx, x.WorkspaceID, x.WorkflowID, x.WorkflowVersionID)
	if err != nil {
		return s, fmt.Errorf("read workflow version: %w", err)
	}
	def := version.Definition()
	node, ok := def.Node(c.NodeID)
	if !ok {
		return s, domain.PermanentError(CodeInvalidDefinition, "node %q is not in the workflow version", c.NodeID)
	}
	if n, ok := node.MaxAttemptsOverride(); ok {
		s.maxAttempts = n
	}

	nodeCtx, cancel := context.WithTimeout(ctx, MaxNodeDuration)
	defer cancel()
	if doesIO(node.Type) {
		var stop func()
		nodeCtx, stop = e.watchCancellation(nodeCtx, x.ID)
		defer stop()
	}
	r, runErr := e.runNode(nodeCtx, c, node)
	if s.input, err = encode(r.input); err != nil {
		return s, err
	}
	if runErr != nil {
		if errors.Is(context.Cause(nodeCtx), errCancelRequested) {
			// Lo que haya devuelto el runner es consecuencia del corte.
			return s, fmt.Errorf("node %s interrupted: %w", c.NodeID, errCancelRequested)
		}
		return s, runErr
	}
	if s.output, err = encode(r.output); err != nil {
		return s, err
	}
	if next, ok := def.Successor(node.ID, r.port); ok {
		s.next = &domain.NextNode{NodeID: next.ID, NodeType: string(next.Type)}
	}
	return s, nil
}

// doesIO dice si el nodo espera a un servicio externo y vale la pena poder
// cortarlo en vuelo. Los nodos puros terminan en milisegundos: se cancelan al
// cerrarse, como en M2.
func doesIO(t workflow.NodeType) bool {
	return t == workflow.NodeActionHTTP || t == workflow.NodeAIClassify || t == workflow.NodeAIExtract
}

// watchCancellation devuelve un contexto hijo de ctx que se corta con la causa
// errCancelRequested si alguien pide cancelar la ejecución mientras el nodo
// corre (spec §5.1). Revisa el estado cada CancelPoll. stop termina la
// vigilancia y espera a la goroutine, para que no sobreviva al nodo.
//
// Si una lectura del estado falla, el nodo sigue: se vuelve a mirar en el
// próximo intervalo y, en el peor caso, la cancelación se aplica al cerrar el
// nodo (Complete y Fail la respetan). Cortar el nodo por una falla de la base
// convertiría un problema pasajero en un request a medias.
func (e *Engine) watchCancellation(ctx context.Context, executionID string) (watched context.Context, stop func()) {
	watched, cancel := context.WithCancelCause(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(e.deps.CancelPoll)
		defer ticker.Stop()
		for {
			select {
			case <-watched.Done():
				return
			case <-ticker.C:
				st, err := e.deps.Queue.ExecutionStatus(watched, executionID)
				if err == nil && st == domain.StatusCancelRequested {
					cancel(errCancelRequested)
					return
				}
			}
		}
	}()
	return watched, func() {
		cancel(nil)
		<-done
	}
}

// nodeResult es lo que devuelve un runner: las entradas resueltas que vale la
// pena guardar (nil si ninguna), la salida y el puerto elegido.
type nodeResult struct {
	input  any
	output any
	port   workflow.Port
}

// runNode elige el runner según el tipo de nodo.
func (e *Engine) runNode(ctx context.Context, c domain.Claim, node workflow.Node) (nodeResult, error) {
	x := c.Execution
	switch node.Type {
	case workflow.NodeTriggerManual:
		return nodeResult{output: manualTriggerOutput(x), port: workflow.PortNext}, nil
	case workflow.NodeTriggerWebhook:
		output, err := webhookTriggerOutput(x)
		if err != nil {
			return nodeResult{}, err
		}
		return nodeResult{output: output, port: workflow.PortNext}, nil
	case workflow.NodeDataTransform:
		out, err := e.outputs(ctx, x.ID)
		if err != nil {
			return nodeResult{}, err
		}
		fields, err := workflow.EvaluateTransform(node.Config, out)
		if err != nil {
			return nodeResult{}, evaluationFailure(err)
		}
		// La salida ya son los valores resueltos: no se repiten como entrada.
		return nodeResult{output: fields, port: workflow.PortNext}, nil
	case workflow.NodeLogicCondition:
		out, err := e.outputs(ctx, x.ID)
		if err != nil {
			return nodeResult{}, err
		}
		result, err := workflow.EvaluateCondition(node.Config, out)
		if err != nil {
			return nodeResult{}, evaluationFailure(err)
		}
		port := workflow.PortFalse
		if result.Matched {
			port = workflow.PortTrue
		}
		return nodeResult{input: result.Operands, output: map[string]any{"matched": result.Matched}, port: port}, nil
	case workflow.NodeActionHTTP:
		out, err := e.outputs(ctx, x.ID)
		if err != nil {
			return nodeResult{}, err
		}
		return e.runHTTP(ctx, c, node, out)
	case workflow.NodeAIClassify:
		out, err := e.outputs(ctx, x.ID)
		if err != nil {
			return nodeResult{}, err
		}
		return e.runClassify(ctx, c, node, out)
	case workflow.NodeAIExtract:
		out, err := e.outputs(ctx, x.ID)
		if err != nil {
			return nodeResult{}, err
		}
		return e.runExtract(ctx, c, node, out)
	default:
		// Un tipo que está en el registry del dominio pero no acá: falla en
		// ese nodo, sin reintentos.
		return nodeResult{}, domain.PermanentError(CodeUnsupportedNode, "node type %s cannot run yet", node.Type)
	}
}

// outputs lee y decodifica las salidas de los nodos que ya terminaron bien.
// Como cada ejecución sigue un único camino del grafo, son todas ancestros
// del nodo actual.
func (e *Engine) outputs(ctx context.Context, executionID string) (workflow.Outputs, error) {
	raw, err := e.deps.Queue.SucceededOutputs(ctx, executionID)
	if err != nil {
		return nil, err
	}
	out := make(workflow.Outputs, len(raw))
	for nodeID, data := range raw {
		v, err := workflow.DecodeValue(data)
		if err != nil {
			return nil, fmt.Errorf("decode output of node %s: %w", nodeID, err)
		}
		out[nodeID] = v
	}
	return out, nil
}

// evaluationFailure convierte un error de evaluación (siempre permanente: la
// misma config con las mismas entradas falla igual) en el error del nodo.
func evaluationFailure(err error) error {
	var evalErr *workflow.EvaluationError
	if errors.As(err, &evalErr) {
		return domain.PermanentError(evalErr.Code, "%s", evalErr.Error())
	}
	return err
}

// receivedAt es el instante en que se aceptó el trigger, en RFC 3339.
func receivedAt(x domain.Execution) string {
	return x.CreatedAt.UTC().Format(time.RFC3339Nano)
}

// manualTriggerOutput arma la salida de trigger.manual (spec §4.2).
func manualTriggerOutput(x domain.Execution) map[string]any {
	return map[string]any{
		"payload":      x.TriggerPayload,
		"trigger_type": string(domain.TriggerManual),
		"received_at":  receivedAt(x),
	}
}

// webhookRequest es lo que se guarda como trigger_payload de una ejecución
// creada por un webhook: el request ya filtrado (decisión D8). Lo escribe
// StartFromWebhook y lo lee el trigger.webhook.
type webhookRequest struct {
	Body    json.RawMessage   `json:"body"`
	Query   map[string]string `json:"query"`
	Headers map[string]string `json:"headers"`
}

// webhookTriggerOutput arma la salida de trigger.webhook (spec §4.3).
func webhookTriggerOutput(x domain.Execution) (map[string]any, error) {
	var req webhookRequest
	if err := json.Unmarshal(x.TriggerPayload, &req); err != nil {
		return nil, domain.PermanentError(CodeInvalidTriggerPayload, "the stored webhook request is not a JSON object")
	}
	return map[string]any{
		"body":        req.Body,
		"query":       req.Query,
		"headers":     req.Headers,
		"received_at": receivedAt(x),
	}, nil
}

// encode serializa una entrada o salida; nil queda como nil.
func encode(v any) (json.RawMessage, error) {
	if v == nil {
		return nil, nil
	}
	data, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("encode node data: %w", err)
	}
	return data, nil
}
