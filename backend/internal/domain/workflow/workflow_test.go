package workflow

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

var (
	// Instantes fijos en una zona no UTC para verificar que se normalizan.
	t0 = time.Date(2026, 12, 3, 10, 0, 0, 0, time.FixedZone("ART", -3*60*60))
	t1 = t0.Add(time.Hour)
	t2 = t0.Add(2 * time.Hour)
)

func newTestWorkflow(t *testing.T) *Workflow {
	t.Helper()
	w, err := NewWorkflow(NewWorkflowParams{
		ID: "wf_1", WorkspaceID: "ws_1", Name: "Lead routing", CreatedBy: "user_1", Now: t0,
	})
	if err != nil {
		t.Fatalf("new workflow: %v", err)
	}
	return w
}

func newTestVersion(t *testing.T, w *Workflow, number int, d Definition) *Version {
	t.Helper()
	v, err := w.NewVersion(NewVersionParams{
		ID: fmt.Sprintf("v_%d", number), Number: number, Definition: d, CreatedBy: "user_1", Now: t0,
	}, DefaultLimits())
	if err != nil {
		t.Fatalf("new version: %v", err)
	}
	return v
}

// workflowInStatus lleva un workflow nuevo al estado pedido por el camino válido.
func workflowInStatus(t *testing.T, s Status) *Workflow {
	t.Helper()
	w := newTestWorkflow(t)
	if s == StatusDraft {
		return w
	}
	if s == StatusArchived {
		if err := w.Archive(t0); err != nil {
			t.Fatal(err)
		}
		return w
	}
	if err := w.Publish(newTestVersion(t, w, 1, leadDefinition(t)), DefaultLimits(), t0); err != nil {
		t.Fatal(err)
	}
	if s == StatusPaused {
		if err := w.Pause(t0); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

func TestNewWorkflow(t *testing.T) {
	w, err := NewWorkflow(NewWorkflowParams{
		ID: "wf_1", WorkspaceID: "ws_1", Name: "  Lead routing  ", Description: " Routes leads ", CreatedBy: "user_1", Now: t0,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if w.Name() != "Lead routing" || w.Description() != "Routes leads" {
		t.Errorf("name/description not trimmed: %q / %q", w.Name(), w.Description())
	}
	if w.Status() != StatusDraft || w.PublishedVersionID() != "" {
		t.Errorf("new workflow = %s with published version %q, want DRAFT without one", w.Status(), w.PublishedVersionID())
	}
	if w.CreatedAt().Location() != time.UTC || !w.CreatedAt().Equal(t0) || !w.UpdatedAt().Equal(t0) {
		t.Errorf("timestamps not normalized to UTC: %v / %v", w.CreatedAt(), w.UpdatedAt())
	}
}

func TestNewWorkflowValidation(t *testing.T) {
	tests := []struct {
		name, wfName, description string
		want                      []string
	}{
		{name: "blank name", wfName: "   ", want: []string{"required@/name"}},
		{name: "name too long", wfName: strings.Repeat("ñ", maxNameLength+1), want: []string{"too_long@/name"}},
		{name: "name at the limit", wfName: strings.Repeat("ñ", maxNameLength)},
		{name: "NUL in name", wfName: "a\x00b", want: []string{"invalid_value@/name"}},
		{name: "NUL in description", wfName: "ok", description: "x\x00", want: []string{"invalid_value@/description"}},
		{
			name: "all problems at once", wfName: "", description: strings.Repeat("a", maxDescriptionLength+1),
			want: []string{"required@/name", "too_long@/description"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewWorkflow(NewWorkflowParams{Name: tt.wfName, Description: tt.description, Now: t0})
			if tt.want == nil {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			assertKeys(t, validationProblems(t, err), tt.want)
		})
	}
}

func TestLifecycleTransitions(t *testing.T) {
	ops := map[string]func(*Workflow, time.Time) error{
		"pause":   (*Workflow).Pause,
		"resume":  (*Workflow).Resume,
		"archive": (*Workflow).Archive,
	}
	// want vacío significa transición inválida.
	tests := []struct {
		from Status
		op   string
		want Status
	}{
		{StatusDraft, "pause", ""},
		{StatusActive, "pause", StatusPaused},
		{StatusPaused, "pause", ""},
		{StatusArchived, "pause", ""},
		{StatusDraft, "resume", ""},
		{StatusActive, "resume", ""},
		{StatusPaused, "resume", StatusActive},
		{StatusArchived, "resume", ""},
		{StatusDraft, "archive", StatusArchived},
		{StatusActive, "archive", StatusArchived},
		{StatusPaused, "archive", StatusArchived},
		{StatusArchived, "archive", ""},
	}
	for _, tt := range tests {
		t.Run(string(tt.from)+" "+tt.op, func(t *testing.T) {
			w := workflowInStatus(t, tt.from)
			before := w.UpdatedAt()

			err := ops[tt.op](w, t2)

			if tt.want == "" {
				if !errors.Is(err, ErrInvalidTransition) {
					t.Fatalf("err = %v, want ErrInvalidTransition", err)
				}
				if w.Status() != tt.from || !w.UpdatedAt().Equal(before) {
					t.Errorf("failed transition changed the workflow: %s, %v", w.Status(), w.UpdatedAt())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if w.Status() != tt.want || !w.UpdatedAt().Equal(t2) {
				t.Errorf("got %s at %v, want %s at %v", w.Status(), w.UpdatedAt(), tt.want, t2)
			}
		})
	}
}

func TestPublish(t *testing.T) {
	t.Run("draft becomes active and the version records its first publish", func(t *testing.T) {
		w := newTestWorkflow(t)
		v := newTestVersion(t, w, 1, leadDefinition(t))

		if err := w.Publish(v, DefaultLimits(), t1); err != nil {
			t.Fatalf("publish: %v", err)
		}
		if w.Status() != StatusActive || w.PublishedVersionID() != v.ID() || !w.UpdatedAt().Equal(t1) {
			t.Errorf("workflow = %s, published %q, updated %v", w.Status(), w.PublishedVersionID(), w.UpdatedAt())
		}
		if at, ok := v.PublishedAt(); !ok || !at.Equal(t1) {
			t.Errorf("published_at = %v, %v; want %v", at, ok, t1)
		}

		// Republicar la misma versión no pisa la fecha del primer publish.
		if err := w.Publish(v, DefaultLimits(), t2); err != nil {
			t.Fatalf("republish: %v", err)
		}
		if at, _ := v.PublishedAt(); !at.Equal(t1) {
			t.Errorf("published_at changed on republish: %v", at)
		}
	})

	t.Run("an older version can be published again as a rollback", func(t *testing.T) {
		w := newTestWorkflow(t)
		v1 := newTestVersion(t, w, 1, leadDefinition(t))
		v2 := newTestVersion(t, w, 2, leadDefinition(t))
		for _, v := range []*Version{v1, v2, v1} {
			if err := w.Publish(v, DefaultLimits(), t1); err != nil {
				t.Fatalf("publish v%d: %v", v.Number(), err)
			}
		}
		if w.PublishedVersionID() != v1.ID() || w.Status() != StatusActive {
			t.Errorf("published %q in %s, want %q in ACTIVE", w.PublishedVersionID(), w.Status(), v1.ID())
		}
	})

	t.Run("publishing while paused keeps the workflow paused", func(t *testing.T) {
		w := workflowInStatus(t, StatusPaused)
		fix := newTestVersion(t, w, 2, leadDefinition(t))

		if err := w.Publish(fix, DefaultLimits(), t1); err != nil {
			t.Fatalf("publish: %v", err)
		}
		if w.Status() != StatusPaused || w.PublishedVersionID() != fix.ID() {
			t.Errorf("got %s with %q, want PAUSED with %q", w.Status(), w.PublishedVersionID(), fix.ID())
		}
	})

	t.Run("archived workflow cannot be published", func(t *testing.T) {
		w := newTestWorkflow(t)
		v := newTestVersion(t, w, 1, leadDefinition(t))
		if err := w.Archive(t1); err != nil {
			t.Fatal(err)
		}
		if err := w.Publish(v, DefaultLimits(), t2); !errors.Is(err, ErrInvalidTransition) {
			t.Fatalf("err = %v, want ErrInvalidTransition", err)
		}
	})

	t.Run("version of another workflow is rejected", func(t *testing.T) {
		w := newTestWorkflow(t)
		other := newTestWorkflow(t)
		other.id = "wf_2"
		v := newTestVersion(t, other, 1, leadDefinition(t))

		if err := w.Publish(v, DefaultLimits(), t1); !errors.Is(err, ErrVersionNotInWorkflow) {
			t.Fatalf("err = %v, want ErrVersionNotInWorkflow", err)
		}
	})

	t.Run("invalid definition is rejected without side effects", func(t *testing.T) {
		w := newTestWorkflow(t)
		d := leadDefinition(t)
		d.Edges = d.Edges[1:] // classify queda inalcanzable
		v := newTestVersion(t, w, 1, d)

		err := w.Publish(v, DefaultLimits(), t1)

		ps := validationProblems(t, err)
		if len(ps) == 0 || ps[0].Code != CodeUnreachableNode {
			t.Errorf("problems = %v, want unreachable_node first", keys(ps))
		}
		if _, published := v.PublishedAt(); published || w.Status() != StatusDraft || w.PublishedVersionID() != "" {
			t.Error("failed publish changed the workflow or the version")
		}
	})
}

func TestNewVersion(t *testing.T) {
	t.Run("a structurally valid draft can be saved even if it cannot be published", func(t *testing.T) {
		w := newTestWorkflow(t)
		d, err := ParseDefinition([]byte(`{"schema_version": "1.0", "nodes": [{"id": "a", "type": "data.transform"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		v, err := w.NewVersion(NewVersionParams{ID: "v_1", Number: 1, Definition: d, Now: t1}, DefaultLimits())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if v.WorkflowID() != w.ID() || v.Number() != 1 || !v.CreatedAt().Equal(t1) || !w.UpdatedAt().Equal(t1) {
			t.Errorf("version %+v / workflow updated %v", v, w.UpdatedAt())
		}
	})

	t.Run("structural problems are rejected", func(t *testing.T) {
		w := newTestWorkflow(t)
		d := leadDefinition(t)
		d.SchemaVersion = "0.9"
		_, err := w.NewVersion(NewVersionParams{ID: "v_1", Number: 1, Definition: d, Now: t1}, DefaultLimits())
		assertKeys(t, validationProblems(t, err), []string{"unsupported_schema_version@/schema_version"})
	})

	t.Run("non-positive version number is rejected", func(t *testing.T) {
		w := newTestWorkflow(t)
		_, err := w.NewVersion(NewVersionParams{ID: "v_0", Number: 0, Definition: leadDefinition(t), Now: t1}, DefaultLimits())
		if err == nil {
			t.Fatal("expected error for version number 0")
		}
	})

	t.Run("archived workflow is read-only", func(t *testing.T) {
		w := workflowInStatus(t, StatusArchived)
		_, err := w.NewVersion(NewVersionParams{ID: "v_1", Number: 1, Definition: leadDefinition(t), Now: t1}, DefaultLimits())
		if !errors.Is(err, ErrWorkflowArchived) {
			t.Fatalf("err = %v, want ErrWorkflowArchived", err)
		}
	})

	t.Run("version definition is immutable", func(t *testing.T) {
		w := newTestWorkflow(t)
		input := leadDefinition(t)
		v := newTestVersion(t, w, 1, input)

		input.Nodes[0].ID = "changed_by_caller"
		read := v.Definition()
		read.Nodes[0].ID = "changed_by_reader"

		if got := v.Definition().Nodes[0].ID; got != "trigger_01" {
			t.Errorf("version definition was mutated: node id %q", got)
		}
	})
}
