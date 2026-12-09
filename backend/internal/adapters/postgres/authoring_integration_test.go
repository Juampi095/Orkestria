package postgres

import (
	"context"
	"testing"

	"github.com/Juampi095/Orkestria/backend/internal/application/authoring"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
	"github.com/Juampi095/Orkestria/backend/internal/platform/ids"
)

// TestAuthoringServiceWithPostgres conecta los casos de uso con los
// repositorios reales, como lo hará el wiring de M1.5, y recorre el flujo
// completo de autoría. Lo que se lee de la base debe coincidir exactamente con
// lo que devolvió el servicio (incluidos los timestamps, gracias a SystemNow).
func TestAuthoringServiceWithPostgres(t *testing.T) {
	repo, pool := newRepo(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO workspace_members (workspace_id, user_id, role)
		VALUES ('`+workspaceID+`', '`+userID+`', 'editor')`); err != nil {
		t.Fatalf("seed membership: %v", err)
	}
	svc := authoring.NewService(authoring.Dependencies{
		Store:   repo,
		Members: NewMembershipRepository(pool),
		Limits:  workflow.DefaultLimits(),
		NewID:   ids.NewUUID,
		Now:     authoring.SystemNow,
	})
	actor := authoring.Actor{UserID: userID, WorkspaceID: workspaceID}

	created, v1, err := svc.CreateWorkflow(ctx, actor, authoring.CreateWorkflowInput{
		Name: "Lead routing", Definition: []byte(publishableDefinition),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	v2, err := svc.SaveVersion(ctx, actor, created.ID(), []byte(draftDefinition))
	if err != nil {
		t.Fatalf("save version: %v", err)
	}
	published, err := svc.Publish(ctx, actor, created.ID(), v1.ID())
	if err != nil {
		t.Fatalf("publish: %v", err)
	}

	details, err := svc.GetWorkflow(ctx, actor, created.ID())
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	assertSameWorkflow(t, details.Workflow, published)
	if details.Workflow.Status() != workflow.StatusActive {
		t.Errorf("status = %s, want ACTIVE", details.Workflow.Status())
	}
	if details.Latest.ID() != v2.ID() || details.Latest.Number() != 2 {
		t.Errorf("latest = %s #%d, want %s #2", details.Latest.ID(), details.Latest.Number(), v2.ID())
	}
	if details.Published == nil || details.Published.ID() != v1.ID() {
		t.Fatalf("published = %v, want %s", details.Published, v1.ID())
	}
	assertSameDefinition(t, details.Published.Definition(), v1.Definition())
}
