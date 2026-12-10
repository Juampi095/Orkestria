package authoring

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Juampi095/Orkestria/backend/internal/domain/identity"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

const (
	workspaceA = "ws-a"
	workspaceB = "ws-b"
)

var (
	owner    = Actor{UserID: "owner", WorkspaceID: workspaceA}
	editor   = Actor{UserID: "editor", WorkspaceID: workspaceA}
	viewer   = Actor{UserID: "viewer", WorkspaceID: workspaceA}
	outsider = Actor{UserID: "outsider", WorkspaceID: workspaceA}
	// ownerOfB es owner de otro workspace: no debe ver nada de A.
	ownerOfB = Actor{UserID: "owner-b", WorkspaceID: workspaceB}

	clockStart = time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
)

const publishableDefinition = `{"schema_version": "1.0",
  "nodes": [
    {"id": "trigger_01", "type": "trigger.manual"},
    {"id": "transform_01", "type": "data.transform", "config": {"fields": {"email":
      {"kind": "reference", "node_id": "trigger_01", "path": "/payload/email"}}}}
  ],
  "edges": [{"id": "e1", "source_node_id": "trigger_01", "source_port": "next", "target_node_id": "transform_01"}]}`

// draftDefinition se puede guardar pero no publicar: no tiene trigger.
const draftDefinition = `{"schema_version": "1.0", "nodes": [{"id": "a", "type": "data.transform"}], "edges": []}`

type fixture struct {
	svc   *Service
	store *fakeStore
	now   time.Time
}

// newFixture arma el servicio con IDs secuenciales y un reloj que avanza un
// minuto por llamada, para poder afirmar valores exactos.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{store: newFakeStore(), now: clockStart}
	nextID := 0
	f.svc = NewService(Dependencies{
		Store: f.store,
		Members: fakeMembers{
			{workspaceA, "owner"}:   identity.RoleOwner,
			{workspaceA, "editor"}:  identity.RoleEditor,
			{workspaceA, "viewer"}:  identity.RoleViewer,
			{workspaceB, "owner-b"}: identity.RoleOwner,
		},
		Limits: workflow.DefaultLimits(),
		NewID: func() string {
			nextID++
			return fmt.Sprintf("id-%d", nextID)
		},
		Now: func() time.Time {
			f.now = f.now.Add(time.Minute)
			return f.now
		},
	})
	return f
}

func (f *fixture) create(t *testing.T, definition string) (*workflow.Workflow, *workflow.Version) {
	t.Helper()
	w, v, err := f.svc.CreateWorkflow(context.Background(), editor, CreateWorkflowInput{
		Name: "Lead routing", Definition: []byte(definition),
	})
	if err != nil {
		t.Fatalf("create workflow: %v", err)
	}
	return w, v
}

func assertValidation(t *testing.T, err error, wantCode string) {
	t.Helper()
	var verr *workflow.ValidationError
	if !errors.As(err, &verr) {
		t.Fatalf("err = %v, want ValidationError", err)
	}
	for _, p := range verr.Problems {
		if p.Code == wantCode {
			return
		}
	}
	t.Errorf("problems %+v do not include %s", verr.Problems, wantCode)
}

