package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Juampi095/Orkestria/backend/internal/domain/execution"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

// ExecutionRepository persiste ejecuciones y es, además, la cola durable de
// jobs (ADR-002).
//
// Concurrencia:
//   - Un worker toma un job con FOR UPDATE SKIP LOCKED: dos workers nunca
//     toman el mismo job, y ninguno espera al otro.
//   - Toda escritura de un worker sobre su job exige que el job siga RUNNING,
//     tomado por ese worker y con el mismo attempt_count que vio al tomarlo
//     (fencing, decisión D2). Si el lease venció y otro worker lo retomó, el
//     resultado tardío se descarta con execution.ErrLeaseLost.
//   - Las transacciones bloquean siempre primero el job y después la
//     ejecución. Con un orden único dos transacciones no pueden quedar
//     esperándose mutuamente (deadlock).
//   - Los instantes los pasa la aplicación (Now), como en el resto de los
//     repositorios: los tests controlan el reloj.
type ExecutionRepository struct {
	pool *pgxpool.Pool
}

func NewExecutionRepository(pool *pgxpool.Pool) *ExecutionRepository {
	return &ExecutionRepository{pool: pool}
}

// emptyObject es el input de un nodo mientras espera en la cola: se reemplaza
// por los valores resueltos cuando el nodo se ejecuta.
var emptyObject = json.RawMessage(`{}`)

// Create guarda la ejecución en QUEUED, su nodo trigger y el job que lo
// procesa, en una transacción. Si el workflow ya no está ACTIVE devuelve
// execution.ErrWorkflowNotActive; una Idempotency-Key repetida en el mismo
// webhook, execution.ErrDuplicateIdempotencyKey.
func (r *ExecutionRepository) Create(ctx context.Context, n execution.NewExecution) error {
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if err := lockActiveWorkflow(ctx, tx, n.WorkspaceID, n.WorkflowID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO workflow_executions (id, workspace_id, workflow_id, workflow_version_id, webhook_endpoint_id,
				trigger_type, status, trigger_payload, idempotency_key, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			n.ID, n.WorkspaceID, n.WorkflowID, n.WorkflowVersionID, nullIfEmpty(n.WebhookEndpointID),
			n.TriggerType, execution.StatusQueued, n.TriggerPayload, nullIfEmpty(n.IdempotencyKey), n.Now)
		if isUniqueViolation(err, "workflow_executions_webhook_idempotency_key") {
			return execution.ErrDuplicateIdempotencyKey
		}
		if err != nil {
			return fmt.Errorf("insert execution: %w", err)
		}
		if err := insertEvent(ctx, tx, n.ID, "", execution.EventExecutionQueued,
			map[string]any{"trigger_type": n.TriggerType}, n.Now); err != nil {
			return err
		}
		return enqueueNode(ctx, tx, n.ID, execution.NextNode{NodeID: n.TriggerNodeID, NodeType: n.TriggerNodeType}, n.Now)
	})
	if errors.Is(err, execution.ErrDuplicateIdempotencyKey) || errors.Is(err, execution.ErrWorkflowNotActive) {
		return err
	}
	if err != nil {
		return fmt.Errorf("create execution: %w", err)
	}
	return nil
}

// lockActiveWorkflow verifica que el workflow siga ACTIVE y lo bloquea en
// modo compartido hasta el fin de la transacción. Pausar o archivar toman la
// fila con FOR UPDATE (WorkflowRepository), que choca con FOR SHARE: si la
// pausa confirmó antes, acá ya se ve PAUSED; si llega después, espera a que
// esta ejecución quede creada. Sin el bloqueo, una ejecución podría crearse
// sobre un workflow que se pausó entre el chequeo del caso de uso y el INSERT.
// Varias ejecuciones a la vez no se bloquean entre sí: FOR SHARE es compatible
// consigo mismo.
func lockActiveWorkflow(ctx context.Context, tx pgx.Tx, workspaceID, workflowID string) error {
	var active bool
	err := tx.QueryRow(ctx, `
		SELECT true FROM workflows WHERE workspace_id = $1 AND id = $2 AND status = $3 FOR SHARE`,
		workspaceID, workflowID, workflow.StatusActive).Scan(&active)
	if isNotFound(err) {
		return execution.ErrWorkflowNotActive
	}
	if err != nil {
		return fmt.Errorf("lock workflow: %w", err)
	}
	return nil
}

