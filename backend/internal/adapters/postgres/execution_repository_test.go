package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Juampi095/Orkestria/backend/internal/domain/execution"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
	"github.com/Juampi095/Orkestria/backend/internal/platform/ids"
)

const testLease = time.Minute

// executionFixture es una base con un workflow publicado (trigger manual ->
// transform) listo para ejecutar.
type executionFixture struct {
	repo    *ExecutionRepository
	pool    *pgxpool.Pool
	flow    *workflow.Workflow
	version *workflow.Version
}

func newExecutionFixture(t *testing.T) executionFixture {
	t.Helper()
	workflows, pool := newRepo(t)
	w, v := createWorkflow(t, workflows, "Leads", publishableDefinition)
	w, err := publish(context.Background(), workflows, workspaceID, w.ID(), v.ID())
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	return executionFixture{repo: NewExecutionRepository(pool), pool: pool, flow: w, version: v}
}

// start crea una ejecución manual en el instante at y devuelve su id.
func (f executionFixture) start(t *testing.T, at time.Time) string {
	t.Helper()
	id := ids.NewUUID()
	err := f.repo.Create(context.Background(), execution.NewExecution{
		ID: id, WorkspaceID: workspaceID, WorkflowID: f.flow.ID(), WorkflowVersionID: f.version.ID(),
		TriggerType: execution.TriggerManual, TriggerPayload: json.RawMessage(`{"email": "Ana@Example.com"}`),
		TriggerNodeID: "trigger_01", TriggerNodeType: string(workflow.NodeTriggerManual), Now: at,
	})
	if err != nil {
		t.Fatalf("create execution: %v", err)
	}
	return id
}

func (f executionFixture) claim(t *testing.T, worker string, now time.Time) *execution.Claim {
	t.Helper()
	c, err := f.repo.Claim(context.Background(), worker, now, now.Add(testLease))
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	return c
}

func (f executionFixture) mustClaim(t *testing.T, worker string, now time.Time) execution.Claim {
	t.Helper()
	c := f.claim(t, worker, now)
	if c == nil {
		t.Fatal("expected a job to claim")
	}
	return *c
}

func (f executionFixture) get(t *testing.T, id string) execution.Execution {
	t.Helper()
	e, err := f.repo.Get(context.Background(), workspaceID, id)
	if err != nil {
		t.Fatalf("get execution: %v", err)
	}
	return e
}

func (f executionFixture) nodes(t *testing.T, id string) []execution.NodeExecution {
	t.Helper()
	n, err := f.repo.Nodes(context.Background(), workspaceID, id)
	if err != nil {
		t.Fatalf("nodes: %v", err)
	}
	return n
}

func (f executionFixture) eventTypes(t *testing.T, id string) []execution.EventType {
	t.Helper()
	events, err := f.repo.Events(context.Background(), workspaceID, id)
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	types := make([]execution.EventType, len(events))
	for i, ev := range events {
		types[i] = ev.Type
		if i > 0 && ev.Sequence <= events[i-1].Sequence {
			t.Errorf("events out of order: %d after %d", ev.Sequence, events[i-1].Sequence)
		}
	}
	return types
}

func (f executionFixture) jobStatus(t *testing.T, nodeExecutionID string) execution.JobStatus {
	t.Helper()
	var st execution.JobStatus
	if err := f.pool.QueryRow(context.Background(),
		`SELECT status FROM execution_jobs WHERE node_execution_id = $1`, nodeExecutionID).Scan(&st); err != nil {
		t.Fatalf("job status: %v", err)
	}
	return st
}

var transformNode = &execution.NextNode{NodeID: "transform_01", NodeType: string(workflow.NodeDataTransform)}

func assertEvents(t *testing.T, got []execution.EventType, want ...execution.EventType) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("events:\n got  %v\n want %v", got, want)
	}
}

func TestExecutionRepositoryCreateAndRead(t *testing.T) {
	f := newExecutionFixture(t)
	ctx := context.Background()
	id := f.start(t, repoNow)

	e := f.get(t, id)
	if e.Status != execution.StatusQueued || e.TriggerType != execution.TriggerManual || e.WorkflowVersionID != f.version.ID() {
		t.Errorf("unexpected execution: %+v", e)
	}
	if !e.CreatedAt.Equal(repoNow) || e.StartedAt != nil || e.FinishedAt != nil {
		t.Errorf("timestamps: created %v started %v finished %v", e.CreatedAt, e.StartedAt, e.FinishedAt)
	}
	var payload map[string]string
	if err := json.Unmarshal(e.TriggerPayload, &payload); err != nil || payload["email"] != "Ana@Example.com" {
		t.Errorf("trigger payload = %s (%v)", e.TriggerPayload, err)
	}

	nodes := f.nodes(t, id)
	if len(nodes) != 1 || nodes[0].NodeID != "trigger_01" || nodes[0].Status != execution.NodeQueued || nodes[0].AttemptCount != 0 {
		t.Fatalf("nodes = %+v", nodes)
	}
	if f.jobStatus(t, nodes[0].ID) != execution.JobQueued {
		t.Error("trigger job must be queued")
	}
	assertEvents(t, f.eventTypes(t, id), execution.EventExecutionQueued, execution.EventNodeQueued)

	t.Run("other workspace and malformed ids are not found", func(t *testing.T) {
		for _, tc := range []struct{ workspace, id string }{
			{otherWorkspaceID, id}, {workspaceID, "not-a-uuid"}, {workspaceID, ids.NewUUID()},
		} {
			if _, err := f.repo.Get(ctx, tc.workspace, tc.id); !errors.Is(err, execution.ErrExecutionNotFound) {
				t.Errorf("Get(%s, %s) err = %v", tc.workspace, tc.id, err)
			}
			nodes, err := f.repo.Nodes(ctx, tc.workspace, tc.id)
			if err != nil || len(nodes) != 0 {
				t.Errorf("Nodes(%s, %s) = %d nodes, err %v", tc.workspace, tc.id, len(nodes), err)
			}
			events, err := f.repo.Events(ctx, tc.workspace, tc.id)
			if err != nil || len(events) != 0 {
				t.Errorf("Events(%s, %s) = %d events, err %v", tc.workspace, tc.id, len(events), err)
			}
		}
	})
}