func TestCreateWorkflow(t *testing.T) {
	t.Run("editor creates a draft with version 1", func(t *testing.T) {
		f := newFixture(t)
		w, v := f.create(t, publishableDefinition)

		if w.ID() != "id-1" || w.WorkspaceID() != workspaceA || w.CreatedBy() != "editor" || w.Status() != workflow.StatusDraft {
			t.Errorf("workflow = %s in %s by %s, %s", w.ID(), w.WorkspaceID(), w.CreatedBy(), w.Status())
		}
		if v.ID() != "id-2" || v.WorkflowID() != w.ID() || v.Number() != 1 || !v.CreatedAt().Equal(w.CreatedAt()) {
			t.Errorf("version = %s of %s #%d at %v", v.ID(), v.WorkflowID(), v.Number(), v.CreatedAt())
		}
		if _, err := f.store.Get(context.Background(), workspaceA, w.ID()); err != nil {
			t.Errorf("workflow was not stored: %v", err)
		}
	})

	t.Run("an unpublishable draft can still be created", func(t *testing.T) {
		f := newFixture(t)
		f.create(t, draftDefinition)
	})

	failures := []struct {
		name     string
		actor    Actor
		input    CreateWorkflowInput
		wantErr  error
		wantCode string
	}{
		{name: "viewer", actor: viewer, input: CreateWorkflowInput{Name: "x", Definition: []byte(publishableDefinition)}, wantErr: ErrForbidden},
		{name: "non-member", actor: outsider, input: CreateWorkflowInput{Name: "x", Definition: []byte(publishableDefinition)}, wantErr: ErrForbidden},
		{name: "invalid JSON", actor: editor, input: CreateWorkflowInput{Name: "x", Definition: []byte(`{"nodes": `)}, wantCode: workflow.CodeInvalidJSON},
		{name: "blank name", actor: editor, input: CreateWorkflowInput{Name: " ", Definition: []byte(publishableDefinition)}, wantCode: workflow.CodeRequired},
		{
			name: "structurally invalid definition", actor: editor,
			input:    CreateWorkflowInput{Name: "x", Definition: []byte(`{"schema_version": "9.9", "nodes": [], "edges": []}`)},
			wantCode: workflow.CodeUnsupportedSchemaVersion,
		},
	}
	for _, tt := range failures {
		t.Run("rejects "+tt.name, func(t *testing.T) {
			f := newFixture(t)
			_, _, err := f.svc.CreateWorkflow(context.Background(), tt.actor, tt.input)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
			} else {
				assertValidation(t, err, tt.wantCode)
			}
			if list, _ := f.store.List(context.Background(), workspaceA, nil, MaxPageSize); len(list) != 0 {
				t.Error("a rejected create stored a workflow")
			}
		})
	}
}

func TestSaveVersion(t *testing.T) {
	ctx := context.Background()

	t.Run("adds the next version", func(t *testing.T) {
		f := newFixture(t)
		w, _ := f.create(t, publishableDefinition)
		v, err := f.svc.SaveVersion(ctx, owner, w.ID(), []byte(draftDefinition))
		if err != nil {
			t.Fatalf("save version: %v", err)
		}
		if v.Number() != 2 || v.CreatedBy() != "owner" {
			t.Errorf("version #%d by %s, want #2 by owner", v.Number(), v.CreatedBy())
		}
	})

	t.Run("viewer is forbidden", func(t *testing.T) {
		f := newFixture(t)
		w, _ := f.create(t, publishableDefinition)
		if _, err := f.svc.SaveVersion(ctx, viewer, w.ID(), []byte(publishableDefinition)); !errors.Is(err, ErrForbidden) {
			t.Fatalf("err = %v, want ErrForbidden", err)
		}
	})

	t.Run("workflow of another workspace is not found", func(t *testing.T) {
		f := newFixture(t)
		w, _ := f.create(t, publishableDefinition)
		if _, err := f.svc.SaveVersion(ctx, ownerOfB, w.ID(), []byte(publishableDefinition)); !errors.Is(err, workflow.ErrWorkflowNotFound) {
			t.Fatalf("err = %v, want ErrWorkflowNotFound", err)
		}
	})

	t.Run("invalid JSON is rejected", func(t *testing.T) {
		f := newFixture(t)
		w, _ := f.create(t, publishableDefinition)
		_, err := f.svc.SaveVersion(ctx, editor, w.ID(), []byte(`[]`))
		assertValidation(t, err, workflow.CodeInvalidJSON)
	})
}