// orEmpty usa {} cuando el nodo no registró entradas (input_data es NOT NULL).
func orEmpty(input json.RawMessage) json.RawMessage {
	if input == nil {
		return emptyObject
	}
	return input
}

// enqueueNode crea el NodeExecution en QUEUED y su job, disponible ya.
func enqueueNode(ctx context.Context, tx pgx.Tx, executionID string, node execution.NextNode, now time.Time) error {
	var nodeExecutionID string
	err := tx.QueryRow(ctx, `
		INSERT INTO node_executions (execution_id, node_id, node_type, status, input_data, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id`,
		executionID, node.NodeID, node.NodeType, execution.NodeQueued, emptyObject, now).Scan(&nodeExecutionID)
	if err != nil {
		return fmt.Errorf("insert node execution %s: %w", node.NodeID, err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO execution_jobs (node_execution_id, status, available_at, created_at, updated_at)
		VALUES ($1, $2, $3, $3, $3)`,
		nodeExecutionID, execution.JobQueued, now); err != nil {
		return fmt.Errorf("insert job for node %s: %w", node.NodeID, err)
	}
	return insertEvent(ctx, tx, executionID, nodeExecutionID, execution.EventNodeQueued,
		map[string]any{"node_id": node.NodeID}, now)
}

// insertEvent agrega una entrada al historial. Los payloads son chicos y no
// llevan datos del usuario: el detalle está en los nodos.
func insertEvent(ctx context.Context, tx pgx.Tx, executionID, nodeExecutionID string, typ execution.EventType, payload map[string]any, now time.Time) error {
	if payload == nil {
		payload = map[string]any{}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode %s event: %w", typ, err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO execution_events (execution_id, node_execution_id, event_type, payload, occurred_at)
		VALUES ($1, $2, $3, $4, $5)`,
		executionID, nullIfEmpty(nodeExecutionID), typ, json.RawMessage(data), now); err != nil {
		return fmt.Errorf("insert %s event: %w", typ, err)
	}
	return nil
}

// Claim toma el próximo job disponible y le da un lease hasta leaseUntil.
// Devuelve nil si no hay trabajo. En la misma transacción pasa el nodo a
// RUNNING y, si era el trigger, la ejecución de QUEUED a RUNNING.
func (r *ExecutionRepository) Claim(ctx context.Context, workerID string, now, leaseUntil time.Time) (*execution.Claim, error) {
	var claim *execution.Claim
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		c := execution.Claim{WorkerID: workerID}
		// La subconsulta elige y bloquea un job; SKIP LOCKED saltea los que
		// otro worker está tomando en este momento en vez de esperarlos.
		err := tx.QueryRow(ctx, `
			UPDATE execution_jobs
			SET status = $1, locked_by = $2, locked_until = $3, attempt_count = attempt_count + 1, updated_at = $4
			WHERE id = (
				SELECT id FROM execution_jobs
				WHERE status = $5 AND available_at <= $4
				ORDER BY available_at, id
				LIMIT 1
				FOR UPDATE SKIP LOCKED
			)
			RETURNING id, attempt_count, node_execution_id`,
			execution.JobRunning, workerID, leaseUntil, now, execution.JobQueued,
		).Scan(&c.JobID, &c.Attempt, &c.NodeExecutionID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("claim job: %w", err)
		}

		var executionID string
		if err := tx.QueryRow(ctx, `
			UPDATE node_executions SET status = $2, attempt_count = $3, started_at = COALESCE(started_at, $4)
			WHERE id = $1
			RETURNING execution_id, node_id`,
			c.NodeExecutionID, execution.NodeRunning, c.Attempt, now,
		).Scan(&executionID, &c.NodeID); err != nil {
			return fmt.Errorf("start node execution: %w", err)
		}
		if err := insertEvent(ctx, tx, executionID, c.NodeExecutionID, execution.EventNodeStarted,
			map[string]any{"node_id": c.NodeID, "attempt": c.Attempt}, now); err != nil {
			return err
		}

		tag, err := tx.Exec(ctx, `
			UPDATE workflow_executions SET status = $2, started_at = $3
			WHERE id = $1 AND status = $4`,
			executionID, execution.StatusRunning, now, execution.StatusQueued)
		if err != nil {
			return fmt.Errorf("start execution: %w", err)
		}
		if tag.RowsAffected() == 1 {
			if err := insertEvent(ctx, tx, executionID, "", execution.EventExecutionStarted, nil, now); err != nil {
				return err
			}
		}

		c.Execution, err = scanExecution(tx.QueryRow(ctx, `SELECT `+executionColumns+` FROM workflow_executions WHERE id = $1`, executionID))
		if err != nil {
			return fmt.Errorf("read claimed execution: %w", err)
		}
		claim = &c
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claim, nil
}

// lockedJob es un job bloqueado dentro de una transacción, con lo necesario
// para cerrar su nodo y su ejecución.
type lockedJob struct {
	jobID           string
	attempt         int
	nodeExecutionID string
	nodeID          string
	executionID     string
	executionStatus execution.Status
}

// lockOwnedJob bloquea el job si el worker sigue siendo su dueño (fencing) y
// después bloquea su ejecución. Si no, devuelve execution.ErrLeaseLost.
func lockOwnedJob(ctx context.Context, tx pgx.Tx, c execution.Claim) (lockedJob, error) {
	j := lockedJob{jobID: c.JobID, attempt: c.Attempt, nodeExecutionID: c.NodeExecutionID, nodeID: c.NodeID}
	err := tx.QueryRow(ctx, `
		SELECT n.execution_id
		FROM execution_jobs j JOIN node_executions n ON n.id = j.node_execution_id
		WHERE j.id = $1 AND j.status = $2 AND j.locked_by = $3 AND j.attempt_count = $4
		FOR UPDATE OF j`,
		c.JobID, execution.JobRunning, c.WorkerID, c.Attempt).Scan(&j.executionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return lockedJob{}, execution.ErrLeaseLost
	}
	if err != nil {
		return lockedJob{}, fmt.Errorf("lock job: %w", err)
	}
	j.executionStatus, err = lockExecutionStatus(ctx, tx, j.executionID)
	return j, err
}

func lockExecutionStatus(ctx context.Context, tx pgx.Tx, executionID string) (execution.Status, error) {
	var st execution.Status
	if err := tx.QueryRow(ctx, `SELECT status FROM workflow_executions WHERE id = $1 FOR UPDATE`, executionID).Scan(&st); err != nil {
		return "", fmt.Errorf("lock execution: %w", err)
	}
	return st, nil
}

// Complete registra el éxito de un nodo. Si la ejecución tenía una
// cancelación pendiente, termina en CANCELLED sin seguir; si hay un nodo
// siguiente lo encola; si no, la ejecución termina en SUCCEEDED.
// Los errores no se envuelven con el nodo: el motor, que lo conoce, agrega ese
// contexto (igual en Fail).
func (r *ExecutionRepository) Complete(ctx context.Context, c execution.Claim, done execution.Completion) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		j, err := lockOwnedJob(ctx, tx, c)
		if err != nil {
			return err
		}
		if err := setJob(ctx, tx, j.jobID, execution.JobCompleted, nil, nil, done.Now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE node_executions SET status = $2, input_data = $3, output_data = $4, error_data = NULL, finished_at = $5
			WHERE id = $1`,
			j.nodeExecutionID, execution.NodeSucceeded, orEmpty(done.Input), done.Output, done.Now); err != nil {
			return fmt.Errorf("complete node execution: %w", err)
		}
		if err := insertEvent(ctx, tx, j.executionID, j.nodeExecutionID, execution.EventNodeSucceeded,
			map[string]any{"node_id": j.nodeID, "attempt": j.attempt}, done.Now); err != nil {
			return err
		}

		switch {
		case j.executionStatus == execution.StatusCancelRequested:
			return finishExecution(ctx, tx, j.executionID, execution.StatusCancelled, nil, nil, done.Now)
		case j.executionStatus != execution.StatusRunning:
			return fmt.Errorf("complete node: execution is %s, want RUNNING", j.executionStatus)
		case done.Next != nil:
			return enqueueNode(ctx, tx, j.executionID, *done.Next, done.Now)
		default:
			return finishExecution(ctx, tx, j.executionID, execution.StatusSucceeded, done.Output, nil, done.Now)
		}
	})
}

// Fail registra el fallo de un intento: reprograma el nodo si f.RetryAt no es
// nil o, si no, falla el nodo y la ejecución. Con una cancelación pendiente
// no reintenta: cancela.
func (r *ExecutionRepository) Fail(ctx context.Context, c execution.Claim, f execution.Failure) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		j, err := lockOwnedJob(ctx, tx, c)
		if err != nil {
			return err
		}
		return failLocked(ctx, tx, j, f)
	})
}

func failLocked(ctx context.Context, tx pgx.Tx, j lockedJob, f execution.Failure) error {
	errData, err := json.Marshal(f.Error)
	if err != nil {
		return fmt.Errorf("encode node error: %w", err)
	}
	input := orEmpty(f.Input)

	if j.executionStatus == execution.StatusCancelRequested {
		return cancelLocked(ctx, tx, j, f.Input, errData, f.Now)
	}
	if j.executionStatus != execution.StatusRunning {
		return fmt.Errorf("fail node: execution is %s, want RUNNING", j.executionStatus)
	}

	if f.RetryAt != nil {
		if err := setJob(ctx, tx, j.jobID, execution.JobQueued, f.RetryAt, errData, f.Now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE node_executions SET status = $2, input_data = $3, error_data = $4 WHERE id = $1`,
			j.nodeExecutionID, execution.NodeRetryWait, input, json.RawMessage(errData)); err != nil {
			return fmt.Errorf("schedule node retry: %w", err)
		}
		return insertEvent(ctx, tx, j.executionID, j.nodeExecutionID, execution.EventNodeRetryScheduled,
			map[string]any{"node_id": j.nodeID, "attempt": j.attempt, "error_code": f.Error.Code, "retry_at": f.RetryAt.UTC()}, f.Now)
	}

	if err := setJob(ctx, tx, j.jobID, execution.JobDead, nil, errData, f.Now); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE node_executions SET status = $2, input_data = $3, error_data = $4, finished_at = $5 WHERE id = $1`,
		j.nodeExecutionID, execution.NodeFailed, input, json.RawMessage(errData), f.Now); err != nil {
		return fmt.Errorf("fail node execution: %w", err)
	}
	failure := map[string]any{"node_id": j.nodeID, "attempt": j.attempt, "error_code": f.Error.Code}
	if err := insertEvent(ctx, tx, j.executionID, j.nodeExecutionID, execution.EventNodeFailed, failure, f.Now); err != nil {
		return err
	}
	return finishExecution(ctx, tx, j.executionID, execution.StatusFailed, nil, failure, f.Now)
}

// CancelClaimed cierra un job tomado cuya ejecución tiene una cancelación
// pendiente: el worker la detecta al tomarlo y no ejecuta el nodo, o la
// detecta mientras el nodo corre y lo corta. input es lo que el nodo llegó a
// usar; nil conserva el que ya tenía.
func (r *ExecutionRepository) CancelClaimed(ctx context.Context, c execution.Claim, input json.RawMessage, now time.Time) error {
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		j, err := lockOwnedJob(ctx, tx, c)
		if err != nil {
			return err
		}
		if j.executionStatus != execution.StatusCancelRequested {
			return fmt.Errorf("cancel node: execution is %s, want CANCEL_REQUESTED", j.executionStatus)
		}
		return cancelLocked(ctx, tx, j, input, nil, now)
	})
	if errors.Is(err, execution.ErrLeaseLost) {
		return err
	}
	if err != nil {
		return fmt.Errorf("cancel node %s: %w", c.NodeID, err)
	}
	return nil
}

// cancelLocked cancela el nodo del job (que deja de procesarse sin ser un
// fallo, por eso COMPLETED y no DEAD, decisión D4) y la ejecución. input y
// errData nil conservan lo que ya tenía el nodo.
func cancelLocked(ctx context.Context, tx pgx.Tx, j lockedJob, input json.RawMessage, errData []byte, now time.Time) error {
	if err := setJob(ctx, tx, j.jobID, execution.JobCompleted, nil, nil, now); err != nil {
		return err
	}
	var nodeErr any // NULL salvo que el último intento haya fallado
	if errData != nil {
		nodeErr = json.RawMessage(errData)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE node_executions
		SET status = $2, input_data = COALESCE($3, input_data), error_data = COALESCE($4, error_data), finished_at = $5
		WHERE id = $1`,
		j.nodeExecutionID, execution.NodeCancelled, input, nodeErr, now); err != nil {
		return fmt.Errorf("cancel node execution: %w", err)
	}
	if err := insertEvent(ctx, tx, j.executionID, j.nodeExecutionID, execution.EventNodeCancelled,
		map[string]any{"node_id": j.nodeID}, now); err != nil {
		return err
	}
	if j.executionStatus == execution.StatusRunning {
		// RUNNING no pasa directo a CANCELLED (spec §5.1): se registra el pedido.
		if err := markCancelRequested(ctx, tx, j.executionID, now); err != nil {
			return err
		}
	}
	return finishExecution(ctx, tx, j.executionID, execution.StatusCancelled, nil, nil, now)
}

