package main

// Tests del runtime del worker con el wiring de producción (newEngines)
// contra PostgreSQL: varios workers en paralelo sobre la misma cola y la
// recuperación de un worker caído (spec §14, "worker tests"). Solo corren con
// ORKESTRIA_TEST_DATABASE_URL.

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/Juampi095/Orkestria/backend/internal/adapters/ai/mock"
	"github.com/Juampi095/Orkestria/backend/internal/adapters/egress"
	"github.com/Juampi095/Orkestria/backend/internal/adapters/postgres"
	"github.com/Juampi095/Orkestria/backend/internal/adapters/worker"
	"github.com/Juampi095/Orkestria/backend/internal/application/authoring"
	appexec "github.com/Juampi095/Orkestria/backend/internal/application/execution"
	"github.com/Juampi095/Orkestria/backend/internal/platform/ids"
)

// workerEnv es el API de los tests anteriores (para crear y publicar el
// workflow) más el servicio de ejecución y un worker corriendo.
type workerEnv struct {
	*apiEnv
	svc        *appexec.Service
	actor      appexec.Actor
	workflowID string
	http       appexec.HTTPClient // el de los action.http; por defecto, testHTTPClient
}

func newWorkerEnv(t *testing.T) *workerEnv {
	t.Helper()
	return newWorkerEnvWith(t, publishableDefinition)
}

// newWorkerEnvWith publica un workflow con la definición dada.
func newWorkerEnvWith(t *testing.T, definition string) *workerEnv {
	t.Helper()
	api := newAPIEnv(t)
	workflowID, _ := api.createPublishedWith(api.editorA, api.workspaceA, "Leads", definition)
	svc := appexec.NewService(appexec.Dependencies{
		Executions: postgres.NewExecutionRepository(api.pool),
		Workflows:  postgres.NewWorkflowRepository(api.pool),
		Members:    postgres.NewMembershipRepository(api.pool),
		NewID:      ids.NewUUID,
		Now:        authoring.SystemNow,
	})
	return &workerEnv{
		apiEnv: api, svc: svc, workflowID: workflowID, http: testHTTPClient(),
		actor: appexec.Actor{UserID: api.editorA.userID, WorkspaceID: api.workspaceA},
	}
}

// testHTTPClient es el cliente real sin la política de destinos, para que los
// action.http lleguen a un servidor local (httptest escucha en loopback). La
// política tiene sus propios tests en adapters/egress.
func testHTTPClient() *egress.Doer {
	return egress.NewDoer(&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }})
}

// runWorker arranca el runtime con concurrency workers y lo apaga al final del test.
func (e *workerEnv) runWorker(concurrency int) {
	ctx, cancel := context.WithCancel(context.Background())
	logger := slog.New(slog.DiscardHandler)
	processors, reaper := newEngines(concurrency, e.pool, e.http, mock.Provider{}, logger)
	done := make(chan struct{})
	go func() {
		worker.Run(ctx, logger, processors, reaper, worker.Config{
			PollInterval: 10 * time.Millisecond, ReapInterval: 50 * time.Millisecond, ShutdownTimeout: 5 * time.Second,
		})
		close(done)
	}()
	e.t.Cleanup(func() {
		cancel()
		<-done
	})
}

func (e *workerEnv) start(email string) string {
	e.t.Helper()
	x, err := e.svc.StartManual(context.Background(), e.actor, e.workflowID, json.RawMessage(`{"email": "`+email+`"}`))
	if err != nil {
		e.t.Fatalf("start execution: %v", err)
	}
	return x.ID
}

// waitAllSucceeded espera hasta que no queden ejecuciones sin terminar y
// verifica que todas terminaron bien.
func (e *workerEnv) waitAllSucceeded(want int) {
	e.t.Helper()
	if succeeded := e.waitFinished(); succeeded != want {
		e.t.Fatalf("%d of %d executions succeeded", succeeded, want)
	}
}

// waitFinished espera hasta que no queden ejecuciones sin terminar y devuelve
// cuántas terminaron bien.
func (e *workerEnv) waitFinished() int {
	e.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var succeeded, unfinished int
		err := e.pool.QueryRow(context.Background(), `
			SELECT count(*) FILTER (WHERE status = 'SUCCEEDED'),
			       count(*) FILTER (WHERE status NOT IN ('SUCCEEDED', 'FAILED', 'CANCELLED'))
			FROM workflow_executions`).Scan(&succeeded, &unfinished)
		if err != nil {
			e.t.Fatalf("count executions: %v", err)
		}
		if unfinished == 0 {
			return succeeded
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("%d executions still unfinished after 30s", unfinished)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestWorkerRuntimeProcessesEachNodeOnce(t *testing.T) {
	e := newWorkerEnv(t)
	const executions = 20
	for range executions {
		e.start("ana@example.com")
	}
	e.runWorker(4)
	e.waitAllSucceeded(executions)

	// Cada nodo se tomó una sola vez: 4 workers compitiendo por la misma cola
	// no duplican trabajo (FOR UPDATE SKIP LOCKED).
	var nodes, retried, starts int
	err := e.pool.QueryRow(context.Background(), `
		SELECT (SELECT count(*) FROM node_executions),
		       (SELECT count(*) FROM node_executions WHERE attempt_count <> 1),
		       (SELECT count(*) FROM execution_events WHERE event_type = 'node.started')`).Scan(&nodes, &retried, &starts)
	if err != nil {
		t.Fatalf("read nodes: %v", err)
	}
	if nodes != 2*executions || retried != 0 || starts != nodes {
		t.Errorf("nodes = %d, retried = %d, node.started events = %d; want %d, 0, %d",
			nodes, retried, starts, 2*executions, 2*executions)
	}
}

func TestWorkerRuntimeRecoversACrashedWorker(t *testing.T) {
	e := newWorkerEnv(t)
	id := e.start("ana@example.com")

	// Un worker toma el trigger y "se cae": nunca registra el resultado y su
	// lease (acortado para el test) vence enseguida.
	now := authoring.SystemNow()
	queue := postgres.NewExecutionRepository(e.pool)
	claim, err := queue.Claim(context.Background(), "crashed-worker", now, now.Add(10*time.Millisecond))
	if err != nil || claim == nil {
		t.Fatalf("claim = %v, %v; want the trigger job", claim, err)
	}
	time.Sleep(20 * time.Millisecond)

	e.runWorker(1)
	e.waitAllSucceeded(1)

	nodes, err := e.svc.ListNodes(context.Background(), e.actor, id)
	if err != nil {
		t.Fatalf("list nodes: %v", err)
	}
	if len(nodes) != 2 || nodes[0].AttemptCount != 2 {
		t.Fatalf("nodes = %+v; want the trigger retried once after the crash", nodes)
	}
	events, err := e.svc.ListEvents(context.Background(), e.actor, id)
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	var leaseExpired int
	for _, ev := range events {
		if ev.Type == "node.lease_expired" {
			leaseExpired++
		}
	}
	if leaseExpired != 1 {
		t.Errorf("node.lease_expired events = %d, want 1", leaseExpired)
	}
}
