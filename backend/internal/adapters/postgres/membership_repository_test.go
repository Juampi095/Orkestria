package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/Juampi095/Orkestria/backend/internal/domain/identity"
)

func TestMembershipRepositoryRole(t *testing.T) {
	const (
		viewerID   = "00000000-0000-0000-0000-0000000000a2"
		disabledID = "00000000-0000-0000-0000-0000000000a3"
	)
	_, pool := newRepo(t) // usuario y dos workspaces, todavía sin miembros
	ctx := context.Background()
	for _, stmt := range []string{
		`INSERT INTO users (id, email, password_hash) VALUES ('` + viewerID + `', 'vic@example.com', 'x')`,
		`INSERT INTO users (id, email, password_hash, disabled_at) VALUES ('` + disabledID + `', 'dan@example.com', 'x', now())`,
		`INSERT INTO workspace_members (workspace_id, user_id, role) VALUES
			('` + workspaceID + `', '` + userID + `', 'owner'),
			('` + workspaceID + `', '` + viewerID + `', 'viewer'),
			('` + workspaceID + `', '` + disabledID + `', 'editor')`,
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	members := NewMembershipRepository(pool)

	tests := []struct {
		name, workspace, user string
		want                  identity.Role
		wantErr               error
	}{
		{name: "owner", workspace: workspaceID, user: userID, want: identity.RoleOwner},
		{name: "viewer", workspace: workspaceID, user: viewerID, want: identity.RoleViewer},
		{name: "disabled user loses access", workspace: workspaceID, user: disabledID, wantErr: identity.ErrNotMember},
		{name: "member of another workspace", workspace: otherWorkspaceID, user: userID, wantErr: identity.ErrNotMember},
		{name: "malformed id", workspace: "not-a-uuid", user: userID, wantErr: identity.ErrNotMember},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := members.Role(ctx, tt.workspace, tt.user)
			if !errors.Is(err, tt.wantErr) || got != tt.want {
				t.Errorf("Role = %q, %v; want %q, %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}
