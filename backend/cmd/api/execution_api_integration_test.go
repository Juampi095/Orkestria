package main

// Tests de API de ejecuciones y webhooks con el wiring real (spec §14:
// aislamiento entre tenants y autorización). newRouter no arranca el
// worker: las ejecuciones quedan en QUEUED, que es lo que se observa acá.

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// webhookDefinition: trigger webhook -> transform que lee del body.
const webhookDefinition = `{"schema_version": "1.0",
  "nodes": [
    {"id": "trigger_01", "type": "trigger.webhook"},
    {"id": "transform_01", "type": "data.transform", "config": {"fields": {"email":
      {"kind": "reference", "node_id": "trigger_01", "path": "/body/email"}}}}
  ],
  "edges": [{"id": "e1", "source_node_id": "trigger_01", "source_port": "next", "target_node_id": "transform_01"}]}`

// startManual ejecuta el workflow a mano y devuelve el id de la ejecución.
func (e *apiEnv) startManual(s session, workspace, workflowID string) string {
	e.t.Helper()
	var accepted struct {
		ExecutionID string `json:"execution_id"`
	}
	e.do(http.MethodPost, "/api/v1/workflows/"+workflowID+"/executions", s.token, workspace, `{"payload": {"email": "a@example.com"}}`).
		expect(http.StatusAccepted).decode(&accepted)
	return accepted.ExecutionID
}

// createPublishedWebhook crea y publica un workflow con trigger webhook.
func (e *apiEnv) createPublishedWebhook(s session, workspace string) string {
	e.t.Helper()
	var created struct {
		Workflow struct{ ID string } `json:"workflow"`
		Version  struct{ ID string } `json:"version"`
	}
	e.do(http.MethodPost, "/api/v1/workflows", s.token, workspace, `{"name": "Inbound", "definition": `+webhookDefinition+`}`).
		expect(http.StatusCreated).decode(&created)
	e.do(http.MethodPost, "/api/v1/workflows/"+created.Workflow.ID+"/publish", s.token, workspace,
		fmt.Sprintf(`{"version_id": %q}`, created.Version.ID)).expect(http.StatusOK)
	return created.Workflow.ID
}

// hook manda un request al endpoint público; secret e idempotencyKey vacíos omiten sus headers.
func (e *apiEnv) hook(publicIDAndQuery, secret, idempotencyKey, body string) response {
	e.t.Helper()
	req, err := http.NewRequest(http.MethodPost, e.server.URL+"/api/v1/hooks/"+publicIDAndQuery, strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "shop/1.0")
	req.Header.Set("Authorization", "Bearer not-for-the-workflow")
	if secret != "" {
		req.Header.Set("X-Orkestria-Webhook-Secret", secret)
	}
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	return e.send(req)
}

// executionsState resume las ejecuciones guardadas, para comprobar que un
// request rechazado no creó ni cambió nada.
func (e *apiEnv) executionsState() string {
	e.t.Helper()
	var state string
	err := e.pool.QueryRow(context.Background(),
		`SELECT coalesce(string_agg(status, ',' ORDER BY created_at, id), '') FROM workflow_executions`).Scan(&state)
	if err != nil {
		e.t.Fatalf("read executions state: %v", err)
	}
	return state
}

// executionOps son todas las operaciones sobre una ejecución existente y las
// de ejecución y webhook sobre su workflow.
func executionOps(workflowID, executionID string) []struct{ method, path, body string } {
	execution := "/api/v1/executions/" + executionID
	workflow := "/api/v1/workflows/" + workflowID
	return []struct{ method, path, body string }{
		{http.MethodGet, execution, ""},
		{http.MethodGet, execution + "/nodes", ""},
		{http.MethodGet, execution + "/events", ""},
		{http.MethodPost, execution + "/cancel", ""},
		{http.MethodPost, workflow + "/executions", `{}`},
		{http.MethodPost, workflow + "/webhook", ""},
		{http.MethodGet, workflow + "/webhook", ""},
	}
}

