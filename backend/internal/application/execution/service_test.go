package execution

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	domain "github.com/Juampi095/Orkestria/backend/internal/domain/execution"
	"github.com/Juampi095/Orkestria/backend/internal/domain/identity"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

const manualDefinition = `{
  "schema_version": "1.0",
  "nodes": [
    {"id": "start", "type": "trigger.manual"},
    {"id": "shape", "type": "data.transform", "config": {"fields": {"x": {"kind": "literal", "value": 1}}}}
  ],
  "edges": [{"id": "e1", "source_node_id": "start", "source_port": "next", "target_node_id": "shape"}]
}`

const webhookDefinition = `{
  "schema_version": "1.0",
  "nodes": [{"id": "hook", "type": "trigger.webhook"}],
  "edges": []
}`

type serviceFixture struct {
	svc        *Service
	workflows  *fakeWorkflows
	executions *fakeExecutions
	webhooks   *fakeWebhooks
}

// Webhook que ya tiene el workflow del fixture.
const (
	endpointID    = "hook-1"
	publicID      = "public-1"
	webhookSecret = "s3cret"
)

// newServiceFixture arma el servicio con un workflow en el estado dado cuya
// versión publicada tiene la definición dada, y su webhook. Hay un usuario
// por rol. NewToken devuelve "token-<size>".
func newServiceFixture(t *testing.T, status workflow.Status, definition string) serviceFixture {
	t.Helper()
	workflows := &fakeWorkflows{
		workflow: newWorkflow(status),
		versions: map[string]*workflow.Version{versionID: newVersion(t, definition)},
	}
	executions := &fakeExecutions{executions: map[string]domain.Execution{
		"exec-1": {ID: "exec-1", WorkspaceID: workspaceID, Status: domain.StatusRunning},
	}}
	webhooks := &fakeWebhooks{endpoint: &domain.WebhookEndpoint{
		ID: endpointID, WorkspaceID: workspaceID, WorkflowID: workflowID, PublicID: publicID,
		SecretHash: domain.HashWebhookSecret(webhookSecret), Enabled: true, CreatedAt: t0, UpdatedAt: t0,
	}}
	members := fakeMembers{roles: map[string]identity.Role{
		"owner": identity.RoleOwner, "editor": identity.RoleEditor, "viewer": identity.RoleViewer,
	}}
	svc := NewService(Dependencies{
		Executions: executions,
		Webhooks:   webhooks,
		Workflows:  workflows,
		Members:    members,
		NewID:      func() string { return "exec-new" },
		NewToken:   func(size int) string { return fmt.Sprintf("token-%d", size) },
		Now:        func() time.Time { return t0 },
	})
	return serviceFixture{svc: svc, workflows: workflows, executions: executions, webhooks: webhooks}
}

func actorFor(user string) Actor { return Actor{UserID: user, WorkspaceID: workspaceID} }

