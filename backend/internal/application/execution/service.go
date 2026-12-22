// Package execution contiene los casos de uso de ejecución de workflows
// (ejecutar a mano, cancelar y consultar) y el motor que procesa los nodos de
// la cola durable. Orquesta el dominio y la persistencia y aplica la
// autorización por rol; no conoce HTTP ni PostgreSQL.
package execution

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	domain "github.com/Juampi095/Orkestria/backend/internal/domain/execution"
	"github.com/Juampi095/Orkestria/backend/internal/domain/identity"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

// Errores propios de estos casos de uso. Los del dominio y la persistencia
// (por ejemplo domain.ErrWorkflowNotActive, domain.ErrExecutionNotFound o
// workflow.ErrWorkflowNotFound) se devuelven tal cual.
var (
	// ErrForbidden: el actor no es miembro del workspace o su rol no alcanza.
	ErrForbidden = errors.New("forbidden")
	// ErrTriggerNotManual: la versión publicada empieza con otro trigger; sus
	// nodos esperan la salida de ese trigger, no la de una corrida manual.
	ErrTriggerNotManual = errors.New("published version does not start with a manual trigger")
	// ErrInvalidStatusFilter: el filtro de estado del listado no es un estado conocido.
	ErrInvalidStatusFilter = errors.New("invalid execution status filter")
)

// Actor es quién ejecuta el caso de uso y sobre qué workspace. Lo arma la
// capa HTTP a partir de la identidad autenticada, nunca del payload.
type Actor struct {
	UserID      string
	WorkspaceID string
}

// ExecutionStore es la persistencia de ejecuciones que usan estos casos de uso.
type ExecutionStore interface {
	// Create devuelve domain.ErrWorkflowNotActive si el workflow dejó de estar
	// ACTIVE antes de crear la ejecución (lo verifica en su transacción), y
	// domain.ErrDuplicateIdempotencyKey si la clave ya se usó en ese webhook.
	Create(ctx context.Context, n domain.NewExecution) error
	FindByIdempotencyKey(ctx context.Context, webhookEndpointID, key string) (domain.Execution, error)
	RequestCancel(ctx context.Context, workspaceID, executionID string, now time.Time) (domain.Execution, error)
	Get(ctx context.Context, workspaceID, executionID string) (domain.Execution, error)
	// List devuelve hasta limit ejecuciones en orden (created_at DESC, id
	// DESC), filtradas y empezando después de after (nil = desde el principio).
	// Son resúmenes: sin TriggerPayload ni FinalOutput.
	List(ctx context.Context, workspaceID string, filter domain.ExecutionFilter, after *domain.ExecutionCursor, limit int) ([]domain.Execution, error)
	Nodes(ctx context.Context, workspaceID, executionID string) ([]domain.NodeExecution, error)
	Events(ctx context.Context, workspaceID, executionID string) ([]domain.Event, error)
}

// WorkflowReader lee el workflow y su versión publicada.
type WorkflowReader interface {
	Get(ctx context.Context, workspaceID, workflowID string) (*workflow.Workflow, error)
	VersionReader
}

// VersionReader lee una versión inmutable de un workflow.
type VersionReader interface {
	GetVersion(ctx context.Context, workspaceID, workflowID, versionID string) (*workflow.Version, error)
}

// MembershipReader resuelve el rol de un usuario en un workspace.
type MembershipReader interface {
	Role(ctx context.Context, workspaceID, userID string) (identity.Role, error)
}

// Dependencies agrupa lo que necesita el servicio. NewID, NewToken y Now se
// inyectan para que los tests sean deterministas.
type Dependencies struct {
	Executions ExecutionStore
	Webhooks   WebhookStore
	Workflows  WorkflowReader
	Members    MembershipReader
	NewID      func() string
	// NewToken devuelve size bytes aleatorios de crypto/rand en base64url
	// (ids.NewToken): el public_id y el secreto de los webhooks.
	NewToken func(size int) string
	Now      func() time.Time
}

