package postgres

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Juampi095/Orkestria/backend/internal/domain/identity"
)

func TestUserRepository(t *testing.T) {
	const disabledID = "00000000-0000-0000-0000-0000000000a3"
	_, pool := newRepo(t) // ana (userID) y los workspaces Acme y Globex
	ctx := context.Background()
	for _, stmt := range []string{
		`INSERT INTO users (id, email, password_hash, disabled_at) VALUES ('` + disabledID + `', 'dan@example.com', 'h', now())`,
		// Globex primero a propósito: el resultado debe venir ordenado por nombre.
		`INSERT INTO workspace_members (workspace_id, user_id, role) VALUES
			('` + otherWorkspaceID + `', '` + userID + `', 'viewer'),
			('` + workspaceID + `', '` + userID + `', 'owner')`,
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	users := NewUserRepository(pool)
	ana := identity.User{ID: userID, Email: "ana@example.com", PasswordHash: "x"}

	t.Run("by email and id", func(t *testing.T) {
		for _, get := range []func() (identity.User, error){
			func() (identity.User, error) { return users.UserByEmail(ctx, "ana@example.com") },
			func() (identity.User, error) { return users.UserByID(ctx, userID) },
		} {
			if got, err := get(); err != nil || got != ana {
				t.Errorf("got %+v, %v; want %+v", got, err, ana)
			}
		}
	})

	t.Run("disabled flag", func(t *testing.T) {
		got, err := users.UserByID(ctx, disabledID)
		if err != nil || !got.Disabled {
			t.Errorf("got %+v, %v; want disabled user", got, err)
		}
	})

	t.Run("not found", func(t *testing.T) {
		for name, get := range map[string]func() (identity.User, error){
			"unknown email": func() (identity.User, error) { return users.UserByEmail(ctx, "who@example.com") },
			"unknown id":    func() (identity.User, error) { return users.UserByID(ctx, "00000000-0000-0000-0000-0000000000ff") },
			"malformed id":  func() (identity.User, error) { return users.UserByID(ctx, "not-a-uuid") },
		} {
			if _, err := get(); !errors.Is(err, identity.ErrUserNotFound) {
				t.Errorf("%s: error = %v, want ErrUserNotFound", name, err)
			}
		}
	})

	t.Run("memberships ordered by workspace name", func(t *testing.T) {
		got, err := users.Memberships(ctx, userID)
		if err != nil {
			t.Fatalf("Memberships: %v", err)
		}
		want := []identity.Membership{
			{WorkspaceID: workspaceID, WorkspaceName: "Acme", Role: identity.RoleOwner},
			{WorkspaceID: otherWorkspaceID, WorkspaceName: "Globex", Role: identity.RoleViewer},
		}
		if !slices.Equal(got, want) {
			t.Errorf("Memberships = %+v, want %+v", got, want)
		}
	})

	t.Run("no memberships", func(t *testing.T) {
		got, err := users.Memberships(ctx, disabledID)
		if err != nil || len(got) != 0 {
			t.Errorf("Memberships = %+v, %v; want empty", got, err)
		}
	})
}