func TestExecutionRepositoryRunsToSuccess(t *testing.T) {
	f := newExecutionFixture(t)
	ctx := context.Background()
	id := f.start(t, repoNow)
	t1 := repoNow.Add(time.Second)

	c := f.mustClaim(t, "w1", t1)
	if c.NodeID != "trigger_01" || c.Attempt != 1 || c.WorkerID != "w1" || c.Execution.ID != id {
		t.Fatalf("claim = %+v", c)
	}
	if c.Execution.Status != execution.StatusRunning || c.Execution.StartedAt == nil || !c.Execution.StartedAt.Equal(t1) {
		t.Errorf("claim must start the execution: %+v", c.Execution)
	}
	if again := f.claim(t, "w2", t1); again != nil {
		t.Fatalf("a running job was claimed twice: %+v", again)
	}

	triggerOut := json.RawMessage(`{"payload": {"email": "Ana@Example.com"}}`)
	if err := f.repo.Complete(ctx, c, execution.Completion{Output: triggerOut, Next: transformNode, Now: t1}); err != nil {
		t.Fatalf("complete trigger: %v", err)
	}

	t2 := t1.Add(time.Second)
	c2 := f.mustClaim(t, "w2", t2)
	if c2.NodeID != "transform_01" || c2.Attempt != 1 {
		t.Fatalf("second claim = %+v", c2)
	}
	outputs, err := f.repo.SucceededOutputs(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(outputs) != 1 || string(outputs["trigger_01"]) != string(triggerOut) {
		t.Errorf("outputs = %v", outputs)
	}

	final := json.RawMessage(`{"email": "ana@example.com"}`)
	input := json.RawMessage(`{"fields": {"email": "Ana@Example.com"}}`)
	if err := f.repo.Complete(ctx, c2, execution.Completion{Input: input, Output: final, Now: t2}); err != nil {
		t.Fatalf("complete transform: %v", err)
	}

	e := f.get(t, id)
	if e.Status != execution.StatusSucceeded || e.FinishedAt == nil || !e.FinishedAt.Equal(t2) || string(e.FinalOutput) != string(final) {
		t.Errorf("finished execution = %+v (output %s)", e, e.FinalOutput)
	}
	nodes := f.nodes(t, id)
	if len(nodes) != 2 || nodes[1].Status != execution.NodeSucceeded || string(nodes[1].Input) != string(input) {
		t.Errorf("nodes = %+v", nodes)
	}
	for _, n := range nodes {
		if f.jobStatus(t, n.ID) != execution.JobCompleted {
			t.Errorf("job of %s not completed", n.NodeID)
		}
	}
	assertEvents(t, f.eventTypes(t, id),
		execution.EventExecutionQueued, execution.EventNodeQueued,
		execution.EventNodeStarted, execution.EventExecutionStarted, execution.EventNodeSucceeded, execution.EventNodeQueued,
		execution.EventNodeStarted, execution.EventNodeSucceeded, execution.EventExecutionSucceeded)
	if c := f.claim(t, "w1", t2.Add(time.Hour)); c != nil {
		t.Errorf("finished execution still has work: %+v", c)
	}
}

// TestExecutionRepositoryNodesKeepReachOrder: con todos los nodos creados en
// el mismo instante, el orden tiene que venir de sequence, no del reloj ni del
// uuid. Con 7 nodos, acertar el orden por casualidad es 1 en 5040.
func TestExecutionRepositoryNodesKeepReachOrder(t *testing.T) {
	f := newExecutionFixture(t)
	ctx := context.Background()
	id := f.start(t, repoNow)

	want := []string{"trigger_01"}
	for i := 1; i <= 6; i++ {
		next := fmt.Sprintf("step_%d", i)
		c := f.mustClaim(t, "w1", repoNow)
		done := execution.Completion{
			Output: json.RawMessage(`{}`),
			Next:   &execution.NextNode{NodeID: next, NodeType: string(workflow.NodeDataTransform)},
			Now:    repoNow,
		}
		if err := f.repo.Complete(ctx, c, done); err != nil {
			t.Fatalf("complete %s: %v", c.NodeID, err)
		}
		want = append(want, next)
	}

	var got []string
	for _, n := range f.nodes(t, id) {
		got = append(got, n.NodeID)
	}
	if !slices.Equal(got, want) {
		t.Errorf("nodes = %v, want %v", got, want)
	}
}

func TestExecutionRepositoryRetryWaitsUntilAvailable(t *testing.T) {
	f := newExecutionFixture(t)
	ctx := context.Background()
	id := f.start(t, repoNow)

	c := f.mustClaim(t, "w1", repoNow)
	retryAt := repoNow.Add(2 * time.Second)
	nodeErr := execution.RetryableError("timeout", "upstream timed out")
	if err := f.repo.Fail(ctx, c, execution.Failure{Error: nodeErr, RetryAt: &retryAt, Now: repoNow}); err != nil {
		t.Fatalf("fail with retry: %v", err)
	}

	n := f.nodes(t, id)[0]
	if n.Status != execution.NodeRetryWait || f.jobStatus(t, n.ID) != execution.JobQueued {
		t.Fatalf("node %s, job %s", n.Status, f.jobStatus(t, n.ID))
	}
	var stored execution.NodeError
	if err := json.Unmarshal(n.Error, &stored); err != nil || !reflect.DeepEqual(stored, *nodeErr) {
		t.Errorf("stored error = %s (%v)", n.Error, err)
	}
	if early := f.claim(t, "w1", retryAt.Add(-time.Millisecond)); early != nil {
		t.Fatal("job claimed before its retry time")
	}
	c2 := f.mustClaim(t, "w2", retryAt)
	if c2.Attempt != 2 || c2.NodeExecutionID != c.NodeExecutionID {
		t.Errorf("retry claim = %+v", c2)
	}
	if got := f.nodes(t, id)[0]; got.AttemptCount != 2 || got.StartedAt == nil || !got.StartedAt.Equal(repoNow) {
		t.Errorf("retried node keeps its first start and counts attempts: %+v", got)
	}
	if e := f.get(t, id); e.Status != execution.StatusRunning {
		t.Errorf("execution status %s during retries", e.Status)
	}
}

func TestExecutionRepositoryPermanentFailure(t *testing.T) {
	f := newExecutionFixture(t)
	id := f.start(t, repoNow)
	c := f.mustClaim(t, "w1", repoNow)

	err := f.repo.Fail(context.Background(), c, execution.Failure{
		Input: json.RawMessage(`{"left": 1}`), Error: execution.PermanentError("type_mismatch", "bad"), Now: repoNow,
	})
	if err != nil {
		t.Fatalf("fail: %v", err)
	}
	e := f.get(t, id)
	n := f.nodes(t, id)[0]
	if e.Status != execution.StatusFailed || e.FinishedAt == nil || e.FinalOutput != nil {
		t.Errorf("execution = %+v", e)
	}
	if n.Status != execution.NodeFailed || n.FinishedAt == nil || string(n.Input) != `{"left": 1}` || f.jobStatus(t, n.ID) != execution.JobDead {
		t.Errorf("node = %+v, job %s", n, f.jobStatus(t, n.ID))
	}
	assertEvents(t, f.eventTypes(t, id),
		execution.EventExecutionQueued, execution.EventNodeQueued, execution.EventNodeStarted,
		execution.EventExecutionStarted, execution.EventNodeFailed, execution.EventExecutionFailed)
}

// TestExecutionRepositoryConcurrentClaims: varios workers compitiendo nunca
// toman el mismo job (FOR UPDATE SKIP LOCKED).
func TestExecutionRepositoryConcurrentClaims(t *testing.T) {
	f := newExecutionFixture(t)
	const executions, workers = 30, 8
	for i := 0; i < executions; i++ {
		f.start(t, repoNow)
	}

	var (
		mu      sync.Mutex
		claimed []string
		wg      sync.WaitGroup
		errs    = make(chan error, workers)
	)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker string) {
			defer wg.Done()
			for {
				c, err := f.repo.Claim(context.Background(), worker, repoNow, repoNow.Add(testLease))
				if err != nil {
					errs <- err
					return
				}
				if c == nil {
					return
				}
				mu.Lock()
				claimed = append(claimed, c.JobID)
				mu.Unlock()
			}
		}(fmt.Sprintf("w%d", w))
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("claim: %v", err)
	}

	slices.Sort(claimed)
	if len(claimed) != executions || len(slices.Compact(claimed)) != executions {
		t.Fatalf("claimed %d jobs (%d distinct), want %d distinct", len(claimed), len(slices.Compact(slices.Clone(claimed))), executions)
	}
}

