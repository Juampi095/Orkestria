package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	appexec "github.com/Juampi095/Orkestria/backend/internal/application/execution"
	domain "github.com/Juampi095/Orkestria/backend/internal/domain/execution"
)

const testExecutionID = "3d2c1b0a-9f8e-4d7c-8b6a-5f4e3d2c1b0a"

// fakeExecutions implementa ExecutionService y WebhookService: registra la
// última llamada y devuelve lo configurado.
type fakeExecutions struct {
	call     string
	actor    appexec.Actor
	targetID string // workflow o ejecución del path
	payload  json.RawMessage
	listIn   appexec.ListExecutionsInput
	publicID string
	secret   string
	hookReq  appexec.WebhookRequest

	execution domain.Execution
	page      appexec.ExecutionPage
	nodes     []domain.NodeExecution
	events    []domain.Event
	creds     appexec.WebhookCredentials
	endpoint  domain.WebhookEndpoint
	start     appexec.WebhookStart
	err       error
}

func (f *fakeExecutions) record(call string, actor appexec.Actor, targetID string) {
	f.call, f.actor, f.targetID = call, actor, targetID
}

func (f *fakeExecutions) StartManual(_ context.Context, actor appexec.Actor, workflowID string, payload json.RawMessage) (domain.Execution, error) {
	f.record("StartManual", actor, workflowID)
	f.payload = payload
	return f.execution, f.err
}

func (f *fakeExecutions) RequestCancel(_ context.Context, actor appexec.Actor, executionID string) (domain.Execution, error) {
	f.record("RequestCancel", actor, executionID)
	return f.execution, f.err
}

func (f *fakeExecutions) GetExecution(_ context.Context, actor appexec.Actor, executionID string) (domain.Execution, error) {
	f.record("GetExecution", actor, executionID)
	return f.execution, f.err
}

func (f *fakeExecutions) ListExecutions(_ context.Context, actor appexec.Actor, in appexec.ListExecutionsInput) (appexec.ExecutionPage, error) {
	f.record("ListExecutions", actor, "")
	f.listIn = in
	return f.page, f.err
}

func (f *fakeExecutions) ListNodes(_ context.Context, actor appexec.Actor, executionID string) ([]domain.NodeExecution, error) {
	f.record("ListNodes", actor, executionID)
	return f.nodes, f.err
}

func (f *fakeExecutions) ListEvents(_ context.Context, actor appexec.Actor, executionID string) ([]domain.Event, error) {
	f.record("ListEvents", actor, executionID)
	return f.events, f.err
}

func (f *fakeExecutions) RotateWebhook(_ context.Context, actor appexec.Actor, workflowID string) (appexec.WebhookCredentials, error) {
	f.record("RotateWebhook", actor, workflowID)
	return f.creds, f.err
}

func (f *fakeExecutions) GetWebhook(_ context.Context, actor appexec.Actor, workflowID string) (domain.WebhookEndpoint, error) {
	f.record("GetWebhook", actor, workflowID)
	return f.endpoint, f.err
}

func (f *fakeExecutions) StartFromWebhook(_ context.Context, publicID, secret string, req appexec.WebhookRequest) (appexec.WebhookStart, error) {
	f.call, f.publicID, f.secret, f.hookReq = "StartFromWebhook", publicID, secret, req
	return f.start, f.err
}

func newExecutionRouter(f *fakeExecutions, now func() time.Time) http.Handler {
	if now == nil {
		now = func() time.Time { return testNow }
	}
	return NewRouter(discardLogger(), Dependencies{
		DB:         fakePinger{},
		Auth:       &fakeAuth{},
		Tokens:     fakeVerifier{session: testSession},
		Executions: f,
		Webhooks:   f,
		Now:        now,
	})
}

var testActor = appexec.Actor{UserID: testSession.UserID, WorkspaceID: testWorkspaceID}

func sampleExecution() domain.Execution {
	started := testNow.Add(time.Second)
	return domain.Execution{
		ID: testExecutionID, WorkspaceID: testWorkspaceID, WorkflowID: testWorkflowID, WorkflowVersionID: testVersionID,
		TriggerType: domain.TriggerManual, Status: domain.StatusRunning,
		TriggerPayload: json.RawMessage(`{"email":"a@example.com"}`),
		CreatedAt:      testNow, StartedAt: &started,
	}
}

