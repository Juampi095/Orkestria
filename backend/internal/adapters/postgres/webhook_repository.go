package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Juampi095/Orkestria/backend/internal/domain/execution"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

// WebhookRepository persiste los webhooks de los workflows (uno por workflow,
// decisión D7). Solo guarda el SHA-256 del secreto, nunca el secreto.
type WebhookRepository struct {
	pool *pgxpool.Pool
}

func NewWebhookRepository(pool *pgxpool.Pool) *WebhookRepository {
	return &WebhookRepository{pool: pool}
}

// webhookMetadataColumns son las columnas que se devuelven fuera de la
// verificación de un request: sin secret_hash.
const webhookMetadataColumns = `id, workspace_id, workflow_id, public_id, enabled, created_at, updated_at`

// Rotate crea el webhook del workflow o, si ya tiene uno, le reemplaza el
// secreto y lo vuelve a habilitar, en una sola sentencia: dos rotaciones a la
// vez no pueden crear dos filas, y gana la última. Al rotar se conservan id,
// public_id y created_at, así que la URL y las Idempotency-Key anteriores
// siguen valiendo. Un workflow de otro workspace devuelve
// workflow.ErrWorkflowNotFound.
func (r *WebhookRepository) Rotate(ctx context.Context, rot execution.WebhookRotation) (execution.WebhookEndpoint, error) {
	e, err := scanWebhook(r.pool.QueryRow(ctx, `
		INSERT INTO workflow_webhook_endpoints (id, workspace_id, workflow_id, public_id, secret_hash, enabled, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, true, $6, $6)
		ON CONFLICT (workflow_id) DO UPDATE
			SET secret_hash = EXCLUDED.secret_hash, enabled = true, updated_at = EXCLUDED.updated_at
			-- Sin este filtro, un workspace ajeno podría rotar el webhook de
			-- un workflow que no es suyo: el conflicto es solo por workflow_id.
			WHERE workflow_webhook_endpoints.workspace_id = EXCLUDED.workspace_id
		RETURNING `+webhookMetadataColumns,
		rot.ID, rot.WorkspaceID, rot.WorkflowID, rot.PublicID, rot.SecretHash, rot.Now))
	if isNotFound(err) {
		return execution.WebhookEndpoint{}, workflow.ErrWorkflowNotFound
	}
	if err != nil {
		return execution.WebhookEndpoint{}, fmt.Errorf("rotate webhook: %w", err)
	}
	return e, nil
}

// GetByWorkflow devuelve la metadata del webhook de un workflow, sin el hash
// del secreto. Sin webhook (o de otro workspace) devuelve
// execution.ErrWebhookNotFound.
func (r *WebhookRepository) GetByWorkflow(ctx context.Context, workspaceID, workflowID string) (execution.WebhookEndpoint, error) {
	e, err := scanWebhook(r.pool.QueryRow(ctx,
		`SELECT `+webhookMetadataColumns+` FROM workflow_webhook_endpoints WHERE workspace_id = $1 AND workflow_id = $2`,
		workspaceID, workflowID))
	if isNotFound(err) {
		return execution.WebhookEndpoint{}, execution.ErrWebhookNotFound
	}
	if err != nil {
		return execution.WebhookEndpoint{}, fmt.Errorf("get webhook: %w", err)
	}
	return e, nil
}

// FindEnabledByPublicID devuelve el webhook habilitado con ese public_id,
// con el hash del secreto para verificar el request. Uno deshabilitado
// devuelve execution.ErrWebhookNotFound, igual que uno inexistente.
func (r *WebhookRepository) FindEnabledByPublicID(ctx context.Context, publicID string) (execution.WebhookEndpoint, error) {
	var e execution.WebhookEndpoint
	err := r.pool.QueryRow(ctx, `
		SELECT `+webhookMetadataColumns+`, secret_hash
		FROM workflow_webhook_endpoints WHERE public_id = $1 AND enabled`, publicID).
		Scan(&e.ID, &e.WorkspaceID, &e.WorkflowID, &e.PublicID, &e.Enabled, &e.CreatedAt, &e.UpdatedAt, &e.SecretHash)
	if isNotFound(err) {
		return execution.WebhookEndpoint{}, execution.ErrWebhookNotFound
	}
	if err != nil {
		return execution.WebhookEndpoint{}, fmt.Errorf("find webhook: %w", err)
	}
	return e, nil
}

func scanWebhook(row pgx.Row) (execution.WebhookEndpoint, error) {
	var e execution.WebhookEndpoint
	err := row.Scan(&e.ID, &e.WorkspaceID, &e.WorkflowID, &e.PublicID, &e.Enabled, &e.CreatedAt, &e.UpdatedAt)
	return e, err
}
