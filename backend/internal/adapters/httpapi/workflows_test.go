package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Juampi095/Orkestria/backend/internal/application/authoring"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

const (
	testWorkspaceID = "6f1c1a52-6f43-4a51-9d0c-6f3f0e8f1a01"
	testWorkflowID  = "0b8e1f0e-2a7c-4d5e-8f1a-3c2b1a0f9e88"
	testVersionID   = "9a7b6c5d-4e3f-4a1b-8c2d-1e0f9a8b7c6d"
)

// fakeWorkflows registra la última llamada y devuelve lo configurado.
type fakeWorkflows struct {
	call       string // nombre del método llamado
	actor      authoring.Actor
	workflowID string
	versionID  string
	definition []byte
	createIn   authoring.CreateWorkflowInput
	listIn     authoring.ListWorkflowsInput

	workflow *workflow.Workflow
	version  *workflow.Version
	page     authoring.WorkflowPage
	details  authoring.WorkflowDetails
	err      error
}

func (f *fakeWorkflows) record(call string, actor authoring.Actor, workflowID string) {
	f.call, f.actor, f.workflowID = call, actor, workflowID
}

func (f *fakeWorkflows) CreateWorkflow(_ context.Context, actor authoring.Actor, in authoring.CreateWorkflowInput) (*workflow.Workflow, *workflow.Version, error) {
	f.record("CreateWorkflow", actor, "")
	f.createIn = in
	return f.workflow, f.version, f.err
}

func (f *fakeWorkflows) ListWorkflows(_ context.Context, actor authoring.Actor, in authoring.ListWorkflowsInput) (authoring.WorkflowPage, error) {
	f.record("ListWorkflows", actor, "")
	f.listIn = in
	return f.page, f.err
}

func (f *fakeWorkflows) GetWorkflow(_ context.Context, actor authoring.Actor, workflowID string) (authoring.WorkflowDetails, error) {
	f.record("GetWorkflow", actor, workflowID)
	return f.details, f.err
}

func (f *fakeWorkflows) SaveVersion(_ context.Context, actor authoring.Actor, workflowID string, definition []byte) (*workflow.Version, error) {
	f.record("SaveVersion", actor, workflowID)
	f.definition = definition
	return f.version, f.err
}

func (f *fakeWorkflows) Publish(_ context.Context, actor authoring.Actor, workflowID, versionID string) (*workflow.Workflow, error) {
	f.record("Publish", actor, workflowID)
	f.versionID = versionID
	return f.workflow, f.err
}

func (f *fakeWorkflows) Pause(_ context.Context, actor authoring.Actor, workflowID string) (*workflow.Workflow, error) {
	f.record("Pause", actor, workflowID)
	return f.workflow, f.err
}

func (f *fakeWorkflows) Resume(_ context.Context, actor authoring.Actor, workflowID string) (*workflow.Workflow, error) {
	f.record("Resume", actor, workflowID)
	return f.workflow, f.err
}

func (f *fakeWorkflows) Archive(_ context.Context, actor authoring.Actor, workflowID string) (*workflow.Workflow, error) {
	f.record("Archive", actor, workflowID)
	return f.workflow, f.err
}

func newWorkflowRouter(f *fakeWorkflows) http.Handler {
	return NewRouter(discardLogger(), Dependencies{
		DB:        fakePinger{},
		Auth:      &fakeAuth{},
		Tokens:    fakeVerifier{session: testSession},
		Workflows: f,
		Now:       func() time.Time { return testNow },
	})
}

// workflowRequest arma un request autenticado y con workspace.
func workflowRequest(method, path, body string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer good-token")
	req.Header.Set(workspaceHeader, testWorkspaceID)
	return req
}

func sampleWorkflow(status workflow.Status, publishedVersionID string) *workflow.Workflow {
	return workflow.RestoreWorkflow(workflow.WorkflowSnapshot{
		ID: testWorkflowID, WorkspaceID: testWorkspaceID, Name: "Lead routing", Status: status,
		PublishedVersionID: publishedVersionID, CreatedBy: testSession.UserID,
		CreatedAt: testNow, UpdatedAt: testNow.Add(time.Minute),
	})
}