func TestExecutionEndpointsRequireAuthAndWorkspace(t *testing.T) {
	routes := []struct{ method, path string }{
		{http.MethodPost, "/api/v1/workflows/" + testWorkflowID + "/executions"},
		{http.MethodGet, "/api/v1/executions"},
		{http.MethodGet, "/api/v1/executions/" + testExecutionID},
		{http.MethodGet, "/api/v1/executions/" + testExecutionID + "/nodes"},
		{http.MethodGet, "/api/v1/executions/" + testExecutionID + "/events"},
		{http.MethodPost, "/api/v1/executions/" + testExecutionID + "/cancel"},
		{http.MethodPost, "/api/v1/workflows/" + testWorkflowID + "/webhook"},
		{http.MethodGet, "/api/v1/workflows/" + testWorkflowID + "/webhook"},
	}
	for _, rt := range routes {
		t.Run(rt.method+" "+rt.path, func(t *testing.T) {
			f := &fakeExecutions{}
			router := newExecutionRouter(f, nil)

			noToken := httptest.NewRequest(rt.method, rt.path, nil)
			noToken.Header.Set(workspaceHeader, testWorkspaceID)
			assertError(t, serve(router, noToken), http.StatusUnauthorized, codeUnauthenticated)

			noWorkspace := workflowRequest(rt.method, rt.path, "{}")
			noWorkspace.Header.Del(workspaceHeader)
			assertError(t, serve(router, noWorkspace), http.StatusBadRequest, codeMissingWorkspace)

			if f.call != "" {
				t.Errorf("use case %s was called without auth or workspace", f.call)
			}
		})
	}
}