// setJob cambia el estado de un job. El lease se libera siempre: solo existe
// mientras el job está RUNNING. availableAt nil conserva el valor actual.
func setJob(ctx context.Context, tx pgx.Tx, jobID string, st execution.JobStatus, availableAt *time.Time, lastError []byte, now time.Time) error {
	var errValue any
	if lastError != nil {
		errValue = json.RawMessage(lastError)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE execution_jobs
		SET status = $2, locked_by = NULL, locked_until = NULL,
			available_at = COALESCE($3, available_at), last_error = COALESCE($4, last_error), updated_at = $5
		WHERE id = $1`,
		jobID, st, availableAt, errValue, now); err != nil {
		return fmt.Errorf("set job %s: %w", st, err)
	}
	return nil
}

func markCancelRequested(ctx context.Context, tx pgx.Tx, executionID string, now time.Time) error {
	if _, err := tx.Exec(ctx, `
		UPDATE workflow_executions SET status = $2, cancel_requested_at = $3 WHERE id = $1`,
		executionID, execution.StatusCancelRequested, now); err != nil {
		return fmt.Errorf("request cancellation: %w", err)
	}
	return insertEvent(ctx, tx, executionID, "", execution.EventExecutionCancelRequested, nil, now)
}

// finishExecution lleva la ejecución a un estado terminal y registra el evento.
func finishExecution(ctx context.Context, tx pgx.Tx, executionID string, st execution.Status, output json.RawMessage, payload map[string]any, now time.Time) error {
	if _, err := tx.Exec(ctx, `
		UPDATE workflow_executions SET status = $2, final_output = $3, finished_at = $4 WHERE id = $1`,
		executionID, st, output, now); err != nil {
		return fmt.Errorf("finish execution as %s: %w", st, err)
	}
	events := map[execution.Status]execution.EventType{
		execution.StatusSucceeded: execution.EventExecutionSucceeded,
		execution.StatusFailed:    execution.EventExecutionFailed,
		execution.StatusCancelled: execution.EventExecutionCancelled,
	}
	return insertEvent(ctx, tx, executionID, "", events[st], payload, now)
}

// RequestCancel pide cancelar una ejecución del workspace. Si su nodo actual
// está esperando en la cola, cancela todo en el momento; si un worker lo está
// procesando, deja CANCEL_REQUESTED y el worker cierra al terminar el nodo
// (decisión D4). Pedirlo dos veces no cambia nada.
func (r *ExecutionRepository) RequestCancel(ctx context.Context, workspaceID, executionID string, now time.Time) (execution.Execution, error) {
	var result execution.Execution
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		// Primero el job (orden de bloqueo único). Si un worker justo está
		// cerrando el nodo y encolando el siguiente, el job nuevo todavía no
		// es visible: no se encuentra job y se deja CANCEL_REQUESTED, que el
		// worker resuelve al tomar ese job.
		var (
			j         lockedJob
			jobStatus execution.JobStatus
			hasJob    = true
		)
		err := tx.QueryRow(ctx, `
			SELECT j.id, j.status, j.attempt_count, n.id, n.node_id
			FROM execution_jobs j
			JOIN node_executions n ON n.id = j.node_execution_id
			JOIN workflow_executions e ON e.id = n.execution_id
			WHERE e.workspace_id = $1 AND e.id = $2 AND j.status IN ($3, $4)
			FOR UPDATE OF j`,
			workspaceID, executionID, execution.JobQueued, execution.JobRunning,
		).Scan(&j.jobID, &jobStatus, &j.attempt, &j.nodeExecutionID, &j.nodeID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			hasJob = false
		case isNotFound(err):
			// Id mal formado: el error aborta la transacción, no se puede seguir.
			return execution.ErrExecutionNotFound
		case err != nil:
			return fmt.Errorf("lock current job: %w", err)
		}

		err = tx.QueryRow(ctx, `SELECT status FROM workflow_executions WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
			workspaceID, executionID).Scan(&j.executionStatus)
		if isNotFound(err) {
			return execution.ErrExecutionNotFound
		}
		if err != nil {
			return fmt.Errorf("lock execution: %w", err)
		}
		j.executionID = executionID

		switch {
		case j.executionStatus.Terminal():
			return execution.ErrExecutionFinished
		case j.executionStatus == execution.StatusCancelRequested:
			// Ya pedida: idempotente.
		case hasJob && jobStatus == execution.JobQueued:
			if err := cancelLocked(ctx, tx, j, nil, nil, now); err != nil {
				return err
			}
		default:
			if err := markCancelRequested(ctx, tx, executionID, now); err != nil {
				return err
			}
		}
		result, err = scanExecution(tx.QueryRow(ctx, `SELECT `+executionColumns+` FROM workflow_executions WHERE id = $1`, executionID))
		return err
	})
	if errors.Is(err, execution.ErrExecutionNotFound) || errors.Is(err, execution.ErrExecutionFinished) {
		return execution.Execution{}, err
	}
	if err != nil {
		return execution.Execution{}, fmt.Errorf("request cancellation: %w", err)
	}
	return result, nil
}