func sampleVersion(published bool) *workflow.Version {
	s := workflow.VersionSnapshot{
		ID: testVersionID, WorkflowID: testWorkflowID, Number: 1, CreatedBy: testSession.UserID, CreatedAt: testNow,
		Definition: workflow.Definition{SchemaVersion: "1.0", Nodes: []workflow.Node{}, Edges: []workflow.Edge{}},
	}
	if published {
		s.PublishedAt = testNow.Add(time.Hour)
	}
	return workflow.RestoreVersion(s)
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder, dst any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
}

func TestWorkflowEndpointsRequireAuthAndWorkspace(t *testing.T) {
	routes := []struct{ method, path string }{
		{http.MethodPost, "/api/v1/workflows"},
		{http.MethodGet, "/api/v1/workflows"},
		{http.MethodGet, "/api/v1/workflows/" + testWorkflowID},
		{http.MethodPost, "/api/v1/workflows/" + testWorkflowID + "/versions"},
		{http.MethodPost, "/api/v1/workflows/" + testWorkflowID + "/publish"},
		{http.MethodPost, "/api/v1/workflows/" + testWorkflowID + "/pause"},
		{http.MethodPost, "/api/v1/workflows/" + testWorkflowID + "/resume"},
		{http.MethodPost, "/api/v1/workflows/" + testWorkflowID + "/archive"},
	}
	for _, rt := range routes {
		t.Run(rt.method+" "+rt.path, func(t *testing.T) {
			f := &fakeWorkflows{}
			router := newWorkflowRouter(f)

			noToken := httptest.NewRequest(rt.method, rt.path, nil)
			noToken.Header.Set(workspaceHeader, testWorkspaceID)
			assertError(t, serve(router, noToken), http.StatusUnauthorized, codeUnauthenticated)

			noWorkspace := workflowRequest(rt.method, rt.path, "{}")
			noWorkspace.Header.Set(workspaceHeader, "   ")
			assertError(t, serve(router, noWorkspace), http.StatusBadRequest, codeMissingWorkspace)

			if f.call != "" {
				t.Errorf("use case %s was called without auth or workspace", f.call)
			}
		})
	}
}

func TestCreateWorkflowEndpoint(t *testing.T) {
	t.Run("creates and returns workflow and version", func(t *testing.T) {
		f := &fakeWorkflows{workflow: sampleWorkflow(workflow.StatusDraft, ""), version: sampleVersion(false)}
		body := `{"name": "Lead routing", "description": "d", "definition": {"schema_version": "1.0"}}`
		rec := serve(newWorkflowRouter(f), workflowRequest(http.MethodPost, "/api/v1/workflows", body))

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Location"); got != "/api/v1/workflows/"+testWorkflowID {
			t.Errorf("Location = %q", got)
		}
		want := authoring.Actor{UserID: testSession.UserID, WorkspaceID: testWorkspaceID}
		if f.actor != want {
			t.Errorf("actor = %+v, want %+v", f.actor, want)
		}
		if f.createIn.Name != "Lead routing" || f.createIn.Description != "d" || string(f.createIn.Definition) != `{"schema_version": "1.0"}` {
			t.Errorf("input = %+v (definition %s)", f.createIn, f.createIn.Definition)
		}
		// Los opcionales sin valor tienen que salir como null, no omitirse.
		var raw map[string]map[string]any
		decodeBody(t, rec, &raw)
		if v, ok := raw["workflow"]["published_version_id"]; !ok || v != nil {
			t.Errorf("workflow.published_version_id = %v (present %v), want null", v, ok)
		}
		if v, ok := raw["version"]["published_at"]; !ok || v != nil {
			t.Errorf("version.published_at = %v (present %v), want null", v, ok)
		}
		if raw["workflow"]["status"] != "DRAFT" || raw["version"]["version_number"] != float64(1) {
			t.Errorf("body = %s", rec.Body.String())
		}
	})

	t.Run("unknown field is rejected before the use case", func(t *testing.T) {
		f := &fakeWorkflows{}
		rec := serve(newWorkflowRouter(f), workflowRequest(http.MethodPost, "/api/v1/workflows", `{"name": "x", "workspace_id": "other"}`))
		assertError(t, rec, http.StatusBadRequest, codeInvalidJSON)
		if f.call != "" {
			t.Error("use case was called")
		}
	})

	t.Run("body over the limit is rejected", func(t *testing.T) {
		f := &fakeWorkflows{}
		body := `{"name": "` + strings.Repeat("a", maxWorkflowBodyBytes) + `"}`
		rec := serve(newWorkflowRouter(f), workflowRequest(http.MethodPost, "/api/v1/workflows", body))
		assertError(t, rec, http.StatusRequestEntityTooLarge, codeBodyTooLarge)
	})
}