// TestExecutionRepositoryClaimSkipsLockedJobs: si otra transacción tiene
// bloqueado el primer job de la cola, Claim toma el siguiente sin esperar.
// Sin SKIP LOCKED no habría duplicados, pero cada worker quedaría bloqueado
// detrás del otro y la concurrencia no serviría.
func TestExecutionRepositoryClaimSkipsLockedJobs(t *testing.T) {
	f := newExecutionFixture(t)
	ctx := context.Background()
	first := f.start(t, repoNow)
	second := f.start(t, repoNow.Add(time.Second))

	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
		SELECT j.id FROM execution_jobs j JOIN node_executions n ON n.id = j.node_execution_id
		WHERE n.execution_id = $1 FOR UPDATE OF j`, first); err != nil {
		t.Fatalf("lock first job: %v", err)
	}

	claimCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	now := repoNow.Add(time.Minute)
	c, err := f.repo.Claim(claimCtx, "w1", now, now.Add(testLease))
	if err != nil {
		t.Fatalf("claim blocked behind the locked job: %v", err)
	}
	if c == nil || c.Execution.ID != second {
		t.Fatalf("claimed %+v, want the second execution", c)
	}
}

// manualExecution es una ejecución manual nueva del workflow del fixture.
func (f executionFixture) manualExecution(workspace string) execution.NewExecution {
	return execution.NewExecution{
		ID: ids.NewUUID(), WorkspaceID: workspace, WorkflowID: f.flow.ID(), WorkflowVersionID: f.version.ID(),
		TriggerType: execution.TriggerManual, TriggerPayload: json.RawMessage(`{}`),
		TriggerNodeID: "trigger_01", TriggerNodeType: string(workflow.NodeTriggerManual), Now: repoNow,
	}
}

func TestExecutionRepositoryCreateRequiresActiveWorkflow(t *testing.T) {
	ctx := context.Background()
	t.Run("paused", func(t *testing.T) {
		f := newExecutionFixture(t)
		if _, err := f.pool.Exec(ctx, `UPDATE workflows SET status = 'PAUSED' WHERE id = $1`, f.flow.ID()); err != nil {
			t.Fatal(err)
		}
		if err := f.repo.Create(ctx, f.manualExecution(workspaceID)); !errors.Is(err, execution.ErrWorkflowNotActive) {
			t.Fatalf("err = %v, want ErrWorkflowNotActive", err)
		}
		var count int
		if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM workflow_executions`).Scan(&count); err != nil || count != 0 {
			t.Errorf("%d executions were stored (err %v)", count, err)
		}
	})
	t.Run("other workspace", func(t *testing.T) {
		f := newExecutionFixture(t)
		if err := f.repo.Create(ctx, f.manualExecution(otherWorkspaceID)); !errors.Is(err, execution.ErrWorkflowNotActive) {
			t.Fatalf("err = %v, want ErrWorkflowNotActive", err)
		}
	})
}