func TestStartManual(t *testing.T) {
	tests := []struct {
		name        string
		payload     json.RawMessage
		wantPayload string
	}{
		{"with payload", json.RawMessage(`{"email": "ana@example.com"}`), `{"email": "ana@example.com"}`},
		{"without payload", nil, `{}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newServiceFixture(t, workflow.StatusActive, manualDefinition)
			got, err := f.svc.StartManual(context.Background(), actorFor("editor"), workflowID, tt.payload)
			if err != nil {
				t.Fatalf("StartManual: %v", err)
			}
			want := domain.NewExecution{
				ID: "exec-new", WorkspaceID: workspaceID, WorkflowID: workflowID, WorkflowVersionID: versionID,
				TriggerType: domain.TriggerManual, TriggerPayload: json.RawMessage(tt.wantPayload),
				TriggerNodeID: "start", TriggerNodeType: "trigger.manual", Now: t0,
			}
			if len(f.executions.created) != 1 || !reflect.DeepEqual(f.executions.created[0], want) {
				t.Fatalf("created = %+v\nwant %+v", f.executions.created, want)
			}
			if got.ID != "exec-new" || got.Status != domain.StatusQueued || !got.CreatedAt.Equal(t0) ||
				got.WorkflowVersionID != versionID || string(got.TriggerPayload) != tt.wantPayload {
				t.Errorf("returned execution = %+v", got)
			}
		})
	}
}

func TestStartManualRejections(t *testing.T) {
	tests := []struct {
		name       string
		status     workflow.Status
		definition string
		workflowID string
		createErr  error
		want       error
	}{
		{"draft", workflow.StatusDraft, manualDefinition, workflowID, nil, domain.ErrWorkflowNotActive},
		{"paused", workflow.StatusPaused, manualDefinition, workflowID, nil, domain.ErrWorkflowNotActive},
		{"archived", workflow.StatusArchived, manualDefinition, workflowID, nil, domain.ErrWorkflowNotActive},
		{"webhook trigger", workflow.StatusActive, webhookDefinition, workflowID, nil, ErrTriggerNotManual},
		{"unknown workflow", workflow.StatusActive, manualDefinition, "wf-other", nil, workflow.ErrWorkflowNotFound},
		{"store fails", workflow.StatusActive, manualDefinition, workflowID, errBoom, errBoom},
		// Pausado entre el chequeo del caso de uso y la transacción de Create.
		{"paused before the insert", workflow.StatusActive, manualDefinition, workflowID, domain.ErrWorkflowNotActive, domain.ErrWorkflowNotActive},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newServiceFixture(t, tt.status, tt.definition)
			f.executions.createErr = tt.createErr
			_, err := f.svc.StartManual(context.Background(), actorFor("owner"), tt.workflowID, nil)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if len(f.executions.created) != 0 {
				t.Errorf("an execution was created: %+v", f.executions.created)
			}
		})
	}
}

func TestStartManualPublishedVersionUnreadable(t *testing.T) {
	f := newServiceFixture(t, workflow.StatusActive, manualDefinition)
	f.workflows.versionErr = errBoom
	_, err := f.svc.StartManual(context.Background(), actorFor("owner"), workflowID, nil)
	if !errors.Is(err, errBoom) {
		t.Fatalf("err = %v, want wrapped %v", err, errBoom)
	}
}

// TestServiceAuthorization recorre cada operación con cada rol. Un actor sin
// permiso recibe ErrForbidden sin que el servicio toque ningún dato.
func TestServiceAuthorization(t *testing.T) {
	operations := []struct {
		name      string
		viewerCan bool
		call      func(*Service, Actor) error
	}{
		{"StartManual", false, func(s *Service, a Actor) error {
			_, err := s.StartManual(context.Background(), a, workflowID, nil)
			return err
		}},
		{"RequestCancel", false, func(s *Service, a Actor) error {
			_, err := s.RequestCancel(context.Background(), a, "exec-1")
			return err
		}},
		{"GetExecution", true, func(s *Service, a Actor) error {
			_, err := s.GetExecution(context.Background(), a, "exec-1")
			return err
		}},
		{"ListExecutions", true, func(s *Service, a Actor) error {
			_, err := s.ListExecutions(context.Background(), a, ListExecutionsInput{})
			return err
		}},
		{"ListNodes", true, func(s *Service, a Actor) error {
			_, err := s.ListNodes(context.Background(), a, "exec-1")
			return err
		}},
		{"ListEvents", true, func(s *Service, a Actor) error {
			_, err := s.ListEvents(context.Background(), a, "exec-1")
			return err
		}},
		{"RotateWebhook", false, func(s *Service, a Actor) error {
			_, err := s.RotateWebhook(context.Background(), a, workflowID)
			return err
		}},
		{"GetWebhook", false, func(s *Service, a Actor) error {
			_, err := s.GetWebhook(context.Background(), a, workflowID)
			return err
		}},
	}
	for _, op := range operations {
		for _, user := range []string{"owner", "editor", "viewer", "stranger"} {
			t.Run(op.name+"/"+user, func(t *testing.T) {
				f := newServiceFixture(t, workflow.StatusActive, manualDefinition)
				err := op.call(f.svc, actorFor(user))
				allowed := user == "owner" || user == "editor" || (user == "viewer" && op.viewerCan)
				if allowed {
					if err != nil {
						t.Fatalf("err = %v, want nil", err)
					}
					return
				}
				if !errors.Is(err, ErrForbidden) {
					t.Fatalf("err = %v, want ErrForbidden", err)
				}
				if f.executions.calls+f.workflows.calls+f.webhooks.calls != 0 {
					t.Errorf("forbidden call touched the stores (%d executions, %d workflows, %d webhooks)",
						f.executions.calls, f.workflows.calls, f.webhooks.calls)
				}
			})
		}
	}
}

func TestMembershipLookupFailure(t *testing.T) {
	svc := NewService(Dependencies{Members: fakeMembers{err: errBoom}})
	_, err := svc.GetExecution(context.Background(), actorFor("owner"), "exec-1")
	if !errors.Is(err, errBoom) || errors.Is(err, ErrForbidden) {
		t.Fatalf("err = %v, want wrapped %v (not forbidden)", err, errBoom)
	}
}

func TestRequestCancel(t *testing.T) {
	f := newServiceFixture(t, workflow.StatusActive, manualDefinition)
	got, err := f.svc.RequestCancel(context.Background(), actorFor("editor"), "exec-1")
	if err != nil {
		t.Fatalf("RequestCancel: %v", err)
	}
	if got.Status != domain.StatusCancelled || !f.executions.cancelAt.Equal(t0) {
		t.Errorf("got %s at %v, want CANCELLED at %v", got.Status, f.executions.cancelAt, t0)
	}

	f.executions.cancelErr = domain.ErrExecutionFinished
	if _, err := f.svc.RequestCancel(context.Background(), actorFor("editor"), "exec-1"); !errors.Is(err, domain.ErrExecutionFinished) {
		t.Errorf("err = %v, want ErrExecutionFinished", err)
	}
}

func TestReadsOfMissingExecution(t *testing.T) {
	reads := map[string]func(*Service) error{
		"GetExecution": func(s *Service) error {
			_, err := s.GetExecution(context.Background(), actorFor("viewer"), "exec-missing")
			return err
		},
		"ListNodes": func(s *Service) error {
			_, err := s.ListNodes(context.Background(), actorFor("viewer"), "exec-missing")
			return err
		},
		"ListEvents": func(s *Service) error {
			_, err := s.ListEvents(context.Background(), actorFor("viewer"), "exec-missing")
			return err
		},
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			f := newServiceFixture(t, workflow.StatusActive, manualDefinition)
			f.executions.nodes = []domain.NodeExecution{{ID: "n"}}
			f.executions.events = []domain.Event{{ID: "e"}}
			if err := read(f.svc); !errors.Is(err, domain.ErrExecutionNotFound) {
				t.Fatalf("err = %v, want ErrExecutionNotFound", err)
			}
		})
	}
}

func TestListNodesAndEvents(t *testing.T) {
	f := newServiceFixture(t, workflow.StatusActive, manualDefinition)
	f.executions.nodes = []domain.NodeExecution{{ID: "n1"}, {ID: "n2"}}
	f.executions.events = []domain.Event{{ID: "e1"}}

	nodes, err := f.svc.ListNodes(context.Background(), actorFor("viewer"), "exec-1")
	if err != nil || len(nodes) != 2 {
		t.Errorf("ListNodes = %v, %v; want 2 nodes", nodes, err)
	}
	events, err := f.svc.ListEvents(context.Background(), actorFor("viewer"), "exec-1")
	if err != nil || len(events) != 1 {
		t.Errorf("ListEvents = %v, %v; want 1 event", events, err)
	}
}

func TestListExecutions(t *testing.T) {
	executions := make([]domain.Execution, 120)
	for i := range executions {
		executions[i] = domain.Execution{ID: fmt.Sprintf("exec-%03d", i), CreatedAt: t0.Add(-time.Duration(i) * time.Second)}
	}
	after := &domain.ExecutionCursor{CreatedAt: t0, ID: "exec-x"}
	filter := domain.ExecutionFilter{WorkflowID: workflowID, Status: domain.StatusFailed}

	tests := []struct {
		name      string
		in        ListExecutionsInput
		available int
		wantAsked int
		wantLen   int
		wantNext  string // id del cursor; vacío = última página
	}{
		{"default page size", ListExecutionsInput{}, 120, DefaultPageSize + 1, DefaultPageSize, "exec-049"},
		{"capped page size", ListExecutionsInput{Limit: 500}, 120, MaxPageSize + 1, MaxPageSize, "exec-099"},
		{"last page", ListExecutionsInput{Limit: 10, After: after, Filter: filter}, 7, 11, 7, ""},
		{"exact fit is the last page", ListExecutionsInput{Limit: 7}, 7, 8, 7, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newServiceFixture(t, workflow.StatusActive, manualDefinition)
			f.executions.list = executions[:tt.available]
			page, err := f.svc.ListExecutions(context.Background(), actorFor("viewer"), tt.in)
			if err != nil {
				t.Fatalf("ListExecutions: %v", err)
			}
			call := f.executions.listCall
			if call.limit != tt.wantAsked || call.after != tt.in.After || call.filter != tt.in.Filter {
				t.Errorf("store called with %+v, want limit %d, after %v, filter %+v", call, tt.wantAsked, tt.in.After, tt.in.Filter)
			}
			if len(page.Executions) != tt.wantLen {
				t.Errorf("got %d executions, want %d", len(page.Executions), tt.wantLen)
			}
			switch {
			case tt.wantNext == "" && page.Next != nil:
				t.Errorf("next = %+v, want nil", page.Next)
			case tt.wantNext != "" && (page.Next == nil || page.Next.ID != tt.wantNext):
				t.Errorf("next = %+v, want %s", page.Next, tt.wantNext)
			case page.Next != nil && !page.Next.CreatedAt.Equal(page.Executions[len(page.Executions)-1].CreatedAt):
				t.Errorf("next cursor time does not match the last execution")
			}
		})
	}
}

func TestListExecutionsRejectsUnknownStatus(t *testing.T) {
	f := newServiceFixture(t, workflow.StatusActive, manualDefinition)
	_, err := f.svc.ListExecutions(context.Background(), actorFor("viewer"),
		ListExecutionsInput{Filter: domain.ExecutionFilter{Status: "DONE"}})
	if !errors.Is(err, ErrInvalidStatusFilter) {
		t.Fatalf("err = %v, want ErrInvalidStatusFilter", err)
	}
	if f.executions.calls != 0 {
		t.Error("the store was queried with an invalid filter")
	}
}