// Service implementa los casos de uso de ejecución.
type Service struct {
	deps Dependencies
}

func NewService(deps Dependencies) *Service {
	return &Service{deps: deps}
}

// emptyPayload es el payload de una ejecución manual que no mandó ninguno.
var emptyPayload = json.RawMessage(`{}`)

// StartManual encola una ejecución de la versión publicada del workflow con
// payload como entrada del trigger. payload debe ser JSON válido (lo
// garantiza quien lo decodificó); vacío equivale a {}. El worker la procesa
// después: la ejecución vuelve en QUEUED.
func (s *Service) StartManual(ctx context.Context, actor Actor, workflowID string, payload json.RawMessage) (domain.Execution, error) {
	if err := s.authorize(ctx, actor, identity.Role.CanRunWorkflows); err != nil {
		return domain.Execution{}, err
	}
	if len(payload) == 0 {
		payload = emptyPayload
	}
	return s.startPublished(ctx, domain.NewExecution{
		WorkspaceID:    actor.WorkspaceID,
		WorkflowID:     workflowID,
		TriggerType:    domain.TriggerManual,
		TriggerPayload: payload,
	}, workflow.NodeTriggerManual, ErrTriggerNotManual)
}

// startPublished encola una ejecución de la versión publicada del workflow
// de n, que tiene que estar ACTIVE (si no, domain.ErrWorkflowNotActive) y
// empezar con un trigger del tipo want (si no, errWrongTrigger). Completa en
// n el id, la versión, el nodo trigger y el instante.
//
// El chequeo de ACTIVE de acá evita leer la versión de un workflow que no la
// tiene (DRAFT) y da el error sin abrir una transacción. El que decide es el
// de ExecutionStore.Create, dentro de su transacción: si el workflow se pausa
// entre los dos, la ejecución se rechaza igual.
func (s *Service) startPublished(ctx context.Context, n domain.NewExecution, want workflow.NodeType, errWrongTrigger error) (domain.Execution, error) {
	w, err := s.deps.Workflows.Get(ctx, n.WorkspaceID, n.WorkflowID)
	if err != nil {
		return domain.Execution{}, err
	}
	// ACTIVE implica una versión publicada: solo Publish saca a un workflow de DRAFT.
	if w.Status() != workflow.StatusActive {
		return domain.Execution{}, domain.ErrWorkflowNotActive
	}
	version, err := s.deps.Workflows.GetVersion(ctx, n.WorkspaceID, n.WorkflowID, w.PublishedVersionID())
	if err != nil {
		return domain.Execution{}, fmt.Errorf("read published version: %w", err)
	}
	trigger, ok := version.Definition().Trigger()
	if !ok || trigger.Type != want {
		return domain.Execution{}, errWrongTrigger
	}

	n.ID = s.deps.NewID()
	n.WorkflowVersionID = version.ID()
	n.TriggerNodeID = trigger.ID
	n.TriggerNodeType = string(trigger.Type)
	n.Now = s.deps.Now()
	if err := s.deps.Executions.Create(ctx, n); err != nil {
		return domain.Execution{}, err
	}
	return domain.Execution{
		ID:                n.ID,
		WorkspaceID:       n.WorkspaceID,
		WorkflowID:        n.WorkflowID,
		WorkflowVersionID: n.WorkflowVersionID,
		WebhookEndpointID: n.WebhookEndpointID,
		TriggerType:       n.TriggerType,
		Status:            domain.StatusQueued,
		TriggerPayload:    n.TriggerPayload,
		IdempotencyKey:    n.IdempotencyKey,
		CreatedAt:         n.Now,
	}, nil
}

// RequestCancel pide cancelar una ejecución (decisión D4). Una ejecución ya
// terminada devuelve domain.ErrExecutionFinished.
func (s *Service) RequestCancel(ctx context.Context, actor Actor, executionID string) (domain.Execution, error) {
	if err := s.authorize(ctx, actor, identity.Role.CanRunWorkflows); err != nil {
		return domain.Execution{}, err
	}
	return s.deps.Executions.RequestCancel(ctx, actor.WorkspaceID, executionID, s.deps.Now())
}

