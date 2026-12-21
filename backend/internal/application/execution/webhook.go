package execution

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	domain "github.com/Juampi095/Orkestria/backend/internal/domain/execution"
	"github.com/Juampi095/Orkestria/backend/internal/domain/identity"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

var (
	// ErrTriggerNotWebhook: la versión publicada empieza con otro trigger,
	// así que un request al webhook no tiene qué disparar (decisión D8).
	ErrTriggerNotWebhook = errors.New("published version does not start with a webhook trigger")
	// ErrInvalidIdempotencyKey: la Idempotency-Key no tiene entre 1 y 255
	// caracteres de UTF-8 válido (los límites de la columna).
	ErrInvalidIdempotencyKey = errors.New("invalid idempotency key")
)

const (
	// webhookPublicIDBytes da los 22 caracteres que exige la tabla.
	webhookPublicIDBytes = 16
	// webhookSecretBytes: 256 bits, imposibles de adivinar por fuerza bruta.
	webhookSecretBytes      = 32
	maxIdempotencyKeyLength = 255
)

// WebhookStore es la persistencia de los webhooks de los workflows.
type WebhookStore interface {
	// Rotate crea el webhook o le reemplaza el secreto, y lo deja habilitado.
	Rotate(ctx context.Context, rot domain.WebhookRotation) (domain.WebhookEndpoint, error)
	// GetByWorkflow devuelve la metadata, sin el hash del secreto.
	GetByWorkflow(ctx context.Context, workspaceID, workflowID string) (domain.WebhookEndpoint, error)
	// FindEnabledByPublicID devuelve el webhook con el hash del secreto;
	// deshabilitado o inexistente, domain.ErrWebhookNotFound.
	FindEnabledByPublicID(ctx context.Context, publicID string) (domain.WebhookEndpoint, error)
}

// WebhookCredentials es el resultado de crear o rotar un webhook. Secret es
// la única vez que el secreto sale del servidor: solo se guarda su hash.
type WebhookCredentials struct {
	Endpoint domain.WebhookEndpoint
	Secret   string
}

// RotateWebhook crea el webhook del workflow o le genera un secreto nuevo
// (decisión D7). Al rotar, la URL (public_id) no cambia y el secreto anterior
// deja de valer en cuanto se confirma la rotación, sin período de gracia. Se
// permite en cualquier estado salvo ARCHIVED, para poder configurar al
// emisor antes de publicar.
func (s *Service) RotateWebhook(ctx context.Context, actor Actor, workflowID string) (WebhookCredentials, error) {
	if err := s.authorize(ctx, actor, identity.Role.CanEditWorkflows); err != nil {
		return WebhookCredentials{}, err
	}
	w, err := s.deps.Workflows.Get(ctx, actor.WorkspaceID, workflowID)
	if err != nil {
		return WebhookCredentials{}, err
	}
	if w.Status() == workflow.StatusArchived {
		return WebhookCredentials{}, workflow.ErrWorkflowArchived
	}
	secret := s.deps.NewToken(webhookSecretBytes)
	endpoint, err := s.deps.Webhooks.Rotate(ctx, domain.WebhookRotation{
		ID:          s.deps.NewID(),
		WorkspaceID: actor.WorkspaceID,
		WorkflowID:  workflowID,
		PublicID:    s.deps.NewToken(webhookPublicIDBytes),
		SecretHash:  domain.HashWebhookSecret(secret),
		Now:         s.deps.Now(),
	})
	if err != nil {
		return WebhookCredentials{}, err
	}
	return WebhookCredentials{Endpoint: endpoint, Secret: secret}, nil
}

// GetWebhook devuelve la metadata del webhook del workflow, sin secreto. Un
// workflow sin webhook devuelve domain.ErrWebhookNotFound, y uno inexistente
// workflow.ErrWorkflowNotFound: el cliente distingue "crealo" de "no existe".
func (s *Service) GetWebhook(ctx context.Context, actor Actor, workflowID string) (domain.WebhookEndpoint, error) {
	if err := s.authorize(ctx, actor, identity.Role.CanEditWorkflows); err != nil {
		return domain.WebhookEndpoint{}, err
	}
	if _, err := s.deps.Workflows.Get(ctx, actor.WorkspaceID, workflowID); err != nil {
		return domain.WebhookEndpoint{}, err
	}
	return s.deps.Webhooks.GetByWorkflow(ctx, actor.WorkspaceID, workflowID)
}

// WebhookRequest es el request entrante ya filtrado por la capa HTTP: Body
// es JSON válido, y Query y Headers traen solo lo permitido (decisión D8).
type WebhookRequest struct {
	Body           json.RawMessage
	Query          map[string]string
	Headers        map[string]string
	IdempotencyKey string // vacío: sin deduplicación
}