// RecoverExpiredLeases recupera hasta limit jobs cuyo lease venció (el worker
// se cayó o se colgó). Cada recuperación cuenta como un intento (decisión
// D3): con intentos disponibles el nodo vuelve a la cola de inmediato; si no,
// falla el nodo y la ejecución. Devuelve cuántos jobs recuperó.
//
// Un job que falla al recuperarse se saltea en el resto de la pasada (su
// transacción se revierte, así que queda como estaba) y su error se devuelve
// junto con los demás: si no, como es el lease más viejo, cada pasada
// empezaría y terminaría en él y los jobs de atrás no se recuperarían nunca.
// Los salteados cuentan para limit, que acota el trabajo de una pasada.
func (r *ExecutionRepository) RecoverExpiredLeases(ctx context.Context, now time.Time, maxAttempts, limit int) (int, error) {
	recovered := 0
	// Vacío y no nil: nil viaja como NULL, "<> ALL(NULL)" no es verdadero para
	// ninguna fila y el reaper no recuperaría nada.
	skipped := []string{}
	var errs []error
	for recovered+len(skipped) < limit {
		jobID := ""
		err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
			var j lockedJob
			err := tx.QueryRow(ctx, `
				SELECT j.id, j.attempt_count, n.id, n.node_id, n.execution_id
				FROM execution_jobs j JOIN node_executions n ON n.id = j.node_execution_id
				WHERE j.status = $1 AND j.locked_until < $2 AND j.id <> ALL($3::uuid[])
				ORDER BY j.locked_until
				LIMIT 1
				FOR UPDATE OF j SKIP LOCKED`,
				execution.JobRunning, now, skipped,
			).Scan(&j.jobID, &j.attempt, &j.nodeExecutionID, &j.nodeID, &j.executionID)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("find expired lease: %w", err)
			}
			jobID = j.jobID
			if j.executionStatus, err = lockExecutionStatus(ctx, tx, j.executionID); err != nil {
				return err
			}
			if err := insertEvent(ctx, tx, j.executionID, j.nodeExecutionID, execution.EventNodeLeaseExpired,
				map[string]any{"node_id": j.nodeID, "attempt": j.attempt}, now); err != nil {
				return err
			}
			f := execution.Failure{Error: execution.LeaseExpiredError(), Now: now}
			if execution.ShouldRetry(f.Error, j.attempt, maxAttempts) {
				f.RetryAt = &now
			}
			return failLocked(ctx, tx, j, f)
		})
		switch {
		case err != nil && jobID == "":
			// Falló la búsqueda misma (por ejemplo, la base no responde): seguir
			// solo repetiría el error.
			return recovered, fmt.Errorf("recover expired leases: %w", errors.Join(append(errs, err)...))
		case err != nil:
			skipped = append(skipped, jobID)
			errs = append(errs, fmt.Errorf("job %s: %w", jobID, err))
		case jobID == "":
			return recovered, joinRecoveryErrors(errs)
		default:
			recovered++
		}
	}
	return recovered, joinRecoveryErrors(errs)
}