// GetExecution devuelve el estado y el resumen de una ejecución.
func (s *Service) GetExecution(ctx context.Context, actor Actor, executionID string) (domain.Execution, error) {
	if err := s.authorize(ctx, actor, identity.Role.CanReadWorkflows); err != nil {
		return domain.Execution{}, err
	}
	return s.deps.Executions.Get(ctx, actor.WorkspaceID, executionID)
}

// ListNodes devuelve los nodos alcanzados por una ejecución, en orden.
func (s *Service) ListNodes(ctx context.Context, actor Actor, executionID string) ([]domain.NodeExecution, error) {
	if err := s.authorizeExisting(ctx, actor, executionID); err != nil {
		return nil, err
	}
	return s.deps.Executions.Nodes(ctx, actor.WorkspaceID, executionID)
}

// ListEvents devuelve el historial de una ejecución, en orden.
func (s *Service) ListEvents(ctx context.Context, actor Actor, executionID string) ([]domain.Event, error) {
	if err := s.authorizeExisting(ctx, actor, executionID); err != nil {
		return nil, err
	}
	return s.deps.Executions.Events(ctx, actor.WorkspaceID, executionID)
}

// authorizeExisting autoriza la lectura y verifica que la ejecución exista en
// el workspace: los listados del repositorio devuelven vacío para una
// ejecución ajena, y el cliente tiene que poder distinguirlo de un 404.
func (s *Service) authorizeExisting(ctx context.Context, actor Actor, executionID string) error {
	_, err := s.GetExecution(ctx, actor, executionID)
	return err
}

// Tamaño de página del listado: la misma convención que los workflows (ADR-013).
const (
	DefaultPageSize = 50
	MaxPageSize     = 100
)

// ListExecutionsInput pide una página. Limit fuera de 1..MaxPageSize se
// normaliza (0 = DefaultPageSize); After nil pide la primera página.
type ListExecutionsInput struct {
	Filter domain.ExecutionFilter
	Limit  int
	After  *domain.ExecutionCursor
}

// ExecutionPage es una página del listado. Next es nil en la última página.
type ExecutionPage struct {
	Executions []domain.Execution
	Next       *domain.ExecutionCursor
}

// knownStatuses son los valores aceptados por el filtro de estado.
var knownStatuses = []domain.Status{
	domain.StatusQueued, domain.StatusRunning, domain.StatusCancelRequested,
	domain.StatusSucceeded, domain.StatusFailed, domain.StatusCancelled,
}

// ListExecutions devuelve una página de las ejecuciones del workspace, las
// más recientes primero (decisión D9).
func (s *Service) ListExecutions(ctx context.Context, actor Actor, in ListExecutionsInput) (ExecutionPage, error) {
	if err := s.authorize(ctx, actor, identity.Role.CanReadWorkflows); err != nil {
		return ExecutionPage{}, err
	}
	if in.Filter.Status != "" && !slices.Contains(knownStatuses, in.Filter.Status) {
		return ExecutionPage{}, ErrInvalidStatusFilter
	}
	limit := in.Limit
	switch {
	case limit <= 0:
		limit = DefaultPageSize
	case limit > MaxPageSize:
		limit = MaxPageSize
	}
	// Se pide uno de más: si llega, hay página siguiente, sin un COUNT aparte.
	list, err := s.deps.Executions.List(ctx, actor.WorkspaceID, in.Filter, in.After, limit+1)
	if err != nil {
		return ExecutionPage{}, err
	}
	page := ExecutionPage{Executions: list}
	if len(list) > limit {
		page.Executions = list[:limit]
		last := page.Executions[limit-1]
		page.Next = &domain.ExecutionCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	return page, nil
}

// authorize verifica membresía y permiso antes de tocar datos: así un no
// miembro recibe ErrForbidden sin saber si lo pedido existe.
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