func TestPublishAndLifecycle(t *testing.T) {
	ctx := context.Background()

	t.Run("publish, pause, publish a fix while paused, resume, archive", func(t *testing.T) {
		f := newFixture(t)
		w, v1 := f.create(t, publishableDefinition)

		steps := []struct {
			name string
			run  func() (*workflow.Workflow, error)
			want workflow.Status
		}{
			{"publish v1", func() (*workflow.Workflow, error) { return f.svc.Publish(ctx, editor, w.ID(), v1.ID()) }, workflow.StatusActive},
			{"pause", func() (*workflow.Workflow, error) { return f.svc.Pause(ctx, editor, w.ID()) }, workflow.StatusPaused},
			{"publish v2 while paused", func() (*workflow.Workflow, error) {
				v2, err := f.svc.SaveVersion(ctx, editor, w.ID(), []byte(publishableDefinition))
				if err != nil {
					return nil, err
				}
				return f.svc.Publish(ctx, editor, w.ID(), v2.ID())
			}, workflow.StatusPaused},
			{"resume", func() (*workflow.Workflow, error) { return f.svc.Resume(ctx, editor, w.ID()) }, workflow.StatusActive},
			{"archive", func() (*workflow.Workflow, error) { return f.svc.Archive(ctx, owner, w.ID()) }, workflow.StatusArchived},
		}
		for _, step := range steps {
			got, err := step.run()
			if err != nil {
				t.Fatalf("%s: %v", step.name, err)
			}
			if got.Status() != step.want {
				t.Fatalf("%s: status = %s, want %s", step.name, got.Status(), step.want)
			}
		}
	})

	t.Run("invalid transition is reported and not stored", func(t *testing.T) {
		f := newFixture(t)
		w, _ := f.create(t, publishableDefinition)
		if _, err := f.svc.Pause(ctx, owner, w.ID()); !errors.Is(err, workflow.ErrInvalidTransition) {
			t.Fatalf("err = %v, want ErrInvalidTransition", err)
		}
		stored, _ := f.store.Get(ctx, workspaceA, w.ID())
		if stored.Status() != workflow.StatusDraft {
			t.Errorf("stored status = %s, want DRAFT", stored.Status())
		}
	})

	t.Run("unpublishable version is rejected", func(t *testing.T) {
		f := newFixture(t)
		w, v := f.create(t, draftDefinition)
		_, err := f.svc.Publish(ctx, editor, w.ID(), v.ID())
		assertValidation(t, err, workflow.CodeMissingTrigger)
	})

	// ErrForbidden llega aun para un workflow inexistente: la autorización
	// corre antes de buscar, así el actor no aprende qué IDs existen.
	// El editor publica, pausa y reanuda; archivar (irreversible) es solo del owner.
	forbidden := []struct {
		name  string
		actor Actor
		op    func(*fixture, Actor, string) error
	}{
		{"viewer cannot publish", viewer, func(f *fixture, a Actor, id string) error { _, err := f.svc.Publish(ctx, a, id, "any"); return err }},
		{"viewer cannot pause", viewer, func(f *fixture, a Actor, id string) error { _, err := f.svc.Pause(ctx, a, id); return err }},
		{"viewer cannot resume", viewer, func(f *fixture, a Actor, id string) error { _, err := f.svc.Resume(ctx, a, id); return err }},
		{"viewer cannot archive", viewer, func(f *fixture, a Actor, id string) error { _, err := f.svc.Archive(ctx, a, id); return err }},
		{"editor cannot archive", editor, func(f *fixture, a Actor, id string) error { _, err := f.svc.Archive(ctx, a, id); return err }},
	}
	for _, tt := range forbidden {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			w, v := f.create(t, publishableDefinition)
			if _, err := f.svc.Publish(ctx, owner, w.ID(), v.ID()); err != nil {
				t.Fatalf("publish: %v", err)
			}
			for _, id := range []string{w.ID(), "does-not-exist"} {
				if err := tt.op(f, tt.actor, id); !errors.Is(err, ErrForbidden) {
					t.Errorf("%s(%s) err = %v, want ErrForbidden", tt.name, id, err)
				}
			}
			stored, _ := f.store.Get(ctx, workspaceA, w.ID())
			if stored.Status() != workflow.StatusActive {
				t.Errorf("stored status = %s, want ACTIVE", stored.Status())
			}
		})
	}
}