func TestStartExecutionEndpoint(t *testing.T) {
	path := "/api/v1/workflows/" + testWorkflowID + "/executions"

	t.Run("queues the execution and points to it", func(t *testing.T) {
		f := &fakeExecutions{execution: domain.Execution{ID: testExecutionID}}
		rec := serve(newExecutionRouter(f, nil), workflowRequest(http.MethodPost, path, `{"payload": {"email": "a@example.com", "big": 1e400}}`))

		if rec.Code != http.StatusAccepted {
			t.Fatalf("status = %d, want 202 (body %s)", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Location"); got != "/api/v1/executions/"+testExecutionID {
			t.Errorf("Location = %q", got)
		}
		var body map[string]any
		decodeBody(t, rec, &body)
		if len(body) != 1 || body["execution_id"] != testExecutionID {
			t.Errorf("body = %v, want only execution_id", body)
		}
		if f.call != "StartManual" || f.actor != testActor || f.targetID != testWorkflowID {
			t.Errorf("called %s(%+v, %s)", f.call, f.actor, f.targetID)
		}
		// El payload llega tal cual, incluso un número fuera del rango de float64.
		if string(f.payload) != `{"email": "a@example.com", "big": 1e400}` {
			t.Errorf("payload = %s", f.payload)
		}
	})

	t.Run("an omitted payload is left to the use case", func(t *testing.T) {
		f := &fakeExecutions{execution: domain.Execution{ID: testExecutionID}}
		rec := serve(newExecutionRouter(f, nil), workflowRequest(http.MethodPost, path, `{}`))
		if rec.Code != http.StatusAccepted || f.payload != nil {
			t.Errorf("status = %d, payload = %q; want 202 and no payload", rec.Code, f.payload)
		}
	})

	rejected := []struct {
		name, body string
		status     int
		code       string
	}{
		{"no body", "", http.StatusBadRequest, codeInvalidJSON},
		{"unknown field", `{"input": {}}`, http.StatusBadRequest, codeInvalidJSON},
		{"NUL in a value", `{"payload": {"name": "a\u0000b"}}`, http.StatusBadRequest, codeInvalidJSON},
		{"NUL in a key", `{"payload": {"a\u0000": 1}}`, http.StatusBadRequest, codeInvalidJSON},
		{"invalid UTF-8", "{\"payload\": \"\xff\xfe\"}", http.StatusBadRequest, codeInvalidJSON},
		{"a number too large for Postgres", `{"payload": {"x": 1e1000000}}`, http.StatusBadRequest, codeInvalidJSON},
		{"a number above the supported range", `{"payload": [1e1000]}`, http.StatusBadRequest, codeInvalidJSON},
		{"a number below the supported range", `{"payload": -1e-1001}`, http.StatusBadRequest, codeInvalidJSON},
		{"a zero with a huge negative exponent", `{"payload": {"x": 0e-16383}}`, http.StatusBadRequest, codeInvalidJSON},
		{"a zero with an exponent Postgres cannot store", `{"payload": [0e-20000]}`, http.StatusBadRequest, codeInvalidJSON},
		{"a number longer than 100 characters", `{"payload": 1` + strings.Repeat("0", 100) + `}`, http.StatusBadRequest, codeInvalidJSON},
		{"a lone high surrogate", `{"payload": "\ud800"}`, http.StatusBadRequest, codeInvalidJSON},
		{"a high surrogate before another escape", `{"payload": "\ud800\n"}`, http.StatusBadRequest, codeInvalidJSON},
		{"a high surrogate before an escaped backslash", `{"payload": "\uD800\\u0041"}`, http.StatusBadRequest, codeInvalidJSON},
		{"two high surrogates", `{"payload": "\ud800\ud800"}`, http.StatusBadRequest, codeInvalidJSON},
		{"a lone low surrogate in a key", `{"payload": {"\udc00x": 1}}`, http.StatusBadRequest, codeInvalidJSON},
		{"too large", `{"payload": "` + strings.Repeat("x", maxExecutionBodyBytes) + `"}`, http.StatusRequestEntityTooLarge, codeBodyTooLarge},
	}
	for _, tt := range rejected {
		t.Run("rejects "+tt.name, func(t *testing.T) {
			f := &fakeExecutions{}
			assertError(t, serve(newExecutionRouter(f, nil), workflowRequest(http.MethodPost, path, tt.body)), tt.status, tt.code)
			if f.call != "" {
				t.Errorf("use case called with an invalid body")
			}
		})
	}

	accepted := []struct{ name, payload string }{
		{"a text that only looks like an escaped NUL", `"\\u0000"`},
		{"a text that only looks like a surrogate escape", `"\\ud800"`},
		{"a surrogate pair", `"\ud83d\ude00 \uD83D\uDE00"`},
		{"an escaped emoji next to other escapes", `{"k\"": "\t\ud83d\ude00\\"}`},
		{"numbers at the edges of the range", `[0, -0.0, 9.99e999, -1e-1000, 1` + strings.Repeat("0", 99) + `]`},
	}
	for _, tt := range accepted {
		t.Run("accepts "+tt.name, func(t *testing.T) {
			f := &fakeExecutions{execution: domain.Execution{ID: testExecutionID}}
			rec := serve(newExecutionRouter(f, nil), workflowRequest(http.MethodPost, path, `{"payload": `+tt.payload+`}`))
			if rec.Code != http.StatusAccepted {
				t.Errorf("status = %d, want 202 (body %s)", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestListExecutionsEndpoint(t *testing.T) {
	t.Run("passes filters and returns summaries with a cursor that round-trips", func(t *testing.T) {
		next := domain.ExecutionCursor{CreatedAt: testNow.Add(-time.Minute), ID: testExecutionID}
		f := &fakeExecutions{page: appexec.ExecutionPage{Executions: []domain.Execution{sampleExecution()}, Next: &next}}
		router := newExecutionRouter(f, nil)
		rec := serve(router, workflowRequest(http.MethodGet, "/api/v1/executions?workflow_id="+testWorkflowID+"&status=FAILED&limit=10", ""))

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d (body %s)", rec.Code, rec.Body.String())
		}
		want := appexec.ListExecutionsInput{Filter: domain.ExecutionFilter{WorkflowID: testWorkflowID, Status: domain.StatusFailed}, Limit: 10}
		if f.actor != testActor || fmt.Sprint(f.listIn) != fmt.Sprint(want) {
			t.Errorf("called with %+v, %+v; want %+v", f.actor, f.listIn, want)
		}
		var body struct {
			Items      []map[string]any `json:"items"`
			NextCursor *string          `json:"next_cursor"`
		}
		decodeBody(t, rec, &body)
		if len(body.Items) != 1 || body.Items[0]["id"] != testExecutionID || body.Items[0]["status"] != "RUNNING" {
			t.Fatalf("items = %v", body.Items)
		}
		// El listado es un resumen: los payloads solo salen en el detalle.
		for _, field := range []string{"trigger_payload", "final_output", "idempotency_key"} {
			if _, ok := body.Items[0][field]; ok {
				t.Errorf("list item includes %s", field)
			}
		}
		if body.NextCursor == nil {
			t.Fatal("next_cursor is null")
		}

		serve(router, workflowRequest(http.MethodGet, "/api/v1/executions?cursor="+*body.NextCursor, ""))
		if f.listIn.After == nil || !f.listIn.After.CreatedAt.Equal(next.CreatedAt) || f.listIn.After.ID != next.ID {
			t.Errorf("cursor decoded to %+v, want %+v", f.listIn.After, next)
		}
	})

	t.Run("last page has a null cursor and an empty list is []", func(t *testing.T) {
		f := &fakeExecutions{}
		rec := serve(newExecutionRouter(f, nil), workflowRequest(http.MethodGet, "/api/v1/executions", ""))
		if body := strings.TrimSpace(rec.Body.String()); body != `{"items":[],"next_cursor":null}` {
			t.Errorf("body = %s", body)
		}
	})

	for _, query := range []string{"limit=0", "limit=101", "limit=x", "cursor=not-a-cursor"} {
		t.Run("rejects "+query, func(t *testing.T) {
			f := &fakeExecutions{}
			rec := serve(newExecutionRouter(f, nil), workflowRequest(http.MethodGet, "/api/v1/executions?"+query, ""))
			if rec.Code != http.StatusBadRequest || f.call != "" {
				t.Errorf("status = %d, use case %q; want 400 without calling it", rec.Code, f.call)
			}
		})
	}
}

func TestGetExecutionEndpoint(t *testing.T) {
	x := sampleExecution()
	x.Status = domain.StatusSucceeded
	x.FinalOutput = json.RawMessage(`{"ok":true}`)
	finished := testNow.Add(2 * time.Second)
	x.FinishedAt = &finished
	f := &fakeExecutions{execution: x}
	rec := serve(newExecutionRouter(f, nil), workflowRequest(http.MethodGet, "/api/v1/executions/"+testExecutionID, ""))

	if f.call != "GetExecution" || f.actor != testActor || f.targetID != testExecutionID {
		t.Errorf("called %s(%+v, %s)", f.call, f.actor, f.targetID)
	}
	want := `{"id":"` + testExecutionID + `","workspace_id":"` + testWorkspaceID + `","workflow_id":"` + testWorkflowID +
		`","workflow_version_id":"` + testVersionID + `","trigger_type":"manual","status":"SUCCEEDED",` +
		`"created_at":"2026-12-10T12:00:00Z","started_at":"2026-12-10T12:00:01Z","finished_at":"2026-12-10T12:00:02Z",` +
		`"cancel_requested_at":null,"idempotency_key":null,"trigger_payload":{"email":"a@example.com"},"final_output":{"ok":true}}`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("body =\n%s\nwant\n%s", got, want)
	}
}

func TestCancelExecutionEndpoint(t *testing.T) {
	x := sampleExecution()
	x.Status = domain.StatusCancelRequested
	f := &fakeExecutions{execution: x}
	rec := serve(newExecutionRouter(f, nil), workflowRequest(http.MethodPost, "/api/v1/executions/"+testExecutionID+"/cancel", ""))

	var body struct{ Status string }
	decodeBody(t, rec, &body)
	if rec.Code != http.StatusOK || body.Status != "CANCEL_REQUESTED" {
		t.Errorf("status = %d, execution status %q", rec.Code, body.Status)
	}
	if f.call != "RequestCancel" || f.actor != testActor || f.targetID != testExecutionID {
		t.Errorf("called %s(%+v, %s)", f.call, f.actor, f.targetID)
	}
}

func TestExecutionHistoryEndpoints(t *testing.T) {
	t.Run("nodes", func(t *testing.T) {
		f := &fakeExecutions{nodes: []domain.NodeExecution{{
			ID: "n1", ExecutionID: testExecutionID, NodeID: "trigger_01", NodeType: "trigger.manual",
			Status: domain.NodeFailed, AttemptCount: 3, Input: json.RawMessage(`{}`),
			Error: json.RawMessage(`{"kind":"retryable","code":"internal_error","message":"m"}`), CreatedAt: testNow,
		}}}
		rec := serve(newExecutionRouter(f, nil), workflowRequest(http.MethodGet, "/api/v1/executions/"+testExecutionID+"/nodes", ""))
		want := `{"items":[{"id":"n1","node_id":"trigger_01","node_type":"trigger.manual","status":"FAILED","attempt_count":3,` +
			`"input":{},"output":null,"error":{"kind":"retryable","code":"internal_error","message":"m"},` +
			`"created_at":"2026-12-10T12:00:00Z","started_at":null,"finished_at":null}]}`
		if got := strings.TrimSpace(rec.Body.String()); got != want || f.call != "ListNodes" || f.targetID != testExecutionID {
			t.Errorf("%s(%s) body =\n%s\nwant\n%s", f.call, f.targetID, got, want)
		}
	})

	t.Run("events", func(t *testing.T) {
		f := &fakeExecutions{events: []domain.Event{
			{ID: "e1", Sequence: 1, Type: domain.EventExecutionQueued, Payload: json.RawMessage(`{}`), OccurredAt: testNow},
			{ID: "e2", NodeExecutionID: "n1", Sequence: 2, Type: domain.EventNodeQueued, Payload: json.RawMessage(`{"node_id":"t"}`), OccurredAt: testNow},
		}}
		rec := serve(newExecutionRouter(f, nil), workflowRequest(http.MethodGet, "/api/v1/executions/"+testExecutionID+"/events", ""))
		want := `{"items":[{"id":"e1","node_execution_id":null,"sequence":1,"type":"execution.queued","payload":{},"occurred_at":"2026-12-10T12:00:00Z"},` +
			`{"id":"e2","node_execution_id":"n1","sequence":2,"type":"node.queued","payload":{"node_id":"t"},"occurred_at":"2026-12-10T12:00:00Z"}]}`
		if got := strings.TrimSpace(rec.Body.String()); got != want || f.call != "ListEvents" {
			t.Errorf("%s body =\n%s\nwant\n%s", f.call, got, want)
		}
	})
}

func TestExecutionErrorMapping(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"forbidden", appexec.ErrForbidden, http.StatusForbidden, codeForbidden},
		{"not active", fmt.Errorf("create execution: %w", domain.ErrWorkflowNotActive), http.StatusConflict, codeWorkflowNotActive},
		{"not a manual trigger", appexec.ErrTriggerNotManual, http.StatusConflict, codeTriggerMismatch},
		{"not a webhook trigger", appexec.ErrTriggerNotWebhook, http.StatusConflict, codeTriggerMismatch},
		{"invalid status filter", appexec.ErrInvalidStatusFilter, http.StatusBadRequest, codeBadRequest},
		{"execution not found", fmt.Errorf("get execution: %w", domain.ErrExecutionNotFound), http.StatusNotFound, codeExecutionNotFound},
		{"execution finished", domain.ErrExecutionFinished, http.StatusConflict, codeExecutionFinished},
		{"webhook not found", domain.ErrWebhookNotFound, http.StatusNotFound, codeWebhookNotFound},
		{"invalid idempotency key", appexec.ErrInvalidIdempotencyKey, http.StatusBadRequest, codeInvalidIdemKey},
		{"unexpected", errors.New("find webhook: dial 10.0.0.5"), http.StatusInternalServerError, codeInternal},
	}
	t.Run("every route answers the use case's error", func(t *testing.T) {
		routes := []struct{ method, path, body string }{
			{http.MethodPost, "/api/v1/workflows/" + testWorkflowID + "/executions", `{}`},
			{http.MethodGet, "/api/v1/executions", ""},
			{http.MethodGet, "/api/v1/executions/" + testExecutionID, ""},
			{http.MethodGet, "/api/v1/executions/" + testExecutionID + "/nodes", ""},
			{http.MethodGet, "/api/v1/executions/" + testExecutionID + "/events", ""},
			{http.MethodPost, "/api/v1/workflows/" + testWorkflowID + "/webhook", ""},
			{http.MethodGet, "/api/v1/workflows/" + testWorkflowID + "/webhook", ""},
		}
		for _, rt := range routes {
			f := &fakeExecutions{err: appexec.ErrForbidden}
			assertError(t, serve(newExecutionRouter(f, nil), workflowRequest(rt.method, rt.path, rt.body)), http.StatusForbidden, codeForbidden)
		}
		f := &fakeExecutions{err: domain.ErrWebhookNotFound}
		assertError(t, serve(newExecutionRouter(f, nil), hookRequest("", `{}`)), http.StatusNotFound, codeWebhookNotFound)
	})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeExecutions{err: tt.err}
			rec := serve(newExecutionRouter(f, nil), workflowRequest(http.MethodPost, "/api/v1/executions/"+testExecutionID+"/cancel", ""))
			assertError(t, rec, tt.status, tt.code)
			if body := rec.Body.String(); strings.Contains(body, "10.0.0.5") || strings.Contains(body, "get execution") {
				t.Errorf("body leaks internal error: %s", body)
			}
		})
	}
}