func joinRecoveryErrors(errs []error) error {
	if len(errs) == 0 {
		return nil
	}
	return fmt.Errorf("recover expired leases: %w", errors.Join(errs...))
}

// --- lecturas ---

const executionColumns = `id, workspace_id, workflow_id, workflow_version_id, webhook_endpoint_id, trigger_type, status,
	trigger_payload, final_output, idempotency_key, created_at, started_at, finished_at, cancel_requested_at`

// executionSummaryColumns son las mismas columnas sin los payloads (hasta
// 256 KiB cada uno, guardados fuera de la fila): NULL en su lugar para usar el
// mismo scanExecution.
const executionSummaryColumns = `id, workspace_id, workflow_id, workflow_version_id, webhook_endpoint_id, trigger_type, status,
	NULL::jsonb, NULL::jsonb, idempotency_key, created_at, started_at, finished_at, cancel_requested_at`

// ExecutionStatus lee el estado de una ejecución, sin bloquearla ni filtrar
// por workspace: la usa el motor, que ya tiene tomado un job de esa ejecución.
// Es una lectura por clave primaria; cada nodo con I/O la repite cada pocos
// segundos mientras corre.
func (r *ExecutionRepository) ExecutionStatus(ctx context.Context, executionID string) (execution.Status, error) {
	var st execution.Status
	err := r.pool.QueryRow(ctx, `SELECT status FROM workflow_executions WHERE id = $1`, executionID).Scan(&st)
	if isNotFound(err) {
		return "", execution.ErrExecutionNotFound
	}
	if err != nil {
		return "", fmt.Errorf("read execution status: %w", err)
	}
	return st, nil
}

