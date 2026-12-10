package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Juampi095/Orkestria/backend/internal/domain/identity"
)

// UserRepository lee cuentas de usuario y sus membresías.
type UserRepository struct {
	pool *pgxpool.Pool
}

func NewUserRepository(pool *pgxpool.Pool) *UserRepository {
	return &UserRepository{pool: pool}
}

const selectUser = `SELECT id, email, password_hash, disabled_at IS NOT NULL FROM users`

// UserByEmail espera el email ya normalizado (identity.NormalizeEmail).
func (r *UserRepository) UserByEmail(ctx context.Context, email string) (identity.User, error) {
	return r.getUser(ctx, selectUser+` WHERE email = $1`, email)
}

func (r *UserRepository) UserByID(ctx context.Context, id string) (identity.User, error) {
	return r.getUser(ctx, selectUser+` WHERE id = $1`, id)
}

func (r *UserRepository) getUser(ctx context.Context, query, arg string) (identity.User, error) {
	var u identity.User
	err := r.pool.QueryRow(ctx, query, arg).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Disabled)
	if isNotFound(err) {
		return identity.User{}, identity.ErrUserNotFound
	}
	if err != nil {
		return identity.User{}, fmt.Errorf("get user: %w", err)
	}
	return u, nil
}

// CreateOwner crea el usuario (habilitado), el workspace y la membresía owner
// en una sola transacción: si algo falla no queda un usuario sin workspace.
func (r *UserRepository) CreateOwner(ctx context.Context, user identity.User, workspace identity.Workspace) error {
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO users (id, email, password_hash) VALUES ($1, $2, $3)`,
			user.ID, user.Email, user.PasswordHash); err != nil {
			if isUniqueViolation(err, "users_email_key") {
				return identity.ErrEmailTaken
			}
			return fmt.Errorf("insert user: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, $2)`,
			workspace.ID, workspace.Name); err != nil {
			return fmt.Errorf("insert workspace: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, $3)`,
			workspace.ID, user.ID, identity.RoleOwner); err != nil {
			return fmt.Errorf("insert membership: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("create owner: %w", err)
	}
	return nil
}

// Memberships lista los workspaces del usuario, ordenados por nombre para
// que el selector del frontend sea estable.
func (r *UserRepository) Memberships(ctx context.Context, userID string) ([]identity.Membership, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT w.id, w.name, m.role FROM workspace_members m
		JOIN workspaces w ON w.id = m.workspace_id
		WHERE m.user_id = $1
		ORDER BY w.name, w.id`, userID)
	if err != nil {
		return nil, fmt.Errorf("list memberships: %w", err)
	}
	memberships, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (identity.Membership, error) {
		var m identity.Membership
		err := row.Scan(&m.WorkspaceID, &m.WorkspaceName, &m.Role)
		return m, err
	})
	if err != nil {
		return nil, fmt.Errorf("list memberships: %w", err)
	}
	return memberships, nil
}