func TestReadWorkflows(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	w, v1 := f.create(t, publishableDefinition)
	if _, err := f.svc.Publish(ctx, editor, w.ID(), v1.ID()); err != nil {
		t.Fatal(err)
	}
	v2, err := f.svc.SaveVersion(ctx, editor, w.ID(), []byte(draftDefinition))
	if err != nil {
		t.Fatal(err)
	}
	draftOnly, _ := f.create(t, draftDefinition)

	t.Run("viewer gets latest and published versions", func(t *testing.T) {
		details, err := f.svc.GetWorkflow(ctx, viewer, w.ID())
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if details.Latest.ID() != v2.ID() || details.Published == nil || details.Published.ID() != v1.ID() {
			t.Errorf("latest %s, published %v; want %s and %s", details.Latest.ID(), details.Published, v2.ID(), v1.ID())
		}
	})

	t.Run("never published workflow has no published version", func(t *testing.T) {
		details, err := f.svc.GetWorkflow(ctx, viewer, draftOnly.ID())
		if err != nil || details.Published != nil {
			t.Fatalf("published = %v, err %v; want nil", details.Published, err)
		}
	})

	t.Run("list for viewer", func(t *testing.T) {
		page, err := f.svc.ListWorkflows(ctx, viewer, ListWorkflowsInput{})
		if err != nil || len(page.Workflows) != 2 || page.Next != nil {
			t.Fatalf("list = %d items, next %v, err %v; want 2 and no next page", len(page.Workflows), page.Next, err)
		}
	})

	t.Run("other workspace sees nothing", func(t *testing.T) {
		if _, err := f.svc.GetWorkflow(ctx, ownerOfB, w.ID()); !errors.Is(err, workflow.ErrWorkflowNotFound) {
			t.Errorf("get err = %v, want ErrWorkflowNotFound", err)
		}
		if page, err := f.svc.ListWorkflows(ctx, ownerOfB, ListWorkflowsInput{}); err != nil || len(page.Workflows) != 0 {
			t.Errorf("list = %d items, err %v; want empty", len(page.Workflows), err)
		}
	})

	t.Run("non-member is forbidden", func(t *testing.T) {
		if _, err := f.svc.GetWorkflow(ctx, outsider, w.ID()); !errors.Is(err, ErrForbidden) {
			t.Errorf("get err = %v, want ErrForbidden", err)
		}
		if _, err := f.svc.ListWorkflows(ctx, outsider, ListWorkflowsInput{}); !errors.Is(err, ErrForbidden) {
			t.Errorf("list err = %v, want ErrForbidden", err)
		}
	})
}

// TestProblemPathsPointIntoTheInput: los problemas de la definición quedan
// bajo /definition y los de los metadatos en la raíz, como en el body del API.
func TestProblemPathsPointIntoTheInput(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	w, _ := f.create(t, draftDefinition)
	badIDs := `{"schema_version": "1.0", "nodes": [{"id": "bad id", "type": "data.transform"}], "edges": []}`

	_, saveErr := f.svc.SaveVersion(ctx, editor, w.ID(), []byte(badIDs))
	_, _, createErr := f.svc.CreateWorkflow(ctx, editor, CreateWorkflowInput{Name: "x", Definition: []byte(badIDs)})
	_, _, parseErr := f.svc.CreateWorkflow(ctx, editor, CreateWorkflowInput{Name: "x", Definition: []byte(`[]`)})
	_, _, nameErr := f.svc.CreateWorkflow(ctx, editor, CreateWorkflowInput{Name: " ", Definition: []byte(draftDefinition)})
	tests := []struct {
		name     string
		err      error
		wantPath string
	}{
		{"save version", saveErr, "/definition/nodes/0/id"},
		{"create", createErr, "/definition/nodes/0/id"},
		{"unparseable definition", parseErr, "/definition"},
		{"workflow metadata", nameErr, "/name"},
	}
	for _, tt := range tests {
		var verr *workflow.ValidationError
		if !errors.As(tt.err, &verr) || len(verr.Problems) != 1 || verr.Problems[0].Path != tt.wantPath {
			t.Errorf("%s: err = %v, want one problem at %s", tt.name, tt.err, tt.wantPath)
		}
	}
}