// Get devuelve una ejecución del workspace o execution.ErrExecutionNotFound.
func (r *ExecutionRepository) Get(ctx context.Context, workspaceID, executionID string) (execution.Execution, error) {
	e, err := scanExecution(r.pool.QueryRow(ctx,
		`SELECT `+executionColumns+` FROM workflow_executions WHERE workspace_id = $1 AND id = $2`, workspaceID, executionID))
	if isNotFound(err) {
		return execution.Execution{}, execution.ErrExecutionNotFound
	}
	if err != nil {
		return execution.Execution{}, fmt.Errorf("get execution: %w", err)
	}
	return e, nil
}

// FindByIdempotencyKey devuelve la ejecución creada por un webhook con esa
// Idempotency-Key, para responder a un reintento del cliente con la original.
func (r *ExecutionRepository) FindByIdempotencyKey(ctx context.Context, webhookEndpointID, key string) (execution.Execution, error) {
	e, err := scanExecution(r.pool.QueryRow(ctx,
		`SELECT `+executionColumns+` FROM workflow_executions WHERE webhook_endpoint_id = $1 AND idempotency_key = $2`,
		webhookEndpointID, key))
	if isNotFound(err) {
		return execution.Execution{}, execution.ErrExecutionNotFound
	}
	if err != nil {
		return execution.Execution{}, fmt.Errorf("find execution by idempotency key: %w", err)
	}
	return e, nil
}