func TestWorkflowErrorMapping(t *testing.T) {
	validation := &workflow.ValidationError{Problems: []workflow.Problem{
		{Code: workflow.CodeInvalidID, Path: "/definition/nodes/0/id", Message: "bad id"},
		{Code: workflow.CodeCycle, Message: "cycle"},
	}}
	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"forbidden", authoring.ErrForbidden, http.StatusForbidden, codeForbidden},
		{"validation", fmt.Errorf("add workflow version: %w", validation), http.StatusUnprocessableEntity, codeValidationFailed},
		{"workflow not found", fmt.Errorf("update workflow: %w", workflow.ErrWorkflowNotFound), http.StatusNotFound, codeWorkflowNotFound},
		{"version not found", workflow.ErrVersionNotFound, http.StatusNotFound, codeVersionNotFound},
		{"version of another workflow", workflow.ErrVersionNotInWorkflow, http.StatusNotFound, codeVersionNotFound},
		{"archived", fmt.Errorf("add workflow version: %w", workflow.ErrWorkflowArchived), http.StatusConflict, codeWorkflowArchived},
		{"invalid transition", fmt.Errorf("update workflow: %w: cannot pause a workflow in status DRAFT", workflow.ErrInvalidTransition), http.StatusConflict, codeInvalidTransition},
		{"unexpected", errors.New("pq: connection to 10.0.0.5 refused"), http.StatusInternalServerError, codeInternal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeWorkflows{err: tt.err}
			rec := serve(newWorkflowRouter(f), workflowRequest(http.MethodPost, "/api/v1/workflows/"+testWorkflowID+"/pause", ""))
			assertError(t, rec, tt.status, tt.code)
			// El mensaje es fijo: nunca repite el error interno envuelto.
			if body := rec.Body.String(); strings.Contains(body, "update workflow") || strings.Contains(body, "10.0.0.5") {
				t.Errorf("body leaks internal error: %s", body)
			}
		})
	}

	t.Run("validation problems become details", func(t *testing.T) {
		f := &fakeWorkflows{err: validation}
		rec := serve(newWorkflowRouter(f), workflowRequest(http.MethodPost, "/api/v1/workflows/"+testWorkflowID+"/versions", `{"definition": {}}`))
		details := decodeErrorBody(t, rec).Details
		want := []errorDetail{
			{Code: workflow.CodeInvalidID, Path: "/definition/nodes/0/id", Message: "bad id"},
			{Code: workflow.CodeCycle, Message: "cycle"},
		}
		if fmt.Sprint(details) != fmt.Sprint(want) {
			t.Errorf("details = %+v, want %+v", details, want)
		}
	})
}

