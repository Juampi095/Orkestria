package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	appexec "github.com/Juampi095/Orkestria/backend/internal/application/execution"
	"github.com/Juampi095/Orkestria/backend/internal/domain/execution"
	"github.com/Juampi095/Orkestria/backend/internal/platform/ids"
)

// routingDefinition: trigger -> normaliza el email -> condición; la rama true
// etiqueta el lead y la false termina sin más nodos.
const routingDefinition = `{
  "schema_version": "1.0",
  "nodes": [
    {"id": "start", "type": "trigger.manual"},
    {"id": "shape", "type": "data.transform", "config": {"fields": {
      "email": {"kind": "operation", "name": "lowercase", "args": [
        {"kind": "operation", "name": "trim", "args": [{"kind": "reference", "node_id": "start", "path": "/payload/email"}]}]}
    }}},
    {"id": "check", "type": "logic.condition", "config": {
      "left": {"kind": "reference", "node_id": "shape", "path": "/email"},
      "operator": "contains",
      "right": {"kind": "literal", "value": "@example.com"}
    }},
    {"id": "tag", "type": "data.transform", "config": {"fields": {
      "tag": {"kind": "literal", "value": "lead"},
      "email": {"kind": "reference", "node_id": "shape", "path": "/email"}
    }}}
  ],
  "edges": [
    {"id": "e1", "source_node_id": "start", "source_port": "next", "target_node_id": "shape"},
    {"id": "e2", "source_node_id": "shape", "source_port": "next", "target_node_id": "check"},
    {"id": "e3", "source_node_id": "check", "source_port": "true", "target_node_id": "tag"}
  ]
}`

// webhookDefinition: el webhook recibe un lead y el transform lo arma con
// datos del body, la query y los headers.
const webhookDefinition = `{
  "schema_version": "1.0",
  "nodes": [
    {"id": "hook", "type": "trigger.webhook"},
    {"id": "shape", "type": "data.transform", "config": {"fields": {
      "email": {"kind": "reference", "node_id": "hook", "path": "/body/email"},
      "source": {"kind": "reference", "node_id": "hook", "path": "/query/src"},
      "agent": {"kind": "reference", "node_id": "hook", "path": "/headers/user-agent"}
    }}}
  ],
  "edges": [{"id": "e1", "source_node_id": "hook", "source_port": "next", "target_node_id": "shape"}]
}`

// classifyDefinition usa un nodo que todavía no tiene runner (llega en M4).
const classifyDefinition = `{
  "schema_version": "1.0",
  "nodes": [
    {"id": "start", "type": "trigger.manual"},
    {"id": "call", "type": "ai.classify", "config": {"input": {"kind": "reference", "node_id": "start", "path": "/payload"}, "categories": ["sales", "support"]}}
  ],
  "edges": [{"id": "e1", "source_node_id": "start", "source_port": "next", "target_node_id": "call"}]
}`

// claimHookQueue es la cola real con un gancho que corre justo después de
// tomar un job: simula lo que pasa mientras el nodo se está ejecutando.
type claimHookQueue struct {
	*ExecutionRepository
	afterClaim func(c *execution.Claim)
}

func (q claimHookQueue) Claim(ctx context.Context, workerID string, now, leaseUntil time.Time) (*execution.Claim, error) {
	c, err := q.ExecutionRepository.Claim(ctx, workerID, now, leaseUntil)
	if c != nil && q.afterClaim != nil {
		q.afterClaim(c)
	}
	return c, err
}

// engineEnv conecta el servicio y el motor con los repositorios reales, como
// lo hará el wiring de U5, con un reloj que el test controla.
type engineEnv struct {
	svc        *appexec.Service
	engine     *appexec.Engine
	queue      *claimHookQueue
	repo       *ExecutionRepository
	workflowID string
	now        time.Time
	actor      appexec.Actor
}

