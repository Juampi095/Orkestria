// Package authoring contiene los casos de uso de autoría de workflows:
// crear, versionar, publicar, pausar, reanudar, archivar y consultar.
// Orquesta el dominio y la persistencia y aplica la autorización por rol;
// no conoce HTTP ni PostgreSQL.
package authoring

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Juampi095/Orkestria/backend/internal/domain/identity"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

// ErrForbidden indica que el actor no es miembro del workspace o su rol no
// alcanza para la operación.
var ErrForbidden = errors.New("forbidden")

// Actor es quién ejecuta el caso de uso y sobre qué workspace. En M1.5 lo
// arma la capa HTTP a partir de la identidad autenticada, nunca del payload.
type Actor struct {
	UserID      string
	WorkspaceID string
}

// WorkflowStore es la persistencia que necesitan estos casos de uso. Las
// operaciones con fn aplican la regla de dominio dentro de una transacción
// con el workflow bloqueado; si fn falla no se guarda nada.
type WorkflowStore interface {
	Create(ctx context.Context, w *workflow.Workflow, v *workflow.Version) error
	Get(ctx context.Context, workspaceID, workflowID string) (*workflow.Workflow, error)
	List(ctx context.Context, workspaceID string) ([]*workflow.Workflow, error)
	GetVersion(ctx context.Context, workspaceID, workflowID, versionID string) (*workflow.Version, error)
	LatestVersion(ctx context.Context, workspaceID, workflowID string) (*workflow.Version, error)
	Update(ctx context.Context, workspaceID, workflowID string, fn func(w *workflow.Workflow) error) (*workflow.Workflow, error)
	AddVersion(ctx context.Context, workspaceID, workflowID string, fn func(w *workflow.Workflow, number int) (*workflow.Version, error)) (*workflow.Version, error)
	UpdateWithVersion(ctx context.Context, workspaceID, workflowID, versionID string, fn func(w *workflow.Workflow, v *workflow.Version) error) (*workflow.Workflow, error)
}

// MembershipReader resuelve el rol de un usuario en un workspace.
type MembershipReader interface {
	Role(ctx context.Context, workspaceID, userID string) (identity.Role, error)
}

// Dependencies agrupa lo que necesita el servicio. NewID y Now se inyectan
// para que los tests sean deterministas.
type Dependencies struct {
	Store   WorkflowStore
	Members MembershipReader
	Limits  workflow.Limits
	NewID   func() string
	Now     func() time.Time
}

// Service implementa los casos de uso de autoría.
type Service struct {
	deps Dependencies
}

func NewService(deps Dependencies) *Service {
	return &Service{deps: deps}
}

// SystemNow es el reloj de producción. Trunca a microsegundos porque es la
// precisión de timestamptz: así el objeto en memoria y el guardado coinciden.
func SystemNow() time.Time {
	return time.Now().UTC().Truncate(time.Microsecond)
}

// CreateWorkflowInput son los datos para crear un workflow. Definition es el
// JSON crudo del envelope (spec §3.2).
type CreateWorkflowInput struct {
	Name        string
	Description string
	Definition  []byte
}

// CreateWorkflow crea un workflow en DRAFT junto con su versión 1.
func (s *Service) CreateWorkflow(ctx context.Context, actor Actor, in CreateWorkflowInput) (*workflow.Workflow, *workflow.Version, error) {
	if err := s.authorize(ctx, actor, identity.Role.CanEditWorkflows); err != nil {
		return nil, nil, err
	}
	def, err := workflow.ParseDefinition(in.Definition)
	if err != nil {
		return nil, nil, err
	}
	now := s.deps.Now()
	w, err := workflow.NewWorkflow(workflow.NewWorkflowParams{
		ID:          s.deps.NewID(),
		WorkspaceID: actor.WorkspaceID,
		Name:        in.Name,
		Description: in.Description,
		CreatedBy:   actor.UserID,
		Now:         now,
	})
	if err != nil {
		return nil, nil, err
	}
	v, err := w.NewVersion(workflow.NewVersionParams{
		ID: s.deps.NewID(), Number: 1, Definition: def, CreatedBy: actor.UserID, Now: now,
	}, s.deps.Limits)
	if err != nil {
		return nil, nil, err
	}
	if err := s.deps.Store.Create(ctx, w, v); err != nil {
		return nil, nil, err
	}
	return w, v, nil
}