func TestListWorkflowsEndpoint(t *testing.T) {
	t.Run("returns items and an opaque cursor that round-trips", func(t *testing.T) {
		next := authoring.WorkflowCursor{UpdatedAt: testNow.Add(123456 * time.Microsecond), ID: testWorkflowID}
		f := &fakeWorkflows{page: authoring.WorkflowPage{
			Workflows: []*workflow.Workflow{sampleWorkflow(workflow.StatusActive, testVersionID)},
			Next:      &next,
		}}
		router := newWorkflowRouter(f)
		rec := serve(router, workflowRequest(http.MethodGet, "/api/v1/workflows?limit=1", ""))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
		}
		var resp workflowListResponse
		decodeBody(t, rec, &resp)
		if len(resp.Items) != 1 || resp.Items[0].PublishedVersionID == nil || resp.NextCursor == nil {
			t.Fatalf("response = %s", rec.Body.String())
		}
		if f.listIn.Limit != 1 || f.listIn.After != nil {
			t.Errorf("first page input = %+v", f.listIn)
		}

		f.page = authoring.WorkflowPage{}
		rec = serve(router, workflowRequest(http.MethodGet, "/api/v1/workflows?cursor="+*resp.NextCursor, ""))
		if f.listIn.After == nil || *f.listIn.After != next {
			t.Errorf("cursor decoded to %+v, want %+v", f.listIn.After, next)
		}
		var last map[string]any
		decodeBody(t, rec, &last)
		if items, ok := last["items"].([]any); !ok || len(items) != 0 || last["next_cursor"] != nil {
			t.Errorf("last page = %s, want empty items array and null next_cursor", rec.Body.String())
		}
	})

	t.Run("without limit the use case applies its default", func(t *testing.T) {
		f := &fakeWorkflows{}
		serve(newWorkflowRouter(f), workflowRequest(http.MethodGet, "/api/v1/workflows", ""))
		if f.listIn.Limit != 0 {
			t.Errorf("limit = %d, want 0 (use case default)", f.listIn.Limit)
		}
	})

	encoded := func(payload string) string { return base64.RawURLEncoding.EncodeToString([]byte(payload)) }
	bad := []struct{ name, query, code string }{
		{"limit zero", "limit=0", codeBadRequest},
		{"limit over max", fmt.Sprintf("limit=%d", authoring.MaxPageSize+1), codeBadRequest},
		{"limit not a number", "limit=ten", codeBadRequest},
		{"cursor not base64", "cursor=%25%25", codeInvalidCursor},
		{"cursor not JSON", "cursor=" + encoded("nope"), codeInvalidCursor},
		{"cursor id not a UUID", "cursor=" + encoded(`{"u":"2026-12-10T12:00:00Z","i":"1 OR 1=1"}`), codeInvalidCursor},
		{"cursor without time", "cursor=" + encoded(`{"i":"`+testWorkflowID+`"}`), codeInvalidCursor},
	}
	for _, tt := range bad {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeWorkflows{}
			rec := serve(newWorkflowRouter(f), workflowRequest(http.MethodGet, "/api/v1/workflows?"+tt.query, ""))
			assertError(t, rec, http.StatusBadRequest, tt.code)
			if f.call != "" {
				t.Error("use case was called with invalid query")
			}
		})
	}
}

func TestGetWorkflowEndpoint(t *testing.T) {
	t.Run("never published", func(t *testing.T) {
		f := &fakeWorkflows{details: authoring.WorkflowDetails{Workflow: sampleWorkflow(workflow.StatusDraft, ""), Latest: sampleVersion(false)}}
		rec := serve(newWorkflowRouter(f), workflowRequest(http.MethodGet, "/api/v1/workflows/"+testWorkflowID, ""))
		var raw map[string]any
		decodeBody(t, rec, &raw)
		if v, ok := raw["published_version"]; !ok || v != nil || raw["latest_version"] == nil {
			t.Errorf("body = %s, want latest_version and null published_version", rec.Body.String())
		}
		if f.workflowID != testWorkflowID {
			t.Errorf("workflow id = %q", f.workflowID)
		}
	})

	t.Run("published", func(t *testing.T) {
		f := &fakeWorkflows{details: authoring.WorkflowDetails{
			Workflow: sampleWorkflow(workflow.StatusActive, testVersionID), Latest: sampleVersion(true), Published: sampleVersion(true),
		}}
		rec := serve(newWorkflowRouter(f), workflowRequest(http.MethodGet, "/api/v1/workflows/"+testWorkflowID, ""))
		var resp workflowDetailsResponse
		decodeBody(t, rec, &resp)
		if resp.PublishedVersion == nil || resp.PublishedVersion.PublishedAt == nil || !resp.PublishedVersion.PublishedAt.Equal(testNow.Add(time.Hour)) {
			t.Errorf("published_version = %+v", resp.PublishedVersion)
		}
	})
}

