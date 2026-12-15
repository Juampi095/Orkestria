// Package execution modela las reglas puras del motor de ejecución: los
// estados de una ejecución, de cada nodo y de cada job de la cola, los errores
// tipados de un nodo y la política de reintentos (spec §4.1, §4.9 y §5). No
// depende de HTTP, PostgreSQL ni proveedores externos.
//
// Las transiciones entre estados (spec §5.1–§5.3) no se validan acá: cada una
// toca varias filas a la vez (job, nodo, ejecución y eventos), así que las
// aplica el repositorio en una sola transacción, con el job bloqueado, y la
// base las acota con CHECKs.
package execution

// Status es el estado de una ejecución de workflow (spec §5.1).
type Status string

const (
	StatusQueued          Status = "QUEUED"
	StatusRunning         Status = "RUNNING"
	StatusCancelRequested Status = "CANCEL_REQUESTED"
	StatusSucceeded       Status = "SUCCEEDED"
	StatusFailed          Status = "FAILED"
	StatusCancelled       Status = "CANCELLED"
)

// Terminal indica si la ejecución terminó y ya no cambia de estado.
func (s Status) Terminal() bool {
	return s == StatusSucceeded || s == StatusFailed || s == StatusCancelled
}

// NodeStatus es el estado de la ejecución de un nodo (spec §5.2).
type NodeStatus string

const (
	NodeQueued    NodeStatus = "QUEUED"
	NodeRunning   NodeStatus = "RUNNING"
	NodeRetryWait NodeStatus = "RETRY_WAIT"
	NodeSucceeded NodeStatus = "SUCCEEDED"
	NodeFailed    NodeStatus = "FAILED"
	NodeCancelled NodeStatus = "CANCELLED"
)

// JobStatus es el estado de un job de la cola (spec §5.3).
type JobStatus string

const (
	JobQueued    JobStatus = "QUEUED"
	JobRunning   JobStatus = "RUNNING"
	JobCompleted JobStatus = "COMPLETED"
	JobDead      JobStatus = "DEAD"
)