// SaveVersion guarda una nueva versión inmutable con la definición dada.
func (s *Service) SaveVersion(ctx context.Context, actor Actor, workflowID string, definition []byte) (*workflow.Version, error) {
	if err := s.authorize(ctx, actor, identity.Role.CanEditWorkflows); err != nil {
		return nil, err
	}
	// Se parsea antes de abrir la transacción: no tiene sentido bloquear el
	// workflow para rechazar un JSON inválido.
	def, err := workflow.ParseDefinition(definition)
	if err != nil {
		return nil, err
	}
	return s.deps.Store.AddVersion(ctx, actor.WorkspaceID, workflowID, func(w *workflow.Workflow, number int) (*workflow.Version, error) {
		return w.NewVersion(workflow.NewVersionParams{
			ID: s.deps.NewID(), Number: number, Definition: def, CreatedBy: actor.UserID, Now: s.deps.Now(),
		}, s.deps.Limits)
	})
}

// Publish publica una versión del workflow (ADR-012).
func (s *Service) Publish(ctx context.Context, actor Actor, workflowID, versionID string) (*workflow.Workflow, error) {
	if err := s.authorize(ctx, actor, identity.Role.CanEditWorkflows); err != nil {
		return nil, err
	}
	return s.deps.Store.UpdateWithVersion(ctx, actor.WorkspaceID, workflowID, versionID, func(w *workflow.Workflow, v *workflow.Version) error {
		return w.Publish(v, s.deps.Limits, s.deps.Now())
	})
}

// Pause deja de aceptar ejecuciones nuevas.
func (s *Service) Pause(ctx context.Context, actor Actor, workflowID string) (*workflow.Workflow, error) {
	return s.transition(ctx, actor, workflowID, identity.Role.CanEditWorkflows, (*workflow.Workflow).Pause)
}

// Resume vuelve a aceptar ejecuciones de la versión publicada.
func (s *Service) Resume(ctx context.Context, actor Actor, workflowID string) (*workflow.Workflow, error) {
	return s.transition(ctx, actor, workflowID, identity.Role.CanEditWorkflows, (*workflow.Workflow).Resume)
}

// Archive deja el workflow en solo lectura. Es irreversible: solo el owner.
func (s *Service) Archive(ctx context.Context, actor Actor, workflowID string) (*workflow.Workflow, error) {
	return s.transition(ctx, actor, workflowID, identity.Role.CanArchiveWorkflows, (*workflow.Workflow).Archive)
}

func (s *Service) transition(ctx context.Context, actor Actor, workflowID string, allowed func(identity.Role) bool, apply func(*workflow.Workflow, time.Time) error) (*workflow.Workflow, error) {
	if err := s.authorize(ctx, actor, allowed); err != nil {
		return nil, err
	}
	return s.deps.Store.Update(ctx, actor.WorkspaceID, workflowID, func(w *workflow.Workflow) error {
		return apply(w, s.deps.Now())
	})
}

// WorkflowDetails es lo que devuelve GetWorkflow: metadatos, la última
// versión guardada y la publicada (nil si nunca se publicó).
type WorkflowDetails struct {
	Workflow  *workflow.Workflow
	Latest    *workflow.Version
	Published *workflow.Version
}

// GetWorkflow devuelve un workflow con su última versión y la publicada.
func (s *Service) GetWorkflow(ctx context.Context, actor Actor, workflowID string) (WorkflowDetails, error) {
	if err := s.authorize(ctx, actor, identity.Role.CanReadWorkflows); err != nil {
		return WorkflowDetails{}, err
	}
	w, err := s.deps.Store.Get(ctx, actor.WorkspaceID, workflowID)
	if err != nil {
		return WorkflowDetails{}, err
	}
	latest, err := s.deps.Store.LatestVersion(ctx, actor.WorkspaceID, workflowID)
	if err != nil {
		return WorkflowDetails{}, err
	}
	details := WorkflowDetails{Workflow: w, Latest: latest}
	if id := w.PublishedVersionID(); id != "" {
		details.Published, err = s.deps.Store.GetVersion(ctx, actor.WorkspaceID, workflowID, id)
		if err != nil {
			return WorkflowDetails{}, err
		}
	}
	return details, nil
}

// ListWorkflows devuelve los workflows del workspace del actor.
func (s *Service) ListWorkflows(ctx context.Context, actor Actor) ([]*workflow.Workflow, error) {
	if err := s.authorize(ctx, actor, identity.Role.CanReadWorkflows); err != nil {
		return nil, err
	}
	return s.deps.Store.List(ctx, actor.WorkspaceID)
}

// authorize verifica membresía y permiso antes de tocar datos: así un no
// miembro recibe ErrForbidden sin saber si el workflow pedido existe.
func (s *Service) authorize(ctx context.Context, actor Actor, allowed func(identity.Role) bool) error {
	role, err := s.deps.Members.Role(ctx, actor.WorkspaceID, actor.UserID)
	if errors.Is(err, identity.ErrNotMember) {
		return ErrForbidden
	}
	if err != nil {
		return fmt.Errorf("check membership: %w", err)
	}
	if !allowed(role) {
		return ErrForbidden
	}
	return nil
}