func TestAPIExecutionsTenantIsolation(t *testing.T) {
	env := newAPIEnv(t)
	workflowA, _ := env.createPublished(env.ownerA, env.workspaceA, "A's workflow")
	executionA := env.startManual(env.ownerA, env.workspaceA, workflowA)
	env.do(http.MethodPost, "/api/v1/workflows/"+workflowA+"/webhook", env.ownerA.token, env.workspaceA, "").expect(http.StatusOK)
	before := env.executionsState()

	t.Run("another workspace's executions and webhooks do not exist for its owner", func(t *testing.T) {
		ops := executionOps(workflowA, executionA)
		for _, op := range ops[:4] {
			env.do(op.method, op.path, env.ownerB.token, env.workspaceB, op.body).expect(http.StatusNotFound, "execution_not_found")
		}
		for _, op := range ops[4:] {
			env.do(op.method, op.path, env.ownerB.token, env.workspaceB, op.body).expect(http.StatusNotFound, "workflow_not_found")
		}
		for _, query := range []string{"", "?workflow_id=" + workflowA} {
			var list struct{ Items []struct{ ID string } }
			env.do(http.MethodGet, "/api/v1/executions"+query, env.ownerB.token, env.workspaceB, "").expect(http.StatusOK).decode(&list)
			if len(list.Items) != 0 {
				t.Errorf("workspace B lists %d executions (query %q), want none", len(list.Items), query)
			}
		}
	})

	t.Run("naming a workspace you do not belong to is forbidden", func(t *testing.T) {
		env.do(http.MethodGet, "/api/v1/executions", env.ownerB.token, env.workspaceA, "").expect(http.StatusForbidden, "forbidden")
		for _, op := range executionOps(workflowA, executionA) {
			env.do(op.method, op.path, env.ownerB.token, env.workspaceA, op.body).expect(http.StatusForbidden, "forbidden")
		}
	})

	if after := env.executionsState(); after != before {
		t.Errorf("rejected requests changed executions: %q -> %q", before, after)
	}
	// El webhook de A no se rotó: sigue con el secreto de su creación.
	var rotations int
	if err := env.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM workflow_webhook_endpoints WHERE workflow_id = $1 AND updated_at = created_at`, workflowA).Scan(&rotations); err != nil || rotations != 1 {
		t.Errorf("A's webhook was rotated by another workspace (err %v)", err)
	}
}

func TestAPIExecutionsAuthorizationByRole(t *testing.T) {
	env := newAPIEnv(t)
	workflowID, _ := env.createPublished(env.ownerA, env.workspaceA, "Lead routing")
	executionID := env.startManual(env.ownerA, env.workspaceA, workflowID)
	ops := executionOps(workflowID, executionID)

	t.Run("viewer reads executions but cannot run, cancel or manage webhooks", func(t *testing.T) {
		env.do(http.MethodGet, "/api/v1/executions", env.viewerA.token, env.workspaceA, "").expect(http.StatusOK)
		for _, op := range ops[:3] {
			env.do(op.method, op.path, env.viewerA.token, env.workspaceA, op.body).expect(http.StatusOK)
		}
		for _, op := range ops[3:] {
			env.do(op.method, op.path, env.viewerA.token, env.workspaceA, op.body).expect(http.StatusForbidden, "forbidden")
		}
		if got := env.executionsState(); got != "QUEUED" {
			t.Errorf("viewer changed executions: %s", got)
		}
	})

	t.Run("editor runs, cancels and manages the webhook", func(t *testing.T) {
		second := env.startManual(env.editorA, env.workspaceA, workflowID)
		var cancelled struct{ Status string }
		env.do(http.MethodPost, "/api/v1/executions/"+second+"/cancel", env.editorA.token, env.workspaceA, "").
			expect(http.StatusOK).decode(&cancelled)
		if cancelled.Status != "CANCELLED" {
			t.Errorf("queued execution cancelled to %s, want CANCELLED", cancelled.Status)
		}
		env.do(http.MethodPost, "/api/v1/executions/"+second+"/cancel", env.editorA.token, env.workspaceA, "").
			expect(http.StatusConflict, "execution_finished")
		env.do(http.MethodPost, "/api/v1/workflows/"+workflowID+"/webhook", env.editorA.token, env.workspaceA, "").expect(http.StatusOK)
		env.do(http.MethodGet, "/api/v1/workflows/"+workflowID+"/webhook", env.editorA.token, env.workspaceA, "").expect(http.StatusOK)
	})
}

func TestAPIWebhookEndToEnd(t *testing.T) {
	env := newAPIEnv(t)
	workflowID := env.createPublishedWebhook(env.ownerA, env.workspaceA)
	base := "/api/v1/workflows/" + workflowID

	env.do(http.MethodGet, base+"/webhook", env.ownerA.token, env.workspaceA, "").expect(http.StatusNotFound, "webhook_not_found")
	var creds struct {
		PublicID string `json:"public_id"`
		Path     string `json:"path"`
		Secret   string `json:"secret"`
	}
	env.do(http.MethodPost, base+"/webhook", env.ownerA.token, env.workspaceA, "").expect(http.StatusOK).decode(&creds)
	if creds.Path != "/api/v1/hooks/"+creds.PublicID || len(creds.Secret) != 43 {
		t.Fatalf("credentials = %+v", creds)
	}
	var metadata map[string]any
	env.do(http.MethodGet, base+"/webhook", env.ownerA.token, env.workspaceA, "").expect(http.StatusOK).decode(&metadata)
	if _, leaks := metadata["secret"]; leaks {
		t.Error("GET webhook returns the secret")
	}

	var first, replay struct {
		ExecutionID string `json:"execution_id"`
	}
	env.hook(creds.PublicID+"?order=42&order=43", creds.Secret, "order-42", `{"email": "a@example.com"}`).
		expect(http.StatusAccepted).decode(&first)
	env.hook(creds.PublicID, creds.Secret, "order-42", `{"other": "body"}`).expect(http.StatusOK).decode(&replay)
	if replay.ExecutionID != first.ExecutionID {
		t.Errorf("replay returned %s, want the original %s", replay.ExecutionID, first.ExecutionID)
	}

	t.Run("the execution stores only the filtered request", func(t *testing.T) {
		var x struct {
			TriggerType    string  `json:"trigger_type"`
			Status         string  `json:"status"`
			IdempotencyKey *string `json:"idempotency_key"`
			TriggerPayload struct {
				Body    map[string]string `json:"body"`
				Query   map[string]string `json:"query"`
				Headers map[string]string `json:"headers"`
			} `json:"trigger_payload"`
		}
		env.do(http.MethodGet, "/api/v1/executions/"+first.ExecutionID, env.viewerA.token, env.workspaceA, "").expect(http.StatusOK).decode(&x)
		p := x.TriggerPayload
		if x.TriggerType != "webhook" || x.Status != "QUEUED" || x.IdempotencyKey == nil || *x.IdempotencyKey != "order-42" {
			t.Errorf("execution = %+v", x)
		}
		if fmt.Sprint(p.Body, p.Query, p.Headers) != "map[email:a@example.com] map[order:42] map[content-type:application/json user-agent:shop/1.0]" {
			t.Errorf("trigger payload = %+v", p)
		}
	})

	t.Run("unknown id, missing or wrong secret are the same 404", func(t *testing.T) {
		env.hook(creds.PublicID, "wrong", "", `{}`).expect(http.StatusNotFound, "webhook_not_found")
		env.hook(creds.PublicID, "", "", `{}`).expect(http.StatusNotFound, "webhook_not_found")
		env.hook("AAAAAAAAAAAAAAAAAAAAAA", creds.Secret, "", `{}`).expect(http.StatusNotFound, "webhook_not_found")
		env.hook("not-even-22-chars", creds.Secret, "", `{}`).expect(http.StatusNotFound, "webhook_not_found")
	})

	t.Run("text Postgres cannot store is a 400, not a 500", func(t *testing.T) {
		env.hook(creds.PublicID, creds.Secret, "", `{"a": "\u0000"}`).expect(http.StatusBadRequest, "invalid_json")
		env.hook(creds.PublicID+"?k=%00", creds.Secret, "", `{}`).expect(http.StatusBadRequest, "bad_request")
		env.hook(creds.PublicID, creds.Secret, strings.Repeat("k", 256), `{}`).expect(http.StatusBadRequest, "invalid_idempotency_key")
		env.do(http.MethodPost, base+"/executions", env.ownerA.token, env.workspaceA, `{"payload": "\u0000"}`).expect(http.StatusBadRequest, "invalid_json")
		// encoding/json acepta estos, jsonb no.
		for _, body := range []string{`{"x": 1e1000000}`, `{"x": -1e-1000000}`, `{"x": 0e-20000}`, `{"a": "\ud800"}`, `{"a": "\udc00x"}`} {
			env.hook(creds.PublicID, creds.Secret, "", body).expect(http.StatusBadRequest, "invalid_json")
			env.do(http.MethodPost, base+"/executions", env.ownerA.token, env.workspaceA, `{"payload": `+body+`}`).
				expect(http.StatusBadRequest, "invalid_json")
		}
		// Los bordes de lo aceptado sí entran en jsonb.
		env.hook(creds.PublicID, creds.Secret, "edges", `{"e": "\ud83d\ude00", "n": [9.99e999, -1e-1000, 0e-1100, -0.0e1100]}`).expect(http.StatusAccepted)
	})

	t.Run("the trigger must match", func(t *testing.T) {
		env.do(http.MethodPost, base+"/executions", env.ownerA.token, env.workspaceA, `{}`).expect(http.StatusConflict, "trigger_mismatch")
		manualWorkflow, _ := env.createPublished(env.ownerA, env.workspaceA, "Manual")
		var manualHook struct {
			PublicID string `json:"public_id"`
			Secret   string `json:"secret"`
		}
		env.do(http.MethodPost, "/api/v1/workflows/"+manualWorkflow+"/webhook", env.ownerA.token, env.workspaceA, "").
			expect(http.StatusOK).decode(&manualHook)
		env.hook(manualHook.PublicID, manualHook.Secret, "", `{}`).expect(http.StatusConflict, "trigger_mismatch")
	})

	t.Run("rotating keeps the URL and retires the old secret", func(t *testing.T) {
		var rotated struct {
			PublicID string `json:"public_id"`
			Secret   string `json:"secret"`
		}
		env.do(http.MethodPost, base+"/webhook", env.editorA.token, env.workspaceA, "").expect(http.StatusOK).decode(&rotated)
		if rotated.PublicID != creds.PublicID || rotated.Secret == creds.Secret {
			t.Fatalf("rotation = %+v, want same public id and a new secret", rotated)
		}
		env.hook(creds.PublicID, creds.Secret, "", `{}`).expect(http.StatusNotFound, "webhook_not_found")
		env.hook(creds.PublicID, rotated.Secret, "order-42", `{}`).expect(http.StatusOK)

		// Pausado: nada nuevo, pero un reintento de lo ya aceptado sigue dando la original.
		env.do(http.MethodPost, base+"/pause", env.ownerA.token, env.workspaceA, "").expect(http.StatusOK)
		env.hook(creds.PublicID, rotated.Secret, "order-43", `{}`).expect(http.StatusConflict, "workflow_not_active")
		env.hook(creds.PublicID, rotated.Secret, "order-42", `{}`).expect(http.StatusOK)
	})

	t.Run("archived workflows cannot get a webhook", func(t *testing.T) {
		env.do(http.MethodPost, base+"/archive", env.ownerA.token, env.workspaceA, "").expect(http.StatusOK)
		env.do(http.MethodPost, base+"/webhook", env.ownerA.token, env.workspaceA, "").expect(http.StatusConflict, "workflow_archived")
	})
}

func TestAPIExecutionsListing(t *testing.T) {
	env := newAPIEnv(t)
	workflowID, _ := env.createPublished(env.ownerA, env.workspaceA, "Listed")
	other, _ := env.createPublished(env.ownerA, env.workspaceA, "Other")
	ids := map[string]bool{}
	for range 3 {
		ids[env.startManual(env.ownerA, env.workspaceA, workflowID)] = true
	}
	env.startManual(env.ownerA, env.workspaceA, other)
	cancelled := env.startManual(env.ownerA, env.workspaceA, other)
	env.do(http.MethodPost, "/api/v1/executions/"+cancelled+"/cancel", env.ownerA.token, env.workspaceA, "").expect(http.StatusOK)

	type page struct {
		Items []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"items"`
		NextCursor *string `json:"next_cursor"`
	}
	t.Run("pages through one workflow's executions", func(t *testing.T) {
		seen := map[string]bool{}
		query := "?limit=2&workflow_id=" + workflowID
		for pages := 0; ; pages++ {
			if pages > 3 {
				t.Fatal("pagination does not end")
			}
			var p page
			env.do(http.MethodGet, "/api/v1/executions"+query, env.viewerA.token, env.workspaceA, "").expect(http.StatusOK).decode(&p)
			for _, item := range p.Items {
				seen[item.ID] = true
			}
			if p.NextCursor == nil {
				break
			}
			query = "?limit=2&workflow_id=" + workflowID + "&cursor=" + *p.NextCursor
		}
		if fmt.Sprint(seen) != fmt.Sprint(ids) {
			t.Errorf("listed %v, want %v", seen, ids)
		}
	})

	t.Run("filters by status", func(t *testing.T) {
		var p page
		env.do(http.MethodGet, "/api/v1/executions?status=CANCELLED", env.viewerA.token, env.workspaceA, "").expect(http.StatusOK).decode(&p)
		if len(p.Items) != 1 || p.Items[0].ID != cancelled {
			t.Errorf("cancelled executions = %+v, want only %s", p.Items, cancelled)
		}
		env.do(http.MethodGet, "/api/v1/executions?status=DONE", env.viewerA.token, env.workspaceA, "").expect(http.StatusBadRequest, "bad_request")
	})

	t.Run("a workflow that is not active does not run", func(t *testing.T) {
		env.do(http.MethodPost, "/api/v1/workflows/"+other+"/pause", env.ownerA.token, env.workspaceA, "").expect(http.StatusOK)
		env.do(http.MethodPost, "/api/v1/workflows/"+other+"/executions", env.ownerA.token, env.workspaceA, `{}`).
			expect(http.StatusConflict, "workflow_not_active")
	})
}
