package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Juampi095/Orkestria/backend/internal/application/authoring"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
	"github.com/Juampi095/Orkestria/backend/internal/platform/ids"
)

const otherWorkspaceID = "00000000-0000-0000-0000-0000000000b2"

// Instante fijo en UTC y sin fracción por debajo del microsegundo, que es la
// precisión de timestamptz: así los valores sobreviven intactos al ida y vuelta.
var repoNow = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

// publishableDefinition: trigger manual -> transform que lee del trigger.
const publishableDefinition = `{
  "schema_version": "1.0",
  "nodes": [
    {"id": "trigger_01", "type": "trigger.manual", "config": {}, "position": {"x": 10, "y": 20}},
    {"id": "transform_01", "type": "data.transform", "config": {
      "fields": {"email": {"kind": "operation", "name": "lowercase", "args": [
        {"kind": "reference", "node_id": "trigger_01", "path": "/payload/email"}]}}
    }}
  ],
  "edges": [{"id": "e1", "source_node_id": "trigger_01", "source_port": "next", "target_node_id": "transform_01"}]
}`

// draftDefinition se puede guardar pero no publicar: no tiene trigger.
const draftDefinition = `{"schema_version": "1.0", "nodes": [{"id": "a", "type": "data.transform"}], "edges": []}`

// newRepo devuelve un repositorio sobre una base migrada con un usuario y dos workspaces.
func newRepo(t *testing.T) (*WorkflowRepository, *pgxpool.Pool) {
	t.Helper()
	pool := migratedTestDatabase(t)
	for _, stmt := range []string{
		`INSERT INTO users (id, email, password_hash) VALUES ('` + userID + `', 'ana@example.com', 'x')`,
		`INSERT INTO workspaces (id, name) VALUES ('` + workspaceID + `', 'Acme'), ('` + otherWorkspaceID + `', 'Globex')`,
	} {
		if _, err := pool.Exec(context.Background(), stmt); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	return NewWorkflowRepository(pool), pool
}

func mustDefinition(t *testing.T, raw string) workflow.Definition {
	t.Helper()
	d, err := workflow.ParseDefinition([]byte(raw))
	if err != nil {
		t.Fatalf("parse definition: %v", err)
	}
	return d
}

// createWorkflow guarda un workflow nuevo en DRAFT con su versión 1.
func createWorkflow(t *testing.T, repo *WorkflowRepository, name, definition string) (*workflow.Workflow, *workflow.Version) {
	t.Helper()
	w, err := workflow.NewWorkflow(workflow.NewWorkflowParams{
		ID: ids.NewUUID(), WorkspaceID: workspaceID, Name: name, Description: "test", CreatedBy: userID, Now: repoNow,
	})
	if err != nil {
		t.Fatalf("new workflow: %v", err)
	}
	v, err := w.NewVersion(workflow.NewVersionParams{
		ID: ids.NewUUID(), Number: 1, Definition: mustDefinition(t, definition), CreatedBy: userID, Now: repoNow,
	}, workflow.DefaultLimits())
	if err != nil {
		t.Fatalf("new version: %v", err)
	}
	if err := repo.Create(context.Background(), w, v); err != nil {
		t.Fatalf("create: %v", err)
	}
	return w, v
}

// addVersion guarda una nueva versión con la definición dada.
func addVersion(ctx context.Context, repo *WorkflowRepository, workflowID, definition string, now time.Time) (*workflow.Version, error) {
	def, err := workflow.ParseDefinition([]byte(definition))
	if err != nil {
		return nil, err
	}
	return repo.AddVersion(ctx, workspaceID, workflowID, func(w *workflow.Workflow, number int) (*workflow.Version, error) {
		return w.NewVersion(workflow.NewVersionParams{
			ID: ids.NewUUID(), Number: number, Definition: def, CreatedBy: userID, Now: now,
		}, workflow.DefaultLimits())
	})
}

func publish(ctx context.Context, repo *WorkflowRepository, workspace, workflowID, versionID string) (*workflow.Workflow, error) {
	return repo.UpdateWithVersion(ctx, workspace, workflowID, versionID, func(w *workflow.Workflow, v *workflow.Version) error {
		return w.Publish(v, workflow.DefaultLimits(), repoNow.Add(time.Hour))
	})
}

// assertSameWorkflow compara todo el estado observable de dos workflows.
func assertSameWorkflow(t *testing.T, got, want *workflow.Workflow) {
	t.Helper()
	g := []any{got.ID(), got.WorkspaceID(), got.Name(), got.Description(), got.Status(), got.PublishedVersionID(), got.CreatedBy(), got.CreatedAt(), got.UpdatedAt()}
	w := []any{want.ID(), want.WorkspaceID(), want.Name(), want.Description(), want.Status(), want.PublishedVersionID(), want.CreatedBy(), want.CreatedAt(), want.UpdatedAt()}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("workflow mismatch\n got: %v\nwant: %v", g, w)
	}
}