func newEngineEnv(t *testing.T, definition string) *engineEnv {
	t.Helper()
	workflows, pool := newRepo(t)
	if _, err := pool.Exec(context.Background(), `INSERT INTO workspace_members (workspace_id, user_id, role)
		VALUES ('`+workspaceID+`', '`+userID+`', 'editor')`); err != nil {
		t.Fatalf("seed membership: %v", err)
	}
	w, v := createWorkflow(t, workflows, "Lead routing", definition)
	if _, err := publish(context.Background(), workflows, workspaceID, w.ID(), v.ID()); err != nil {
		t.Fatalf("publish: %v", err)
	}

	env := &engineEnv{
		repo:       NewExecutionRepository(pool),
		workflowID: w.ID(),
		now:        repoNow.Add(2 * time.Hour),
		actor:      appexec.Actor{UserID: userID, WorkspaceID: workspaceID},
	}
	clock := func() time.Time { return env.now }
	env.queue = &claimHookQueue{ExecutionRepository: env.repo}
	env.svc = appexec.NewService(appexec.Dependencies{
		Executions: env.repo, Webhooks: NewWebhookRepository(pool), Workflows: workflows,
		Members: NewMembershipRepository(pool), NewID: ids.NewUUID, NewToken: ids.NewToken, Now: clock,
	})
	env.engine = appexec.NewEngine(appexec.EngineDependencies{
		Queue: env.queue, Versions: workflows, WorkerID: "worker-test", Now: clock,
		Jitter: func() float64 { return 0 },
	})
	return env
}

func (env *engineEnv) start(t *testing.T, payload string) string {
	t.Helper()
	e, err := env.svc.StartManual(context.Background(), env.actor, env.workflowID, json.RawMessage(payload))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	return e.ID
}

// processOne procesa un job y falla si no había ninguno o si hubo error.
func (env *engineEnv) processOne(t *testing.T) {
	t.Helper()
	processed, err := env.engine.ProcessNext(context.Background())
	if !processed || err != nil {
		t.Fatalf("ProcessNext = %v, %v; want a processed job", processed, err)
	}
	env.now = env.now.Add(time.Millisecond)
}

// drain procesa jobs hasta vaciar la cola.
func (env *engineEnv) drain(t *testing.T) {
	t.Helper()
	for range 20 {
		processed, err := env.engine.ProcessNext(context.Background())
		if err != nil {
			t.Fatalf("ProcessNext: %v", err)
		}
		if !processed {
			return
		}
		env.now = env.now.Add(time.Millisecond)
	}
	t.Fatal("the queue did not drain after 20 jobs")
}

func (env *engineEnv) execution(t *testing.T, id string) execution.Execution {
	t.Helper()
	e, err := env.svc.GetExecution(context.Background(), env.actor, id)
	if err != nil {
		t.Fatalf("get execution: %v", err)
	}
	return e
}

func (env *engineEnv) nodes(t *testing.T, id string) []execution.NodeExecution {
	t.Helper()
	nodes, err := env.svc.ListNodes(context.Background(), env.actor, id)
	if err != nil {
		t.Fatalf("list nodes: %v", err)
	}
	return nodes
}

func nodeSummary(nodes []execution.NodeExecution) []string {
	out := make([]string, len(nodes))
	for i, n := range nodes {
		out[i] = n.NodeID + ":" + string(n.Status)
	}
	return out
}

