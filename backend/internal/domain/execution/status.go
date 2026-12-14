// Package execution modela las reglas puras del motor de ejecución: los
// estados de una ejecución, de cada nodo y de cada job de la cola, los errores
// tipados de un nodo y la política de reintentos (spec §4.1, §4.9 y §5). No
// depende de HTTP, PostgreSQL ni proveedores externos.
package execution

import "slices"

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

// executionTransitions lista, por estado, a qué estados puede pasar. Un
// estado sin entrada es terminal. CANCEL_REQUESTED solo termina en CANCELLED:
// si el usuario pidió frenar, el resultado del nodo en curso no cambia eso.
var executionTransitions = map[Status][]Status{
	StatusQueued:          {StatusRunning, StatusCancelled},
	StatusRunning:         {StatusSucceeded, StatusFailed, StatusCancelRequested},
	StatusCancelRequested: {StatusCancelled},
}

// CanTransition indica si la ejecución puede pasar de s a to.
func (s Status) CanTransition(to Status) bool { return slices.Contains(executionTransitions[s], to) }

// Terminal indica si la ejecución terminó y ya no cambia de estado.
func (s Status) Terminal() bool { return isTerminal(executionTransitions, s) }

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

// nodeTransitions: RUNNING vuelve a RETRY_WAIT tanto por un error reintentable
// como cuando el reaper recupera un lease vencido (el worker se cayó).
var nodeTransitions = map[NodeStatus][]NodeStatus{
	NodeQueued:    {NodeRunning, NodeCancelled},
	NodeRunning:   {NodeSucceeded, NodeFailed, NodeRetryWait, NodeCancelled},
	NodeRetryWait: {NodeRunning, NodeCancelled},
}

// CanTransition indica si el nodo puede pasar de s a to.
func (s NodeStatus) CanTransition(to NodeStatus) bool { return slices.Contains(nodeTransitions[s], to) }

// Terminal indica si el nodo terminó.
func (s NodeStatus) Terminal() bool { return isTerminal(nodeTransitions, s) }

// JobStatus es el estado de un job de la cola (spec §5.3).
type JobStatus string

const (
	JobQueued    JobStatus = "QUEUED"
	JobRunning   JobStatus = "RUNNING"
	JobCompleted JobStatus = "COMPLETED"
	JobDead      JobStatus = "DEAD"
)

// jobTransitions: RUNNING vuelve a QUEUED para un reintento o un lease
// vencido. QUEUED pasa directo a COMPLETED cuando se cancela una ejecución
// antes de que un worker tome el job: no queda trabajo pendiente y no es un
// fallo, así que no es DEAD.
var jobTransitions = map[JobStatus][]JobStatus{
	JobQueued:  {JobRunning, JobCompleted},
	JobRunning: {JobCompleted, JobDead, JobQueued},
}

// CanTransition indica si el job puede pasar de s a to.
func (s JobStatus) CanTransition(to JobStatus) bool { return slices.Contains(jobTransitions[s], to) }

// Terminal indica si el job ya no se va a procesar.
func (s JobStatus) Terminal() bool { return isTerminal(jobTransitions, s) }

// isTerminal: un estado conocido sin transiciones de salida es terminal.
func isTerminal[S comparable](transitions map[S][]S, s S) bool {
	if _, hasExits := transitions[s]; hasExits {
		return false
	}
	for _, targets := range transitions {
		if slices.Contains(targets, s) {
			return true
		}
	}
	return false
}