// TestExecutionRepositoryCreateWaitsForConcurrentPause: una pausa en curso
// (fila del workflow tomada con FOR UPDATE, como en WorkflowRepository.Update)
// hace esperar a Create, que después ve el workflow pausado y rechaza.
func TestExecutionRepositoryCreateWaitsForConcurrentPause(t *testing.T) {
	f := newExecutionFixture(t)
	ctx := context.Background()
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT id FROM workflows WHERE id = $1 FOR UPDATE`, f.flow.ID()); err != nil {
		t.Fatalf("lock workflow: %v", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE workflows SET status = 'PAUSED' WHERE id = $1`, f.flow.ID()); err != nil {
		t.Fatalf("pause: %v", err)
	}

	created := make(chan error, 1)
	go func() { created <- f.repo.Create(ctx, f.manualExecution(workspaceID)) }()
	waitForLockWait(t, f.pool, created)
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit pause: %v", err)
	}
	select {
	case err := <-created:
		if !errors.Is(err, execution.ErrWorkflowNotActive) {
			t.Fatalf("err = %v, want ErrWorkflowNotActive", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Create did not finish after the pause committed")
	}
}

// TestExecutionRepositoryConcurrentCreatesDoNotBlock: el bloqueo de Create es
// compartido, así que otra ejecución en curso sobre el mismo workflow no lo
// frena.
func TestExecutionRepositoryConcurrentCreatesDoNotBlock(t *testing.T) {
	f := newExecutionFixture(t)
	ctx := context.Background()
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT id FROM workflows WHERE id = $1 FOR SHARE`, f.flow.ID()); err != nil {
		t.Fatalf("share-lock workflow: %v", err)
	}
	createCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := f.repo.Create(createCtx, f.manualExecution(workspaceID)); err != nil {
		t.Fatalf("Create blocked behind another shared lock: %v", err)
	}
}

// waitForLockWait espera a que alguna sesión de la base quede esperando un
// bloqueo. Si la operación de done termina antes, no estaba esperando.
func waitForLockWait(t *testing.T, pool *pgxpool.Pool, done <-chan error) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Fatalf("the operation did not wait for the lock (err %v)", err)
		default:
		}
		var waiting int
		err := pool.QueryRow(context.Background(), `
			SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting)
		if err != nil {
			t.Fatalf("read pg_stat_activity: %v", err)
		}
		if waiting > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no session waited for the lock")
}