func assertSameJSON(t *testing.T, what string, got json.RawMessage, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("%s is not JSON: %q", what, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("bad expectation for %s: %v", what, err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s = %s\nwant %s", what, got, want)
	}
}

func nodeError(t *testing.T, n execution.NodeExecution) execution.NodeError {
	t.Helper()
	var e execution.NodeError
	if err := json.Unmarshal(n.Error, &e); err != nil {
		t.Fatalf("node %s error_data %q: %v", n.NodeID, n.Error, err)
	}
	return e
}

func TestEngineRunsWorkflowsWithPostgres(t *testing.T) {
	env := newEngineEnv(t, routingDefinition)
	lead := env.start(t, `{"email": "  Ana@Example.COM "}`)
	other := env.start(t, `{"email": "bob@gmail.com"}`)
	env.drain(t)

	t.Run("true branch", func(t *testing.T) {
		e := env.execution(t, lead)
		if e.Status != execution.StatusSucceeded || e.FinishedAt == nil {
			t.Fatalf("status = %s, finished %v; want SUCCEEDED", e.Status, e.FinishedAt)
		}
		assertSameJSON(t, "final output", e.FinalOutput, `{"tag": "lead", "email": "ana@example.com"}`)

		nodes := env.nodes(t, lead)
		want := []string{"start:SUCCEEDED", "shape:SUCCEEDED", "check:SUCCEEDED", "tag:SUCCEEDED"}
		if got := nodeSummary(nodes); !slices.Equal(got, want) {
			t.Fatalf("nodes = %v, want %v", got, want)
		}
		assertSameJSON(t, "trigger output", nodes[0].Output, `{"payload": {"email": "  Ana@Example.COM "},
			"trigger_type": "manual", "received_at": "`+e.CreatedAt.Format(time.RFC3339Nano)+`"}`)
		assertSameJSON(t, "transform input", nodes[1].Input, `{}`)
		assertSameJSON(t, "condition input", nodes[2].Input, `{"left": "ana@example.com", "right": "@example.com"}`)
		assertSameJSON(t, "condition output", nodes[2].Output, `{"matched": true}`)
	})

	t.Run("false branch without edge", func(t *testing.T) {
		e := env.execution(t, other)
		if e.Status != execution.StatusSucceeded {
			t.Fatalf("status = %s, want SUCCEEDED", e.Status)
		}
		assertSameJSON(t, "final output", e.FinalOutput, `{"matched": false}`)
		want := []string{"start:SUCCEEDED", "shape:SUCCEEDED", "check:SUCCEEDED"}
		if got := nodeSummary(env.nodes(t, other)); !slices.Equal(got, want) {
			t.Errorf("nodes = %v, want %v (the false branch creates no nodes)", got, want)
		}
	})

	t.Run("event history", func(t *testing.T) {
		events, err := env.svc.ListEvents(context.Background(), env.actor, other)
		if err != nil {
			t.Fatalf("list events: %v", err)
		}
		got := make([]execution.EventType, len(events))
		for i, ev := range events {
			got[i] = ev.Type
		}
		want := []execution.EventType{
			"execution.queued", "node.queued",
			"node.started", "execution.started", "node.succeeded", "node.queued",
			"node.started", "node.succeeded", "node.queued",
			"node.started", "node.succeeded", "execution.succeeded",
		}
		if !slices.Equal(got, want) {
			t.Errorf("events = %v\nwant %v", got, want)
		}
	})
}

// toNumberDefinition convierte un texto del payload a número.
const toNumberDefinition = `{
  "schema_version": "1.0",
  "nodes": [
    {"id": "start", "type": "trigger.manual"},
    {"id": "parse", "type": "data.transform", "config": {"fields": {
      "n": {"kind": "operation", "name": "to_number", "args": [{"kind": "reference", "node_id": "start", "path": "/payload/n"}]}
    }}}
  ],
  "edges": [{"id": "e1", "source_node_id": "start", "source_port": "next", "target_node_id": "parse"}]
}`

func TestEngineFailsNodesWithPostgres(t *testing.T) {
	tests := []struct {
		name       string
		definition string
		payload    string
		wantNodes  []string
		wantCode   string
	}{
		// Válido para JSON pero fuera del rango de numeric en PostgreSQL: si
		// llegara a la salida, el Complete fallaría y el job quedaría trabado.
		{"number out of range", toNumberDefinition, `{"n": "1e200000"}`,
			[]string{"start:SUCCEEDED", "parse:FAILED"}, "invalid_number"},
		{"node without runner", classifyDefinition, `{}`,
			[]string{"start:SUCCEEDED", "call:FAILED"}, appexec.CodeUnsupportedNode},
		{"type mismatch at runtime", routingDefinition, `{"email": 42}`,
			[]string{"start:SUCCEEDED", "shape:FAILED"}, "type_mismatch"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newEngineEnv(t, tt.definition)
			id := env.start(t, tt.payload)
			env.drain(t)

			if e := env.execution(t, id); e.Status != execution.StatusFailed || e.FinalOutput != nil {
				t.Fatalf("status = %s, final output %s; want FAILED without output", e.Status, e.FinalOutput)
			}
			nodes := env.nodes(t, id)
			if got := nodeSummary(nodes); !slices.Equal(got, tt.wantNodes) {
				t.Fatalf("nodes = %v, want %v", got, tt.wantNodes)
			}
			failed := nodes[len(nodes)-1]
			if got := nodeError(t, failed); got.Kind != execution.ErrorPermanent || got.Code != tt.wantCode {
				t.Errorf("error = %+v, want permanent %s", got, tt.wantCode)
			}
			if failed.AttemptCount != 1 {
				t.Errorf("attempts = %d, want 1 (permanent errors are not retried)", failed.AttemptCount)
			}
		})
	}
}