// List devuelve hasta limit ejecuciones del workspace en orden (created_at
// DESC, id DESC), filtradas y empezando después de after (paginación keyset,
// igual que WorkflowRepository.List). Son resúmenes: TriggerPayload y
// FinalOutput quedan vacíos. Los filtros se agregan como fragmentos fijos con
// parámetros: nunca se concatena texto del usuario.
func (r *ExecutionRepository) List(ctx context.Context, workspaceID string, filter execution.ExecutionFilter, after *execution.ExecutionCursor, limit int) ([]execution.Execution, error) {
	where := []string{"workspace_id = $1"}
	args := []any{workspaceID}
	add := func(cond string, value any) {
		args = append(args, value)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	if filter.WorkflowID != "" {
		add("workflow_id = ?", filter.WorkflowID)
	}
	if filter.Status != "" {
		add("status = ?", filter.Status)
	}
	if after != nil {
		args = append(args, after.CreatedAt, after.ID)
		where = append(where, fmt.Sprintf("(created_at, id) < ($%d, $%d)", len(args)-1, len(args)))
	}
	args = append(args, limit)
	query := `SELECT ` + executionSummaryColumns + ` FROM workflow_executions WHERE ` + strings.Join(where, " AND ") +
		` ORDER BY created_at DESC, id DESC LIMIT $` + strconv.Itoa(len(args))

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list executions: %w", err)
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (execution.Execution, error) { return scanExecution(row) })
	if isNotFound(err) {
		return nil, nil // un workflow_id que no es UUID no tiene ejecuciones
	}
	if err != nil {
		return nil, fmt.Errorf("list executions: %w", err)
	}
	return list, nil
}