// TestExecutionRepositoryFencing: un worker cuyo lease venció y fue retomado
// por otro no puede escribir su resultado tardío.
func TestExecutionRepositoryFencing(t *testing.T) {
	f := newExecutionFixture(t)
	ctx := context.Background()
	id := f.start(t, repoNow)

	stale := f.mustClaim(t, "w1", repoNow)
	afterLease := repoNow.Add(testLease + time.Second)
	n, err := f.repo.RecoverExpiredLeases(ctx, afterLease, execution.DefaultMaxAttempts, 10)
	if err != nil || n != 1 {
		t.Fatalf("recover = %d, %v", n, err)
	}
	if node := f.nodes(t, id)[0]; node.Status != execution.NodeRetryWait {
		t.Errorf("recovered node status %s", node.Status)
	}
	fresh := f.mustClaim(t, "w2", afterLease)
	if fresh.Attempt != 2 {
		t.Fatalf("fresh attempt = %d", fresh.Attempt)
	}

	out := json.RawMessage(`{"ok": true}`)
	if err := f.repo.Complete(ctx, stale, execution.Completion{Output: out, Now: afterLease}); !errors.Is(err, execution.ErrLeaseLost) {
		t.Errorf("stale complete err = %v, want ErrLeaseLost", err)
	}
	if err := f.repo.Fail(ctx, stale, execution.Failure{Error: execution.PermanentError("x", "x"), Now: afterLease}); !errors.Is(err, execution.ErrLeaseLost) {
		t.Errorf("stale fail err = %v, want ErrLeaseLost", err)
	}
	sameWorkerOldAttempt := fresh
	sameWorkerOldAttempt.Attempt = 1
	if err := f.repo.Complete(ctx, sameWorkerOldAttempt, execution.Completion{Output: out, Now: afterLease}); !errors.Is(err, execution.ErrLeaseLost) {
		t.Errorf("old attempt complete err = %v, want ErrLeaseLost", err)
	}

	if err := f.repo.Complete(ctx, fresh, execution.Completion{Output: out, Next: transformNode, Now: afterLease}); err != nil {
		t.Fatalf("fresh complete: %v", err)
	}
	if nodes := f.nodes(t, id); len(nodes) != 2 {
		t.Errorf("want exactly one next node, got %d nodes", len(nodes))
	}
	assertEvents(t, f.eventTypes(t, id),
		execution.EventExecutionQueued, execution.EventNodeQueued,
		execution.EventNodeStarted, execution.EventExecutionStarted,
		execution.EventNodeLeaseExpired, execution.EventNodeRetryScheduled,
		execution.EventNodeStarted, execution.EventNodeSucceeded, execution.EventNodeQueued)
}

func TestExecutionRepositoryRecoverExpiredLeases(t *testing.T) {
	f := newExecutionFixture(t)
	ctx := context.Background()

	t.Run("leases still valid are left alone", func(t *testing.T) {
		f.start(t, repoNow)
		f.mustClaim(t, "w1", repoNow)
		n, err := f.repo.RecoverExpiredLeases(ctx, repoNow.Add(testLease-time.Second), execution.DefaultMaxAttempts, 10)
		if err != nil || n != 0 {
			t.Errorf("recovered %d, err %v", n, err)
		}
	})

	t.Run("exhausted attempts fail the execution", func(t *testing.T) {
		id := f.start(t, repoNow)
		c := f.mustClaim(t, "w1", repoNow)
		n, err := f.repo.RecoverExpiredLeases(ctx, repoNow.Add(2*testLease), 1, 10)
		if err != nil || n != 2 { // también el job del subtest anterior
			t.Fatalf("recovered %d, err %v", n, err)
		}
		node := f.nodes(t, id)[0]
		var nodeErr execution.NodeError
		if err := json.Unmarshal(node.Error, &nodeErr); err != nil || nodeErr.Code != execution.CodeLeaseExpired {
			t.Errorf("node error = %s", node.Error)
		}
		if node.Status != execution.NodeFailed || f.jobStatus(t, c.NodeExecutionID) != execution.JobDead {
			t.Errorf("node %s, job %s", node.Status, f.jobStatus(t, c.NodeExecutionID))
		}
		if e := f.get(t, id); e.Status != execution.StatusFailed {
			t.Errorf("execution %s", e.Status)
		}
	})

	t.Run("respects the limit", func(t *testing.T) {
		for i := 0; i < 3; i++ {
			f.start(t, repoNow)
			f.mustClaim(t, "w1", repoNow)
		}
		n, err := f.repo.RecoverExpiredLeases(ctx, repoNow.Add(2*testLease), execution.DefaultMaxAttempts, 2)
		if err != nil || n != 2 {
			t.Errorf("recovered %d, err %v; want 2", n, err)
		}
	})
}

