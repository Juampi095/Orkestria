package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Juampi095/Orkestria/backend/internal/domain/identity"
)

// MembershipRepository lee la pertenencia de usuarios a workspaces.
type MembershipRepository struct {
	pool *pgxpool.Pool
}

func NewMembershipRepository(pool *pgxpool.Pool) *MembershipRepository {
	return &MembershipRepository{pool: pool}
}

// Role devuelve el rol del usuario en el workspace, o identity.ErrNotMember si
// no es miembro o su cuenta está deshabilitada: un usuario deshabilitado no
// conserva permisos aunque siga figurando como miembro.
func (r *MembershipRepository) Role(ctx context.Context, workspaceID, userID string) (identity.Role, error) {
	var role identity.Role
	err := r.pool.QueryRow(ctx, `
		SELECT m.role FROM workspace_members m
		JOIN users u ON u.id = m.user_id
		WHERE m.workspace_id = $1 AND m.user_id = $2 AND u.disabled_at IS NULL`,
		workspaceID, userID,
	).Scan(&role)
	if isNotFound(err) {
		return "", identity.ErrNotMember
	}
	if err != nil {
		return "", fmt.Errorf("get membership role: %w", err)
	}
	return role, nil
}