// assertSameDefinition compara por significado JSON: jsonb reordena claves y
// quita espacios, así que los bytes de config no tienen por qué coincidir.
func assertSameDefinition(t *testing.T, got, want workflow.Definition) {
	t.Helper()
	normalize := func(d workflow.Definition) any {
		raw, err := json.Marshal(d)
		if err != nil {
			t.Fatalf("marshal definition: %v", err)
		}
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatalf("unmarshal definition: %v", err)
		}
		return v
	}
	if !reflect.DeepEqual(normalize(got), normalize(want)) {
		t.Errorf("definition mismatch\n got: %+v\nwant: %+v", got, want)
	}
}

func TestWorkflowRepositoryCreateAndRead(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	w, v := createWorkflow(t, repo, "Lead routing", publishableDefinition)

	got, err := repo.Get(ctx, workspaceID, w.ID())
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	assertSameWorkflow(t, got, w)

	latest, err := repo.LatestVersion(ctx, workspaceID, w.ID())
	if err != nil {
		t.Fatalf("latest version: %v", err)
	}
	if latest.ID() != v.ID() || latest.Number() != 1 || latest.WorkflowID() != w.ID() ||
		latest.CreatedBy() != userID || !latest.CreatedAt().Equal(repoNow) {
		t.Errorf("latest version = %s #%d of %s by %s at %v", latest.ID(), latest.Number(), latest.WorkflowID(), latest.CreatedBy(), latest.CreatedAt())
	}
	if _, published := latest.PublishedAt(); published {
		t.Error("new version should not be published")
	}
	assertSameDefinition(t, latest.Definition(), v.Definition())

	byID, err := repo.GetVersion(ctx, workspaceID, w.ID(), v.ID())
	if err != nil || byID.ID() != v.ID() {
		t.Fatalf("get version = %v, %v", byID, err)
	}
}

func TestWorkflowRepositoryList(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	older, _ := createWorkflow(t, repo, "Older", publishableDefinition)
	newer, _ := createWorkflow(t, repo, "Newer", publishableDefinition)
	// Guardar una versión actualiza updated_at: "Older" pasa a ser el más reciente.
	if _, err := addVersion(ctx, repo, older.ID(), publishableDefinition, repoNow.Add(time.Minute)); err != nil {
		t.Fatalf("add version: %v", err)
	}

	list, err := repo.List(ctx, workspaceID, nil, 10)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if got, want := workflowIDs(list), []string{older.ID(), newer.ID()}; !slices.Equal(got, want) {
		t.Errorf("list order = %v, want %v", got, want)
	}

	other, err := repo.List(ctx, otherWorkspaceID, nil, 10)
	if err != nil || len(other) != 0 {
		t.Errorf("other workspace list = %d items, err %v; want empty", len(other), err)
	}
}

// TestWorkflowRepositoryListPagination recorre el listado por páginas con
// varios workflows editados en el mismo instante: el id desempata y ninguna
// fila se repite ni se pierde entre páginas.
func TestWorkflowRepositoryListPagination(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	var tied []string
	for range 4 {
		w, _ := createWorkflow(t, repo, "Tied", draftDefinition)
		tied = append(tied, w.ID())
	}
	latest, _ := createWorkflow(t, repo, "Latest", draftDefinition)
	if _, err := addVersion(ctx, repo, latest.ID(), draftDefinition, repoNow.Add(time.Minute)); err != nil {
		t.Fatalf("add version: %v", err)
	}
	// Orden esperado: el editado después primero; los empatados por id DESC.
	slices.Sort(tied)
	slices.Reverse(tied)
	want := append([]string{latest.ID()}, tied...)

	var got []string
	var after *authoring.WorkflowCursor
	for page := 0; ; page++ {
		if page > len(want) {
			t.Fatalf("pagination did not terminate: %v", got)
		}
		list, err := repo.List(ctx, workspaceID, after, 2)
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		if len(list) == 0 {
			break
		}
		got = append(got, workflowIDs(list)...)
		last := list[len(list)-1]
		after = &authoring.WorkflowCursor{UpdatedAt: last.UpdatedAt(), ID: last.ID()}
	}
	if !slices.Equal(got, want) {
		t.Errorf("paginated order = %v, want %v", got, want)
	}

	t.Run("cursor from another workspace does not leak rows", func(t *testing.T) {
		list, err := repo.List(ctx, otherWorkspaceID, &authoring.WorkflowCursor{UpdatedAt: repoNow.Add(time.Hour), ID: latest.ID()}, 10)
		if err != nil || len(list) != 0 {
			t.Errorf("got %d items, err %v; want empty", len(list), err)
		}
	})
}