// Un job que no se puede recuperar (acá, porque su ejecución ya terminó: un
// estado que solo un bug dejaría) no frena al resto. Antes, su error abortaba
// la pasada y, como es el lease más viejo, todas las pasadas siguientes
// empezaban y terminaban en él.
func TestExecutionRepositoryRecoverSkipsPoisonedJob(t *testing.T) {
	f := newExecutionFixture(t)
	ctx := context.Background()

	poisoned := f.start(t, repoNow)
	poisonedClaim := f.mustClaim(t, "w1", repoNow)
	if _, err := f.pool.Exec(ctx,
		`UPDATE workflow_executions SET status = 'FAILED', finished_at = $2 WHERE id = $1`, poisoned, repoNow); err != nil {
		t.Fatalf("poison execution: %v", err)
	}
	healthy := f.start(t, repoNow)
	healthyClaim := f.mustClaim(t, "w1", repoNow.Add(time.Second)) // lease más nuevo: va después

	for pass := 1; pass <= 2; pass++ {
		n, err := f.repo.RecoverExpiredLeases(ctx, repoNow.Add(2*testLease), execution.DefaultMaxAttempts, 10)
		if err == nil || !strings.Contains(err.Error(), poisonedClaim.JobID) {
			t.Errorf("pass %d: err = %v, want the poisoned job's error", pass, err)
		}
		want := 1
		if pass == 2 {
			want = 0 // el sano ya se recuperó; el venenoso sigue fallando
		}
		if n != want {
			t.Errorf("pass %d: recovered %d, want %d", pass, n, want)
		}
	}
	if st := f.jobStatus(t, healthyClaim.NodeExecutionID); st != execution.JobQueued {
		t.Errorf("healthy job %s, want QUEUED", st)
	}
	if node := f.nodes(t, healthy)[0]; node.Status != execution.NodeRetryWait {
		t.Errorf("healthy node %s, want RETRY_WAIT", node.Status)
	}
	// El venenoso queda como estaba: nada a medio escribir.
	if st := f.jobStatus(t, poisonedClaim.NodeExecutionID); st != execution.JobRunning {
		t.Errorf("poisoned job %s, want RUNNING", st)
	}
}

