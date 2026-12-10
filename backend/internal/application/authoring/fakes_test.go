package authoring

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Juampi095/Orkestria/backend/internal/domain/identity"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

// fakeStore es un WorkflowStore en memoria. Imita la semántica que importa del
// repositorio real: aislamiento por workspace y "todo o nada" en las
// operaciones con fn (se trabaja sobre copias y solo se guardan si fn no falla).
// El aislamiento real y la concurrencia se prueban en los tests de integración.
type fakeStore struct {
	mu        sync.Mutex
	workflows map[string]*workflow.Workflow
	versions  map[string][]*workflow.Version // por workflow id, en orden de número
}

func newFakeStore() *fakeStore {
	return &fakeStore{workflows: map[string]*workflow.Workflow{}, versions: map[string][]*workflow.Version{}}
}

func cloneWorkflow(w *workflow.Workflow) *workflow.Workflow {
	return workflow.RestoreWorkflow(workflow.WorkflowSnapshot{
		ID: w.ID(), WorkspaceID: w.WorkspaceID(), Name: w.Name(), Description: w.Description(),
		Status: w.Status(), PublishedVersionID: w.PublishedVersionID(), CreatedBy: w.CreatedBy(),
		CreatedAt: w.CreatedAt(), UpdatedAt: w.UpdatedAt(),
	})
}

func cloneVersion(v *workflow.Version) *workflow.Version {
	publishedAt, _ := v.PublishedAt()
	return workflow.RestoreVersion(workflow.VersionSnapshot{
		ID: v.ID(), WorkflowID: v.WorkflowID(), Number: v.Number(), Definition: v.Definition(),
		CreatedBy: v.CreatedBy(), CreatedAt: v.CreatedAt(), PublishedAt: publishedAt,
	})
}

// lookup devuelve una copia del workflow si pertenece al workspace. Requiere mu tomado.
func (s *fakeStore) lookup(workspaceID, workflowID string) (*workflow.Workflow, error) {
	w, ok := s.workflows[workflowID]
	if !ok || w.WorkspaceID() != workspaceID {
		return nil, workflow.ErrWorkflowNotFound
	}
	return cloneWorkflow(w), nil
}

func (s *fakeStore) Create(_ context.Context, w *workflow.Workflow, v *workflow.Version) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.workflows[w.ID()]; exists {
		return fmt.Errorf("duplicate workflow %s", w.ID())
	}
	s.workflows[w.ID()] = cloneWorkflow(w)
	s.versions[w.ID()] = []*workflow.Version{cloneVersion(v)}
	return nil
}

func (s *fakeStore) Get(_ context.Context, workspaceID, workflowID string) (*workflow.Workflow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lookup(workspaceID, workflowID)
}

func (s *fakeStore) List(_ context.Context, workspaceID string, after *WorkflowCursor, limit int) ([]*workflow.Workflow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// newestFirst ordena por (updated_at DESC, id DESC), como el repositorio.
	newestFirst := func(updatedA time.Time, idA string, updatedB time.Time, idB string) int {
		if c := updatedB.Compare(updatedA); c != 0 {
			return c
		}
		return strings.Compare(idB, idA)
	}
	var out []*workflow.Workflow
	for _, w := range s.workflows {
		if w.WorkspaceID() != workspaceID {
			continue
		}
		if after != nil && newestFirst(w.UpdatedAt(), w.ID(), after.UpdatedAt, after.ID) <= 0 {
			continue
		}
		out = append(out, cloneWorkflow(w))
	}
	slices.SortFunc(out, func(a, b *workflow.Workflow) int {
		return newestFirst(a.UpdatedAt(), a.ID(), b.UpdatedAt(), b.ID())
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *fakeStore) GetVersion(_ context.Context, workspaceID, workflowID, versionID string) (*workflow.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.lookup(workspaceID, workflowID); err != nil {
		return nil, workflow.ErrVersionNotFound
	}
	return s.findVersion(workflowID, versionID)
}

func (s *fakeStore) LatestVersion(_ context.Context, workspaceID, workflowID string) (*workflow.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	versions := s.versions[workflowID]
	if _, err := s.lookup(workspaceID, workflowID); err != nil || len(versions) == 0 {
		return nil, workflow.ErrVersionNotFound
	}
	return cloneVersion(versions[len(versions)-1]), nil
}

// findVersion devuelve una copia de la versión. Requiere mu tomado.
func (s *fakeStore) findVersion(workflowID, versionID string) (*workflow.Version, error) {
	for _, v := range s.versions[workflowID] {
		if v.ID() == versionID {
			return cloneVersion(v), nil
		}
	}
	return nil, workflow.ErrVersionNotFound
}

func (s *fakeStore) Update(_ context.Context, workspaceID, workflowID string, fn func(*workflow.Workflow) error) (*workflow.Workflow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, err := s.lookup(workspaceID, workflowID)
	if err != nil {
		return nil, err
	}
	if err := fn(w); err != nil {
		return nil, err
	}
	s.workflows[w.ID()] = cloneWorkflow(w)
	return w, nil
}

func (s *fakeStore) AddVersion(_ context.Context, workspaceID, workflowID string, fn func(*workflow.Workflow, int) (*workflow.Version, error)) (*workflow.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, err := s.lookup(workspaceID, workflowID)
	if err != nil {
		return nil, err
	}
	v, err := fn(w, len(s.versions[workflowID])+1)
	if err != nil {
		return nil, err
	}
	s.workflows[w.ID()] = cloneWorkflow(w)
	s.versions[workflowID] = append(s.versions[workflowID], cloneVersion(v))
	return v, nil
}

func (s *fakeStore) UpdateWithVersion(_ context.Context, workspaceID, workflowID, versionID string, fn func(*workflow.Workflow, *workflow.Version) error) (*workflow.Workflow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, err := s.lookup(workspaceID, workflowID)
	if err != nil {
		return nil, err
	}
	v, err := s.findVersion(workflowID, versionID)
	if err != nil {
		return nil, err
	}
	if err := fn(w, v); err != nil {
		return nil, err
	}
	s.workflows[w.ID()] = cloneWorkflow(w)
	for i, stored := range s.versions[workflowID] {
		if stored.ID() == v.ID() {
			s.versions[workflowID][i] = cloneVersion(v)
		}
	}
	return w, nil
}

// fakeMembers resuelve roles desde un mapa (workspace, usuario) -> rol.
type fakeMembers map[[2]string]identity.Role

func (m fakeMembers) Role(_ context.Context, workspaceID, userID string) (identity.Role, error) {
	role, ok := m[[2]string{workspaceID, userID}]
	if !ok {
		return "", identity.ErrNotMember
	}
	return role, nil
}