func workflowIDs(list []*workflow.Workflow) []string {
	out := make([]string, len(list))
	for i, w := range list {
		out[i] = w.ID()
	}
	return out
}

// TestWorkflowRepositoryTenantIsolation: desde otro workspace un workflow
// existente se comporta como inexistente, en lecturas y en escrituras.
func TestWorkflowRepositoryTenantIsolation(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	w, v := createWorkflow(t, repo, "Private", publishableDefinition)
	fnCalled := false

	checks := map[string]func() error{
		"get": func() error { _, err := repo.Get(ctx, otherWorkspaceID, w.ID()); return err },
		"update": func() error {
			_, err := repo.Update(ctx, otherWorkspaceID, w.ID(), func(*workflow.Workflow) error { fnCalled = true; return nil })
			return err
		},
		"add version": func() error {
			_, err := repo.AddVersion(ctx, otherWorkspaceID, w.ID(), func(*workflow.Workflow, int) (*workflow.Version, error) {
				fnCalled = true
				return nil, nil
			})
			return err
		},
		"update with version": func() error {
			_, err := repo.UpdateWithVersion(ctx, otherWorkspaceID, w.ID(), v.ID(), func(*workflow.Workflow, *workflow.Version) error {
				fnCalled = true
				return nil
			})
			return err
		},
		"unknown workflow": func() error { _, err := repo.Get(ctx, workspaceID, ids.NewUUID()); return err },
		"malformed id":     func() error { _, err := repo.Get(ctx, workspaceID, "not-a-uuid"); return err },
		"malformed id under lock": func() error {
			_, err := repo.Update(ctx, workspaceID, "not-a-uuid", func(*workflow.Workflow) error { fnCalled = true; return nil })
			return err
		},
	}
	for name, check := range checks {
		t.Run(name, func(t *testing.T) {
			if err := check(); !errors.Is(err, workflow.ErrWorkflowNotFound) {
				t.Errorf("err = %v, want ErrWorkflowNotFound", err)
			}
		})
	}
	if fnCalled {
		t.Error("update function ran for a workflow outside the workspace")
	}

	versionChecks := map[string]func() error{
		"get version":    func() error { _, err := repo.GetVersion(ctx, otherWorkspaceID, w.ID(), v.ID()); return err },
		"latest version": func() error { _, err := repo.LatestVersion(ctx, otherWorkspaceID, w.ID()); return err },
		"malformed version id": func() error {
			_, err := repo.GetVersion(ctx, workspaceID, w.ID(), "not-a-uuid")
			return err
		},
	}
	for name, check := range versionChecks {
		t.Run(name, func(t *testing.T) {
			if err := check(); !errors.Is(err, workflow.ErrVersionNotFound) {
				t.Errorf("err = %v, want ErrVersionNotFound", err)
			}
		})
	}
}

func TestWorkflowRepositoryUpdate(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	w, _ := createWorkflow(t, repo, "Lifecycle", publishableDefinition)

	t.Run("domain error rolls back", func(t *testing.T) {
		_, err := repo.Update(ctx, workspaceID, w.ID(), func(w *workflow.Workflow) error {
			return w.Pause(repoNow.Add(time.Hour)) // DRAFT no se puede pausar
		})
		if !errors.Is(err, workflow.ErrInvalidTransition) {
			t.Fatalf("err = %v, want ErrInvalidTransition", err)
		}
		got, _ := repo.Get(ctx, workspaceID, w.ID())
		assertSameWorkflow(t, got, w)
	})

	t.Run("successful transition is persisted", func(t *testing.T) {
		archivedAt := repoNow.Add(2 * time.Hour)
		updated, err := repo.Update(ctx, workspaceID, w.ID(), func(w *workflow.Workflow) error {
			return w.Archive(archivedAt)
		})
		if err != nil {
			t.Fatalf("archive: %v", err)
		}
		got, err := repo.Get(ctx, workspaceID, w.ID())
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		assertSameWorkflow(t, got, updated)
		if got.Status() != workflow.StatusArchived || !got.UpdatedAt().Equal(archivedAt) {
			t.Errorf("stored workflow = %s at %v", got.Status(), got.UpdatedAt())
		}
	})
}