func TestEngineCancellationWithPostgres(t *testing.T) {
	t.Run("between nodes", func(t *testing.T) {
		env := newEngineEnv(t, routingDefinition)
		id := env.start(t, `{"email": "ana@example.com"}`)
		env.processOne(t) // trigger; el transform queda en la cola

		e, err := env.svc.RequestCancel(context.Background(), env.actor, id)
		if err != nil || e.Status != execution.StatusCancelled {
			t.Fatalf("cancel = %s, %v; want CANCELLED right away", e.Status, err)
		}
		env.drain(t)
		want := []string{"start:SUCCEEDED", "shape:CANCELLED"}
		if got := nodeSummary(env.nodes(t, id)); !slices.Equal(got, want) {
			t.Errorf("nodes = %v, want %v", got, want)
		}
	})

	t.Run("while a node runs", func(t *testing.T) {
		env := newEngineEnv(t, routingDefinition)
		id := env.start(t, `{"email": "ana@example.com"}`)
		env.processOne(t) // trigger

		// El pedido llega con el transform tomado: queda CANCEL_REQUESTED y el
		// motor cierra la ejecución al terminar el nodo, sin encolar el siguiente.
		env.queue.afterClaim = func(*execution.Claim) {
			e, err := env.svc.RequestCancel(context.Background(), env.actor, id)
			if err != nil || e.Status != execution.StatusCancelRequested {
				t.Errorf("cancel = %s, %v; want CANCEL_REQUESTED", e.Status, err)
			}
		}
		env.processOne(t)
		env.queue.afterClaim = nil
		env.drain(t)

		if e := env.execution(t, id); e.Status != execution.StatusCancelled {
			t.Fatalf("status = %s, want CANCELLED", e.Status)
		}
		want := []string{"start:SUCCEEDED", "shape:SUCCEEDED"}
		if got := nodeSummary(env.nodes(t, id)); !slices.Equal(got, want) {
			t.Errorf("nodes = %v, want %v", got, want)
		}
	})
}

func TestEngineRuntimeLimitWithPostgres(t *testing.T) {
	env := newEngineEnv(t, routingDefinition)
	id := env.start(t, `{"email": "ana@example.com"}`)
	env.processOne(t) // trigger: la ejecución empieza acá

	env.now = env.now.Add(appexec.MaxRuntime)
	env.drain(t)

	if e := env.execution(t, id); e.Status != execution.StatusFailed {
		t.Fatalf("status = %s, want FAILED", e.Status)
	}
	nodes := env.nodes(t, id)
	if got := nodeError(t, nodes[len(nodes)-1]); got.Code != appexec.CodeExecutionTimeout {
		t.Errorf("error = %+v, want %s", got, appexec.CodeExecutionTimeout)
	}
}