func TestExecutionRepositoryRequestCancel(t *testing.T) {
	f := newExecutionFixture(t)
	ctx := context.Background()
	cancel := func(t *testing.T, id string, at time.Time) execution.Execution {
		t.Helper()
		e, err := f.repo.RequestCancel(ctx, workspaceID, id, at)
		if err != nil {
			t.Fatalf("request cancel: %v", err)
		}
		return e
	}

	t.Run("queued execution is cancelled at once", func(t *testing.T) {
		id := f.start(t, repoNow)
		e := cancel(t, id, repoNow)
		if e.Status != execution.StatusCancelled || e.StartedAt != nil || e.FinishedAt == nil {
			t.Errorf("execution = %+v", e)
		}
		n := f.nodes(t, id)[0]
		if n.Status != execution.NodeCancelled || f.jobStatus(t, n.ID) != execution.JobCompleted {
			t.Errorf("node %s, job %s", n.Status, f.jobStatus(t, n.ID))
		}
		if c := f.claim(t, "w1", repoNow.Add(time.Hour)); c != nil {
			t.Errorf("cancelled execution still has work: %+v", c)
		}
		assertEvents(t, f.eventTypes(t, id), execution.EventExecutionQueued, execution.EventNodeQueued,
			execution.EventNodeCancelled, execution.EventExecutionCancelled)
	})

	t.Run("running node finishes, then the execution stops", func(t *testing.T) {
		id := f.start(t, repoNow)
		c := f.mustClaim(t, "w1", repoNow)
		if e := cancel(t, id, repoNow); e.Status != execution.StatusCancelRequested || e.CancelRequestedAt == nil {
			t.Fatalf("execution = %+v", e)
		}
		if e := cancel(t, id, repoNow.Add(time.Second)); !e.CancelRequestedAt.Equal(repoNow) {
			t.Errorf("a second request must not change anything: %+v", e)
		}
		if err := f.repo.Complete(ctx, c, execution.Completion{Output: json.RawMessage(`{}`), Next: transformNode, Now: repoNow}); err != nil {
			t.Fatalf("complete: %v", err)
		}
		if e := f.get(t, id); e.Status != execution.StatusCancelled {
			t.Errorf("execution %s", e.Status)
		}
		if nodes := f.nodes(t, id); len(nodes) != 1 || nodes[0].Status != execution.NodeSucceeded {
			t.Errorf("the next node must not be queued: %+v", nodes)
		}
	})

	t.Run("a failing node is not retried after a cancel request", func(t *testing.T) {
		id := f.start(t, repoNow)
		c := f.mustClaim(t, "w1", repoNow)
		cancel(t, id, repoNow)
		retryAt := repoNow.Add(time.Second)
		failure := execution.Failure{Input: json.RawMessage(`{"url": "x"}`), Error: execution.RetryableError("timeout", "t"), RetryAt: &retryAt, Now: repoNow}
		if err := f.repo.Fail(ctx, c, failure); err != nil {
			t.Fatalf("fail: %v", err)
		}
		n := f.nodes(t, id)[0]
		if e := f.get(t, id); e.Status != execution.StatusCancelled || n.Status != execution.NodeCancelled || n.Error == nil {
			t.Errorf("execution %s, node %+v", e.Status, n)
		}
		assertSameJSON(t, "input", n.Input, `{"url": "x"}`)
	})

	t.Run("a node cut in flight is cancelled with the input it used", func(t *testing.T) {
		id := f.start(t, repoNow)
		c := f.mustClaim(t, "w1", repoNow)
		cancel(t, id, repoNow)
		if st, err := f.repo.ExecutionStatus(ctx, id); err != nil || st != execution.StatusCancelRequested {
			t.Fatalf("ExecutionStatus = %s, %v; want CANCEL_REQUESTED", st, err)
		}
		if err := f.repo.CancelClaimed(ctx, c, json.RawMessage(`{"method": "POST"}`), repoNow.Add(time.Second)); err != nil {
			t.Fatalf("cancel claimed: %v", err)
		}
		n := f.nodes(t, id)[0]
		if e := f.get(t, id); e.Status != execution.StatusCancelled || n.Status != execution.NodeCancelled || n.Error != nil {
			t.Errorf("execution %s, node %+v; want both cancelled, without an error", e.Status, n)
		}
		assertSameJSON(t, "input", n.Input, `{"method": "POST"}`)
		if st := f.jobStatus(t, n.ID); st != execution.JobCompleted {
			t.Errorf("job %s, want COMPLETED", st)
		}
	})

	t.Run("a node waiting in the queue mid-execution is cancelled at once", func(t *testing.T) {
		id := f.start(t, repoNow)
		c := f.mustClaim(t, "w1", repoNow)
		if err := f.repo.Complete(ctx, c, execution.Completion{Output: json.RawMessage(`{}`), Next: transformNode, Now: repoNow}); err != nil {
			t.Fatalf("complete: %v", err)
		}
		e := cancel(t, id, repoNow)
		if e.Status != execution.StatusCancelled || e.CancelRequestedAt == nil {
			t.Errorf("execution = %+v", e)
		}
		events := f.eventTypes(t, id)
		assertEvents(t, events[len(events)-3:], execution.EventNodeCancelled,
			execution.EventExecutionCancelRequested, execution.EventExecutionCancelled)
	})

	t.Run("a claimed job of a cancel requested execution is cancelled", func(t *testing.T) {
		// Simula la carrera documentada en RequestCancel: CANCEL_REQUESTED
		// con el job siguiente todavía en la cola.
		id := f.start(t, repoNow)
		if _, err := f.pool.Exec(ctx, `UPDATE workflow_executions SET status = 'RUNNING', started_at = $2 WHERE id = $1`, id, repoNow); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `UPDATE workflow_executions SET status = 'CANCEL_REQUESTED', cancel_requested_at = $2 WHERE id = $1`, id, repoNow); err != nil {
			t.Fatal(err)
		}
		c := f.mustClaim(t, "w1", repoNow)
		if c.Execution.Status != execution.StatusCancelRequested {
			t.Fatalf("claim sees %s", c.Execution.Status)
		}
		if err := f.repo.CancelClaimed(ctx, c, nil, repoNow); err != nil {
			t.Fatalf("cancel claimed: %v", err)
		}
		if e := f.get(t, id); e.Status != execution.StatusCancelled {
			t.Errorf("execution %s", e.Status)
		}
	})

	t.Run("cancelling a claimed job needs a cancel request", func(t *testing.T) {
		id := f.start(t, repoNow)
		c := f.mustClaim(t, "w1", repoNow)
		if err := f.repo.CancelClaimed(ctx, c, nil, repoNow); err == nil {
			t.Fatal("expected an error for a running execution without a cancel request")
		}
		if e, n := f.get(t, id), f.nodes(t, id)[0]; e.Status != execution.StatusRunning || n.Status != execution.NodeRunning {
			t.Errorf("the failed cancel must roll back: execution %s, node %s", e.Status, n.Status)
		}
	})

	t.Run("finished, foreign and unknown executions", func(t *testing.T) {
		id := f.start(t, repoNow)
		cancel(t, id, repoNow)
		if _, err := f.repo.RequestCancel(ctx, workspaceID, id, repoNow); !errors.Is(err, execution.ErrExecutionFinished) {
			t.Errorf("finished: err = %v", err)
		}
		other := f.start(t, repoNow)
		for _, tc := range []struct{ workspace, id string }{{otherWorkspaceID, other}, {workspaceID, "nope"}, {workspaceID, ids.NewUUID()}} {
			if _, err := f.repo.RequestCancel(ctx, tc.workspace, tc.id, repoNow); !errors.Is(err, execution.ErrExecutionNotFound) {
				t.Errorf("RequestCancel(%s, %s) err = %v", tc.workspace, tc.id, err)
			}
		}
		if e := f.get(t, other); e.Status != execution.StatusQueued {
			t.Errorf("a foreign request changed the execution: %s", e.Status)
		}
	})
}