// WebhookStart es la ejecución aceptada. Replayed indica que la
// Idempotency-Key ya se había usado y Execution es la original.
type WebhookStart struct {
	Execution domain.Execution
	Replayed  bool
}

// StartFromWebhook encola una ejecución desde el webhook publicID (decisión
// D8). No hay actor: autentica el secreto. Orden de los chequeos:
//  1. public_id desconocido, endpoint deshabilitado o secreto incorrecto:
//     domain.ErrWebhookNotFound, sin distinguirlos.
//  2. Idempotency-Key ya usada en este webhook: la ejecución original, aunque
//     el body sea otro o el workflow se haya pausado después; así un emisor
//     que reintenta nunca recibe un error por algo que ya se aceptó.
//  3. Workflow no ACTIVE: domain.ErrWorkflowNotActive; versión publicada sin
//     trigger.webhook: ErrTriggerNotWebhook.
func (s *Service) StartFromWebhook(ctx context.Context, publicID, secret string, req WebhookRequest) (WebhookStart, error) {
	endpoint, err := s.authenticateWebhook(ctx, publicID, secret)
	if err != nil {
		return WebhookStart{}, err
	}
	key := req.IdempotencyKey
	if key != "" {
		if !validIdempotencyKey(key) {
			return WebhookStart{}, ErrInvalidIdempotencyKey
		}
		original, found, err := s.findByIdempotencyKey(ctx, endpoint.ID, key)
		if err != nil || found {
			return WebhookStart{Execution: original, Replayed: found}, err
		}
	}
	payload, err := json.Marshal(webhookRequest{
		Body:    req.Body,
		Query:   orEmpty(req.Query),
		Headers: orEmpty(req.Headers),
	})
	if err != nil {
		return WebhookStart{}, fmt.Errorf("encode webhook request: %w", err)
	}

	execution, err := s.startPublished(ctx, domain.NewExecution{
		WorkspaceID:       endpoint.WorkspaceID,
		WorkflowID:        endpoint.WorkflowID,
		WebhookEndpointID: endpoint.ID,
		TriggerType:       domain.TriggerWebhook,
		TriggerPayload:    payload,
		IdempotencyKey:    key,
	}, workflow.NodeTriggerWebhook, ErrTriggerNotWebhook)
	if errors.Is(err, domain.ErrDuplicateIdempotencyKey) {
		// Otro request con la misma clave ganó la carrera entre la búsqueda de
		// arriba y el INSERT: el índice único lo frenó y se devuelve el suyo.
		original, found, err := s.findByIdempotencyKey(ctx, endpoint.ID, key)
		if err == nil && !found {
			err = errors.New("duplicate idempotency key without an original execution")
		}
		return WebhookStart{Execution: original, Replayed: true}, err
	}
	if err != nil {
		return WebhookStart{}, err
	}
	return WebhookStart{Execution: execution}, nil
}

// authenticateWebhook busca el endpoint habilitado y verifica el secreto.
func (s *Service) authenticateWebhook(ctx context.Context, publicID, secret string) (domain.WebhookEndpoint, error) {
	endpoint, err := s.deps.Webhooks.FindEnabledByPublicID(ctx, publicID)
	if errors.Is(err, domain.ErrWebhookNotFound) {
		return domain.WebhookEndpoint{}, err
	}
	if err != nil {
		return domain.WebhookEndpoint{}, fmt.Errorf("find webhook: %w", err)
	}
	if !endpoint.VerifySecret(secret) {
		return domain.WebhookEndpoint{}, domain.ErrWebhookNotFound
	}
	return endpoint, nil
}

// findByIdempotencyKey busca la ejecución que ya usó la clave en el webhook.
func (s *Service) findByIdempotencyKey(ctx context.Context, endpointID, key string) (domain.Execution, bool, error) {
	e, err := s.deps.Executions.FindByIdempotencyKey(ctx, endpointID, key)
	if errors.Is(err, domain.ErrExecutionNotFound) {
		return domain.Execution{}, false, nil
	}
	if err != nil {
		return domain.Execution{}, false, fmt.Errorf("find execution by idempotency key: %w", err)
	}
	return e, true, nil
}

// validIdempotencyKey replica el CHECK de la columna (1..255 caracteres) y
// exige UTF-8 válido: un header puede traer bytes que PostgreSQL rechazaría
// como texto, y eso no debe terminar en un error interno.
func validIdempotencyKey(key string) bool {
	return utf8.ValidString(key) && utf8.RuneCountInString(key) <= maxIdempotencyKeyLength
}

// orEmpty hace que query y headers vacíos queden como {} y no como null:
// el workflow lee siempre un objeto.
func orEmpty(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}