// Nodes devuelve los nodos ejecutados de una ejecución del workspace, en el
// orden en que se alcanzaron. Una ejecución inexistente o ajena devuelve una
// lista vacía: el caso de uso verifica antes que la ejecución exista.
func (r *ExecutionRepository) Nodes(ctx context.Context, workspaceID, executionID string) ([]execution.NodeExecution, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT n.id, n.execution_id, n.node_id, n.node_type, n.status, n.attempt_count,
			n.input_data, n.output_data, n.error_data, n.created_at, n.started_at, n.finished_at
		FROM node_executions n JOIN workflow_executions e ON e.id = n.execution_id
		WHERE e.workspace_id = $1 AND e.id = $2
		ORDER BY n.sequence`, workspaceID, executionID)
	if err != nil {
		return nil, fmt.Errorf("list node executions: %w", err)
	}
	nodes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (execution.NodeExecution, error) {
		var n execution.NodeExecution
		err := row.Scan(&n.ID, &n.ExecutionID, &n.NodeID, &n.NodeType, &n.Status, &n.AttemptCount,
			&n.Input, &n.Output, &n.Error, &n.CreatedAt, &n.StartedAt, &n.FinishedAt)
		n.CreatedAt, n.StartedAt, n.FinishedAt = n.CreatedAt.UTC(), utcPtr(n.StartedAt), utcPtr(n.FinishedAt)
		return n, err
	})
	if isNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list node executions: %w", err)
	}
	return nodes, nil
}

// Events devuelve el historial de una ejecución del workspace en orden. Como
// Nodes, una ejecución inexistente o ajena devuelve una lista vacía.
func (r *ExecutionRepository) Events(ctx context.Context, workspaceID, executionID string) ([]execution.Event, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT ev.id, ev.execution_id, ev.node_execution_id, ev.sequence, ev.event_type, ev.payload, ev.occurred_at
		FROM execution_events ev JOIN workflow_executions e ON e.id = ev.execution_id
		WHERE e.workspace_id = $1 AND e.id = $2
		ORDER BY ev.sequence`, workspaceID, executionID)
	if err != nil {
		return nil, fmt.Errorf("list execution events: %w", err)
	}
	events, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (execution.Event, error) {
		var (
			ev     execution.Event
			nodeID *string
		)
		err := row.Scan(&ev.ID, &ev.ExecutionID, &nodeID, &ev.Sequence, &ev.Type, &ev.Payload, &ev.OccurredAt)
		if nodeID != nil {
			ev.NodeExecutionID = *nodeID
		}
		ev.OccurredAt = ev.OccurredAt.UTC()
		return ev, err
	})
	if isNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list execution events: %w", err)
	}
	return events, nil
}

// SucceededOutputs devuelve la salida de cada nodo que terminó bien en la
// ejecución: las entradas de los nodos siguientes se resuelven contra ellas.
// Lo usa solo el worker, con el id de una ejecución que ya tomó.
func (r *ExecutionRepository) SucceededOutputs(ctx context.Context, executionID string) (map[string]json.RawMessage, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT node_id, output_data FROM node_executions WHERE execution_id = $1 AND status = $2`,
		executionID, execution.NodeSucceeded)
	if err != nil {
		return nil, fmt.Errorf("read node outputs: %w", err)
	}
	outputs := map[string]json.RawMessage{}
	var (
		nodeID string
		output json.RawMessage
	)
	_, err = pgx.ForEachRow(rows, []any{&nodeID, &output}, func() error {
		outputs[nodeID] = output
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read node outputs: %w", err)
	}
	return outputs, nil
}

func scanExecution(row pgx.Row) (execution.Execution, error) {
	var (
		e                         execution.Execution
		webhookID, idempotencyKey *string
	)
	err := row.Scan(&e.ID, &e.WorkspaceID, &e.WorkflowID, &e.WorkflowVersionID, &webhookID, &e.TriggerType, &e.Status,
		&e.TriggerPayload, &e.FinalOutput, &idempotencyKey, &e.CreatedAt, &e.StartedAt, &e.FinishedAt, &e.CancelRequestedAt)
	if err != nil {
		return execution.Execution{}, err
	}
	if webhookID != nil {
		e.WebhookEndpointID = *webhookID
	}
	if idempotencyKey != nil {
		e.IdempotencyKey = *idempotencyKey
	}
	e.CreatedAt = e.CreatedAt.UTC()
	e.StartedAt, e.FinishedAt, e.CancelRequestedAt = utcPtr(e.StartedAt), utcPtr(e.FinishedAt), utcPtr(e.CancelRequestedAt)
	return e, nil
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