func TestExecutionRepositoryIdempotencyKey(t *testing.T) {
	f := newExecutionFixture(t)
	ctx := context.Background()
	endpointID := ids.NewUUID()
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO workflow_webhook_endpoints (id, workspace_id, workflow_id, public_id, secret_hash)
		VALUES ($1, $2, $3, 'AAAAAAAAAAAAAAAAAAAAAA', decode(repeat('00', 32), 'hex'))`,
		endpointID, workspaceID, f.flow.ID()); err != nil {
		t.Fatal(err)
	}
	webhook := func(id string) execution.NewExecution {
		return execution.NewExecution{
			ID: id, WorkspaceID: workspaceID, WorkflowID: f.flow.ID(), WorkflowVersionID: f.version.ID(),
			WebhookEndpointID: endpointID, TriggerType: execution.TriggerWebhook, TriggerPayload: json.RawMessage(`{}`),
			IdempotencyKey: "order-42", TriggerNodeID: "trigger_01", TriggerNodeType: string(workflow.NodeTriggerWebhook), Now: repoNow,
		}
	}
	first := ids.NewUUID()
	if err := f.repo.Create(ctx, webhook(first)); err != nil {
		t.Fatalf("first create: %v", err)
	}
	if err := f.repo.Create(ctx, webhook(ids.NewUUID())); !errors.Is(err, execution.ErrDuplicateIdempotencyKey) {
		t.Fatalf("duplicate create err = %v", err)
	}
	e, err := f.repo.FindByIdempotencyKey(ctx, endpointID, "order-42")
	if err != nil || e.ID != first || e.WebhookEndpointID != endpointID || e.IdempotencyKey != "order-42" {
		t.Errorf("found %+v, err %v", e, err)
	}
	if _, err := f.repo.FindByIdempotencyKey(ctx, endpointID, "other"); !errors.Is(err, execution.ErrExecutionNotFound) {
		t.Errorf("unknown key err = %v", err)
	}
	var count int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM node_executions`).Scan(&count); err != nil || count != 1 {
		t.Errorf("the rejected duplicate left %d node executions (err %v)", count, err)
	}
}

func TestExecutionRepositoryList(t *testing.T) {
	f := newExecutionFixture(t)
	ctx := context.Background()
	var all []string // de la más nueva a la más vieja
	for i := 0; i < 5; i++ {
		all = slices.Insert(all, 0, f.start(t, repoNow.Add(time.Duration(i)*time.Second)))
	}
	if _, err := f.repo.RequestCancel(ctx, workspaceID, all[0], repoNow); err != nil {
		t.Fatal(err)
	}

	pageIDs := func(list []execution.Execution) []string {
		out := make([]string, len(list))
		for i, e := range list {
			out[i] = e.ID
		}
		return out
	}
	var (
		got   []string
		after *execution.ExecutionCursor
	)
	for page := 0; page < 4; page++ {
		list, err := f.repo.List(ctx, workspaceID, execution.ExecutionFilter{}, after, 2)
		if err != nil {
			t.Fatalf("list page %d: %v", page, err)
		}
		if len(list) == 0 {
			break
		}
		got = append(got, pageIDs(list)...)
		last := list[len(list)-1]
		after = &execution.ExecutionCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	if !slices.Equal(got, all) {
		t.Errorf("pages = %v, want %v", got, all)
	}

	t.Run("summaries do not read the payloads", func(t *testing.T) {
		list, err := f.repo.List(ctx, workspaceID, execution.ExecutionFilter{}, nil, 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range list {
			if e.TriggerPayload != nil || e.FinalOutput != nil {
				t.Errorf("execution %s: trigger_payload = %s, final_output = %s; want both unread", e.ID, e.TriggerPayload, e.FinalOutput)
			}
		}
		full, err := f.repo.Get(ctx, workspaceID, all[0])
		if err != nil || full.TriggerPayload == nil {
			t.Fatalf("Get = %+v, %v; want the payload", full, err)
		}
	})

	tests := []struct {
		name      string
		workspace string
		filter    execution.ExecutionFilter
		want      []string
	}{
		{"by status", workspaceID, execution.ExecutionFilter{Status: execution.StatusCancelled}, all[:1]},
		{"by workflow", workspaceID, execution.ExecutionFilter{WorkflowID: f.flow.ID(), Status: execution.StatusQueued}, all[1:]},
		{"unknown workflow", workspaceID, execution.ExecutionFilter{WorkflowID: ids.NewUUID()}, []string{}},
		{"malformed workflow id", workspaceID, execution.ExecutionFilter{WorkflowID: "nope"}, []string{}},
		{"other workspace", otherWorkspaceID, execution.ExecutionFilter{}, []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			list, err := f.repo.List(ctx, tt.workspace, tt.filter, nil, 10)
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			if got := pageIDs(list); !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestExecutionRepositoryExecutionStatus(t *testing.T) {
	f := newExecutionFixture(t)
	ctx := context.Background()
	id := f.start(t, repoNow)
	if st, err := f.repo.ExecutionStatus(ctx, id); err != nil || st != execution.StatusQueued {
		t.Errorf("ExecutionStatus = %s, %v; want QUEUED", st, err)
	}
	for _, unknown := range []string{"nope", ids.NewUUID()} {
		if _, err := f.repo.ExecutionStatus(ctx, unknown); !errors.Is(err, execution.ErrExecutionNotFound) {
			t.Errorf("ExecutionStatus(%s) err = %v, want ErrExecutionNotFound", unknown, err)
		}
	}
}