func TestWorkflowRepositoryAddVersion(t *testing.T) {
	repo, pool := newRepo(t)
	ctx := context.Background()
	w, _ := createWorkflow(t, repo, "Versions", publishableDefinition)

	t.Run("next number and updated_at are persisted together", func(t *testing.T) {
		savedAt := repoNow.Add(time.Minute)
		v, err := addVersion(ctx, repo, w.ID(), draftDefinition, savedAt)
		if err != nil {
			t.Fatalf("add version: %v", err)
		}
		if v.Number() != 2 {
			t.Errorf("version number = %d, want 2", v.Number())
		}
		latest, err := repo.LatestVersion(ctx, workspaceID, w.ID())
		if err != nil || latest.ID() != v.ID() {
			t.Fatalf("latest = %v, %v; want %s", latest, err, v.ID())
		}
		got, _ := repo.Get(ctx, workspaceID, w.ID())
		if !got.UpdatedAt().Equal(savedAt) {
			t.Errorf("workflow updated_at = %v, want %v", got.UpdatedAt(), savedAt)
		}
	})

	t.Run("concurrent saves get distinct consecutive numbers", func(t *testing.T) {
		const writers = 8
		var wg sync.WaitGroup
		numbers := make(chan int, writers)
		errs := make(chan error, writers)
		for range writers {
			wg.Go(func() {
				v, err := addVersion(ctx, repo, w.ID(), publishableDefinition, repoNow.Add(time.Minute))
				if err != nil {
					errs <- err
					return
				}
				numbers <- v.Number()
			})
		}
		wg.Wait()
		close(numbers)
		close(errs)
		for err := range errs {
			t.Errorf("concurrent add version: %v", err)
		}
		var got []int
		for n := range numbers {
			got = append(got, n)
		}
		slices.Sort(got)
		want := []int{3, 4, 5, 6, 7, 8, 9, 10}
		if !slices.Equal(got, want) {
			t.Errorf("version numbers = %v, want %v", got, want)
		}
	})

	t.Run("update function without a version is an error, not a panic", func(t *testing.T) {
		_, err := repo.AddVersion(ctx, workspaceID, w.ID(), func(*workflow.Workflow, int) (*workflow.Version, error) {
			return nil, nil
		})
		if err == nil {
			t.Fatal("expected an error")
		}
	})

	t.Run("archived workflow rejects new versions without side effects", func(t *testing.T) {
		archived, _ := createWorkflow(t, repo, "Archived", publishableDefinition)
		if _, err := repo.Update(ctx, workspaceID, archived.ID(), func(w *workflow.Workflow) error {
			return w.Archive(repoNow)
		}); err != nil {
			t.Fatalf("archive: %v", err)
		}
		if _, err := addVersion(ctx, repo, archived.ID(), publishableDefinition, repoNow); !errors.Is(err, workflow.ErrWorkflowArchived) {
			t.Fatalf("err = %v, want ErrWorkflowArchived", err)
		}
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM workflow_versions WHERE workflow_id = $1`, archived.ID()).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Errorf("versions = %d, want 1", count)
		}
	})
}

func TestWorkflowRepositoryPublish(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	t.Run("publishing persists the workflow and the version", func(t *testing.T) {
		w, v := createWorkflow(t, repo, "Publishable", publishableDefinition)
		updated, err := publish(ctx, repo, workspaceID, w.ID(), v.ID())
		if err != nil {
			t.Fatalf("publish: %v", err)
		}
		got, _ := repo.Get(ctx, workspaceID, w.ID())
		assertSameWorkflow(t, got, updated)
		if got.Status() != workflow.StatusActive || got.PublishedVersionID() != v.ID() {
			t.Errorf("stored workflow = %s publishing %q", got.Status(), got.PublishedVersionID())
		}
		stored, _ := repo.GetVersion(ctx, workspaceID, w.ID(), v.ID())
		if at, ok := stored.PublishedAt(); !ok || !at.Equal(repoNow.Add(time.Hour)) {
			t.Errorf("published_at = %v, %v", at, ok)
		}
	})

	t.Run("invalid definition is rejected without side effects", func(t *testing.T) {
		w, v := createWorkflow(t, repo, "Draft only", draftDefinition)
		_, err := publish(ctx, repo, workspaceID, w.ID(), v.ID())
		var verr *workflow.ValidationError
		if !errors.As(err, &verr) {
			t.Fatalf("err = %v, want ValidationError", err)
		}
		got, _ := repo.Get(ctx, workspaceID, w.ID())
		assertSameWorkflow(t, got, w)
		stored, _ := repo.GetVersion(ctx, workspaceID, w.ID(), v.ID())
		if _, published := stored.PublishedAt(); published {
			t.Error("rejected publish stored published_at")
		}
	})

	t.Run("version of another workflow is not found", func(t *testing.T) {
		w, _ := createWorkflow(t, repo, "Target", publishableDefinition)
		_, foreign := createWorkflow(t, repo, "Foreign", publishableDefinition)
		if _, err := publish(ctx, repo, workspaceID, w.ID(), foreign.ID()); !errors.Is(err, workflow.ErrVersionNotFound) {
			t.Fatalf("err = %v, want ErrVersionNotFound", err)
		}
	})
}
