package execution

import (
	"encoding/json"
	"errors"
	"time"
)

// Errores que devuelven los repositorios y los casos de uso.
var (
	// ErrExecutionNotFound también cubre una ejecución de otro workspace: así
	// no se revela su existencia.
	ErrExecutionNotFound = errors.New("execution not found")
	// ErrExecutionFinished: la ejecución ya terminó y no acepta la operación.
	ErrExecutionFinished = errors.New("execution already finished")
	// ErrDuplicateIdempotencyKey: ya existe una ejecución con la misma
	// Idempotency-Key en el mismo webhook.
	ErrDuplicateIdempotencyKey = errors.New("duplicate idempotency key")
	// ErrWorkflowNotActive: solo un workflow ACTIVE acepta ejecuciones nuevas
	// (decisión D10). Lo devuelve también el repositorio cuando el workflow
	// dejó de estar ACTIVE entre la lectura y la creación de la ejecución.
	ErrWorkflowNotActive = errors.New("workflow is not active")
	// ErrLeaseLost: el worker ya no es dueño del job (su lease venció y otro
	// lo retomó, o la ejecución se cerró). Su resultado se descarta.
	ErrLeaseLost = errors.New("job lease lost")
)

// TriggerType es el origen de una ejecución.
type TriggerType string

const (
	TriggerManual  TriggerType = "manual"
	TriggerWebhook TriggerType = "webhook"
)

// Execution es una corrida concreta de una versión inmutable (spec §2.6).
// Los campos opcionales son nil cuando todavía no aplican.
type Execution struct {
	ID                string
	WorkspaceID       string
	WorkflowID        string
	WorkflowVersionID string
	WebhookEndpointID string // vacío en ejecuciones manuales
	TriggerType       TriggerType
	Status            Status
	TriggerPayload    json.RawMessage
	FinalOutput       json.RawMessage
	IdempotencyKey    string
	CreatedAt         time.Time
	StartedAt         *time.Time
	FinishedAt        *time.Time
	CancelRequestedAt *time.Time
}

// NodeExecution es un nodo alcanzado en una ejecución (spec §2.7).
type NodeExecution struct {
	ID           string
	ExecutionID  string
	NodeID       string
	NodeType     string
	Status       NodeStatus
	AttemptCount int
	Input        json.RawMessage
	Output       json.RawMessage
	Error        json.RawMessage
	CreatedAt    time.Time
	StartedAt    *time.Time
	FinishedAt   *time.Time
}

// EventType nombra un evento del historial: "<entidad>.<hecho>".
type EventType string

const (
	EventExecutionQueued          EventType = "execution.queued"
	EventExecutionStarted         EventType = "execution.started"
	EventExecutionSucceeded       EventType = "execution.succeeded"
	EventExecutionFailed          EventType = "execution.failed"
	EventExecutionCancelRequested EventType = "execution.cancel_requested"
	EventExecutionCancelled       EventType = "execution.cancelled"
	EventNodeQueued               EventType = "node.queued"
	EventNodeStarted              EventType = "node.started"
	EventNodeSucceeded            EventType = "node.succeeded"
	EventNodeRetryScheduled       EventType = "node.retry_scheduled"
	EventNodeLeaseExpired         EventType = "node.lease_expired"
	EventNodeFailed               EventType = "node.failed"
	EventNodeCancelled            EventType = "node.cancelled"
)

// Event es una entrada append-only del historial (spec §2.9). Sequence da el
// orden total; NodeExecutionID está vacío en los eventos de la ejecución.
type Event struct {
	ID              string
	ExecutionID     string
	NodeExecutionID string
	Sequence        int64
	Type            EventType
	Payload         json.RawMessage
	OccurredAt      time.Time
}

// NewExecution es lo que se guarda al aceptar un trigger: la ejecución en
// QUEUED, su nodo trigger y el job que lo procesa, en una sola transacción.
type NewExecution struct {
	ID                string
	WorkspaceID       string
	WorkflowID        string
	WorkflowVersionID string
	WebhookEndpointID string
	TriggerType       TriggerType
	TriggerPayload    json.RawMessage
	IdempotencyKey    string
	TriggerNodeID     string
	TriggerNodeType   string
	Now               time.Time
}

// Claim identifica un job tomado por un worker. WorkerID y Attempt forman el
// token de fencing: toda escritura posterior exige que sigan siendo los
// actuales del job.
type Claim struct {
	JobID           string
	WorkerID        string
	Attempt         int
	NodeExecutionID string
	NodeID          string
	Execution       Execution
}

// NextNode es el nodo que sigue por el puerto elegido.
type NextNode struct {
	NodeID   string
	NodeType string
}

// Completion es el resultado exitoso de un nodo. Next nil significa que la
// rama terminó: la ejecución pasa a SUCCEEDED con Output como salida final.
type Completion struct {
	Input  json.RawMessage
	Output json.RawMessage
	Next   *NextNode
	Now    time.Time
}

// Failure es el fallo de un intento. RetryAt nil significa que no se
// reintenta: el nodo y la ejecución fallan.
type Failure struct {
	Input   json.RawMessage
	Error   *NodeError
	RetryAt *time.Time
	Now     time.Time
}

// ExecutionFilter acota el listado de ejecuciones (decisión D9).
type ExecutionFilter struct {
	WorkflowID string
	Status     Status
}

// ExecutionCursor es la posición de la última ejecución de una página, en el
// orden (created_at DESC, id DESC).
type ExecutionCursor struct {
	CreatedAt time.Time
	ID        string
}