func TestSaveVersionEndpoint(t *testing.T) {
	f := &fakeWorkflows{version: sampleVersion(false)}
	body := `{"definition": {"schema_version": "1.0", "nodes": []}}`
	rec := serve(newWorkflowRouter(f), workflowRequest(http.MethodPost, "/api/v1/workflows/"+testWorkflowID+"/versions", body))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	if f.workflowID != testWorkflowID || string(f.definition) != `{"schema_version": "1.0", "nodes": []}` {
		t.Errorf("called with %q and %s", f.workflowID, f.definition)
	}
}

func TestPublishEndpoint(t *testing.T) {
	t.Run("publishes the given version", func(t *testing.T) {
		f := &fakeWorkflows{workflow: sampleWorkflow(workflow.StatusActive, testVersionID)}
		rec := serve(newWorkflowRouter(f), workflowRequest(http.MethodPost, "/api/v1/workflows/"+testWorkflowID+"/publish", `{"version_id": "`+testVersionID+`"}`))
		if rec.Code != http.StatusOK || f.workflowID != testWorkflowID || f.versionID != testVersionID {
			t.Fatalf("status %d, workflow %q, version %q; body %s", rec.Code, f.workflowID, f.versionID, rec.Body.String())
		}
	})

	t.Run("version_id is required", func(t *testing.T) {
		f := &fakeWorkflows{}
		rec := serve(newWorkflowRouter(f), workflowRequest(http.MethodPost, "/api/v1/workflows/"+testWorkflowID+"/publish", `{}`))
		assertError(t, rec, http.StatusUnprocessableEntity, codeValidationFailed)
		var env errorEnvelope
		decodeBody(t, rec, &env)
		if d := env.Error.Details; len(d) != 1 || d[0].Path != "/version_id" || d[0].Code != workflow.CodeRequired {
			t.Errorf("details = %+v", d)
		}
		if f.call != "" {
			t.Error("use case was called")
		}
	})
}

func TestTransitionEndpoints(t *testing.T) {
	for _, op := range []string{"pause", "resume", "archive"} {
		t.Run(op, func(t *testing.T) {
			f := &fakeWorkflows{workflow: sampleWorkflow(workflow.StatusPaused, testVersionID)}
			rec := serve(newWorkflowRouter(f), workflowRequest(http.MethodPost, "/api/v1/workflows/"+testWorkflowID+"/"+op, ""))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
			}
			if want := strings.ToUpper(op[:1]) + op[1:]; f.call != want || f.workflowID != testWorkflowID {
				t.Errorf("called %s(%s), want %s(%s)", f.call, f.workflowID, want, testWorkflowID)
			}
		})
	}
}

func TestIsUUID(t *testing.T) {
	tests := map[string]bool{
		testWorkflowID:                          true,
		strings.ToUpper(testWorkflowID):         true,
		"":                                      false,
		"0b8e1f0e2a7c4d5e8f1a3c2b1a0f9e88":      false,
		"0b8e1f0e-2a7c-4d5e-8f1a-3c2b1a0f9e8g":  false,
		"0b8e1f0e-2a7c-4d5e-8f1a-3c2b1a0f9e8":   false,
		"0b8e1f0e-2a7c-4d5e-8f1a_3c2b1a0f9e88":  false,
		"0b8e1f0e-2a7c-4d5e-8f1a-3c2b1a0f9e88 ": false,
	}
	for s, want := range tests {
		if got := isUUID(s); got != want {
			t.Errorf("isUUID(%q) = %v, want %v", s, got, want)
		}
	}
}