// TestEngineWebhookLifecycle recorre el webhook de punta a punta con los
// repositorios reales: crear, disparar, deduplicar, rotar y procesar.
func TestEngineWebhookLifecycle(t *testing.T) {
	env := newEngineEnv(t, webhookDefinition)
	ctx := context.Background()
	creds, err := env.svc.RotateWebhook(ctx, env.actor, env.workflowID)
	if err != nil {
		t.Fatalf("create webhook: %v", err)
	}
	req := appexec.WebhookRequest{
		Body:           json.RawMessage(`{"email": "ana@example.com"}`),
		Query:          map[string]string{"src": "ads"},
		Headers:        map[string]string{"user-agent": "curl/8"},
		IdempotencyKey: "lead-1",
	}
	first, err := env.svc.StartFromWebhook(ctx, creds.Endpoint.PublicID, creds.Secret, req)
	if err != nil || first.Replayed {
		t.Fatalf("first request: %+v, %v", first, err)
	}

	replay, err := env.svc.StartFromWebhook(ctx, creds.Endpoint.PublicID, creds.Secret, req)
	if err != nil || !replay.Replayed || replay.Execution.ID != first.Execution.ID {
		t.Fatalf("replay = %+v, %v; want the first execution", replay, err)
	}

	rotated, err := env.svc.RotateWebhook(ctx, env.actor, env.workflowID)
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if rotated.Endpoint.PublicID != creds.Endpoint.PublicID || rotated.Secret == creds.Secret {
		t.Fatalf("rotation must keep the URL and change the secret: %+v", rotated)
	}
	if _, err := env.svc.StartFromWebhook(ctx, creds.Endpoint.PublicID, creds.Secret, req); !errors.Is(err, execution.ErrWebhookNotFound) {
		t.Errorf("old secret after rotating: err = %v, want ErrWebhookNotFound", err)
	}
	// La clave sigue valiendo después de rotar: es el mismo endpoint.
	again, err := env.svc.StartFromWebhook(ctx, creds.Endpoint.PublicID, rotated.Secret, req)
	if err != nil || !again.Replayed || again.Execution.ID != first.Execution.ID {
		t.Errorf("replay with the new secret = %+v, %v", again, err)
	}

	env.drain(t)
	e := env.execution(t, first.Execution.ID)
	if e.Status != execution.StatusSucceeded || e.TriggerType != execution.TriggerWebhook || e.IdempotencyKey != "lead-1" {
		t.Fatalf("execution = %+v", e)
	}
	assertSameJSON(t, "final output", e.FinalOutput, `{"email": "ana@example.com", "source": "ads", "agent": "curl/8"}`)
	if got := nodeSummary(env.nodes(t, e.ID)); !slices.Equal(got, []string{"hook:SUCCEEDED", "shape:SUCCEEDED"}) {
		t.Errorf("nodes = %v", got)
	}
}

func TestEngineWebhookRejectedWhenPaused(t *testing.T) {
	env := newEngineEnv(t, webhookDefinition)
	ctx := context.Background()
	creds, err := env.svc.RotateWebhook(ctx, env.actor, env.workflowID)
	if err != nil {
		t.Fatalf("create webhook: %v", err)
	}
	if _, err := env.repo.pool.Exec(ctx, `UPDATE workflows SET status = 'PAUSED' WHERE id = $1`, env.workflowID); err != nil {
		t.Fatal(err)
	}
	_, err = env.svc.StartFromWebhook(ctx, creds.Endpoint.PublicID, creds.Secret, appexec.WebhookRequest{Body: json.RawMessage(`{}`)})
	if !errors.Is(err, execution.ErrWorkflowNotActive) {
		t.Fatalf("err = %v, want ErrWorkflowNotActive", err)
	}
}