func TestListWorkflowsPagination(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	// Cada create avanza el reloj: el último creado es el más reciente.
	var want []string
	for range 5 {
		w, _ := f.create(t, draftDefinition)
		want = append([]string{w.ID()}, want...)
	}

	var got []string
	var after *WorkflowCursor
	pages := 0
	for {
		page, err := f.svc.ListWorkflows(ctx, viewer, ListWorkflowsInput{Limit: 2, After: after})
		if err != nil {
			t.Fatalf("page %d: %v", pages, err)
		}
		pages++
		for _, w := range page.Workflows {
			got = append(got, w.ID())
		}
		if page.Next == nil {
			break
		}
		last := page.Workflows[len(page.Workflows)-1]
		if page.Next.ID != last.ID() || !page.Next.UpdatedAt.Equal(last.UpdatedAt()) {
			t.Errorf("next cursor %+v does not point at the last item %s", page.Next, last.ID())
		}
		after = page.Next
	}
	if pages != 3 || !slices.Equal(got, want) {
		t.Errorf("walked %d pages: %v; want 3 pages: %v", pages, got, want)
	}

	t.Run("exact multiple of the page size has no empty trailing page", func(t *testing.T) {
		page, err := f.svc.ListWorkflows(ctx, viewer, ListWorkflowsInput{Limit: 5})
		if err != nil || len(page.Workflows) != 5 || page.Next != nil {
			t.Errorf("got %d items, next %v, err %v; want 5 and no next page", len(page.Workflows), page.Next, err)
		}
	})
}

// limitSpy registra el límite que el servicio le pide al store.
type limitSpy struct {
	*fakeStore
	limit int
}

func (s *limitSpy) List(ctx context.Context, workspaceID string, after *WorkflowCursor, limit int) ([]*workflow.Workflow, error) {
	s.limit = limit
	return s.fakeStore.List(ctx, workspaceID, after, limit)
}

func TestListWorkflowsNormalizesLimit(t *testing.T) {
	tests := []struct {
		limit, wantStoreLimit int
	}{
		{0, DefaultPageSize + 1},
		{-3, DefaultPageSize + 1},
		{1, 2},
		{MaxPageSize, MaxPageSize + 1},
		{MaxPageSize + 1, MaxPageSize + 1},
	}
	for _, tt := range tests {
		f := newFixture(t)
		spy := &limitSpy{fakeStore: f.store}
		f.svc.deps.Store = spy
		if _, err := f.svc.ListWorkflows(context.Background(), viewer, ListWorkflowsInput{Limit: tt.limit}); err != nil {
			t.Fatal(err)
		}
		// El store recibe uno de más para detectar si hay página siguiente.
		if spy.limit != tt.wantStoreLimit {
			t.Errorf("limit %d: store asked for %d, want %d", tt.limit, spy.limit, tt.wantStoreLimit)
		}
	}
}

func TestMembershipLookupFailureIsNotForbidden(t *testing.T) {
	f := newFixture(t)
	boom := errors.New("database down")
	f.svc.deps.Members = failingMembers{err: boom}
	_, err := f.svc.ListWorkflows(context.Background(), owner, ListWorkflowsInput{})
	if !errors.Is(err, boom) || errors.Is(err, ErrForbidden) {
		t.Fatalf("err = %v, want wrapped infrastructure error", err)
	}
}

type failingMembers struct{ err error }

func (m failingMembers) Role(context.Context, string, string) (identity.Role, error) {
	return "", m.err
}

func TestSystemNowIsUTCMicroseconds(t *testing.T) {
	now := SystemNow()
	if now.Location() != time.UTC || now.Nanosecond()%1000 != 0 {
		t.Errorf("SystemNow() = %v, want UTC truncated to microseconds", now)
	}
}
