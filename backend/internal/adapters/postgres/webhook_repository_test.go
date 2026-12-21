package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Juampi095/Orkestria/backend/internal/domain/execution"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
	"github.com/Juampi095/Orkestria/backend/internal/platform/ids"
)

func TestWebhookRepositoryRotate(t *testing.T) {
	workflows, pool := newRepo(t)
	repo := NewWebhookRepository(pool)
	ctx := context.Background()
	w, _ := createWorkflow(t, workflows, "Leads", publishableDefinition)

	first := execution.WebhookRotation{
		ID: ids.NewUUID(), WorkspaceID: workspaceID, WorkflowID: w.ID(),
		PublicID: ids.NewToken(16), SecretHash: execution.HashWebhookSecret("first"), Now: repoNow,
	}
	created, err := repo.Rotate(ctx, first)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.ID != first.ID || created.PublicID != first.PublicID || created.WorkflowID != w.ID() ||
		!created.Enabled || !created.CreatedAt.Equal(repoNow) || !created.UpdatedAt.Equal(repoNow) || created.SecretHash != nil {
		t.Fatalf("created = %+v", created)
	}

	// Una rotación posterior trae otro id y otro public_id: no tienen que pisar los guardados.
	later := repoNow.Add(time.Hour)
	rotated, err := repo.Rotate(ctx, execution.WebhookRotation{
		ID: ids.NewUUID(), WorkspaceID: workspaceID, WorkflowID: w.ID(),
		PublicID: ids.NewToken(16), SecretHash: execution.HashWebhookSecret("second"), Now: later,
	})
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if rotated.ID != first.ID || rotated.PublicID != first.PublicID ||
		!rotated.CreatedAt.Equal(repoNow) || !rotated.UpdatedAt.Equal(later) {
		t.Errorf("rotated = %+v, want the same endpoint with updated_at %v", rotated, later)
	}

	found, err := repo.FindEnabledByPublicID(ctx, first.PublicID)
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if found.VerifySecret("first") || !found.VerifySecret("second") {
		t.Error("after rotating, only the new secret must verify")
	}
	var rows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM workflow_webhook_endpoints`).Scan(&rows); err != nil || rows != 1 {
		t.Errorf("%d webhook rows (err %v), want 1", rows, err)
	}
}

func TestWebhookRepositoryRotateReenablesDisabledEndpoint(t *testing.T) {
	workflows, pool := newRepo(t)
	repo := NewWebhookRepository(pool)
	ctx := context.Background()
	w, _ := createWorkflow(t, workflows, "Leads", publishableDefinition)
	rot := execution.WebhookRotation{
		ID: ids.NewUUID(), WorkspaceID: workspaceID, WorkflowID: w.ID(),
		PublicID: ids.NewToken(16), SecretHash: execution.HashWebhookSecret("s"), Now: repoNow,
	}
	if _, err := repo.Rotate(ctx, rot); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE workflow_webhook_endpoints SET enabled = false`); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.FindEnabledByPublicID(ctx, rot.PublicID); !errors.Is(err, execution.ErrWebhookNotFound) {
		t.Fatalf("disabled endpoint: err = %v, want ErrWebhookNotFound", err)
	}
	got, err := repo.GetByWorkflow(ctx, workspaceID, w.ID())
	if err != nil || got.Enabled {
		t.Fatalf("metadata of a disabled endpoint = %+v, err %v", got, err)
	}

	if _, err := repo.Rotate(ctx, rot); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.FindEnabledByPublicID(ctx, rot.PublicID); err != nil {
		t.Errorf("rotating did not re-enable the endpoint: %v", err)
	}
}

func TestWebhookRepositoryTenantIsolation(t *testing.T) {
	workflows, pool := newRepo(t)
	repo := NewWebhookRepository(pool)
	ctx := context.Background()
	w, _ := createWorkflow(t, workflows, "Leads", publishableDefinition)
	rot := execution.WebhookRotation{
		ID: ids.NewUUID(), WorkspaceID: workspaceID, WorkflowID: w.ID(),
		PublicID: ids.NewToken(16), SecretHash: execution.HashWebhookSecret("mine"), Now: repoNow,
	}
	if _, err := repo.Rotate(ctx, rot); err != nil {
		t.Fatal(err)
	}

	t.Run("another workspace cannot rotate the webhook", func(t *testing.T) {
		foreign := rot
		foreign.WorkspaceID = otherWorkspaceID
		foreign.SecretHash = execution.HashWebhookSecret("theirs")
		if _, err := repo.Rotate(ctx, foreign); !errors.Is(err, workflow.ErrWorkflowNotFound) {
			t.Fatalf("err = %v, want ErrWorkflowNotFound", err)
		}
		found, err := repo.FindEnabledByPublicID(ctx, rot.PublicID)
		if err != nil || !found.VerifySecret("mine") {
			t.Errorf("the foreign rotation changed the secret (err %v)", err)
		}
	})
	t.Run("another workspace cannot create a webhook for the workflow", func(t *testing.T) {
		other, _ := createWorkflow(t, workflows, "Other", publishableDefinition)
		_, err := repo.Rotate(ctx, execution.WebhookRotation{
			ID: ids.NewUUID(), WorkspaceID: otherWorkspaceID, WorkflowID: other.ID(),
			PublicID: ids.NewToken(16), SecretHash: execution.HashWebhookSecret("x"), Now: repoNow,
		})
		if err == nil {
			t.Fatal("created a webhook in a workspace that does not own the workflow")
		}
	})
	t.Run("another workspace cannot read the webhook", func(t *testing.T) {
		if _, err := repo.GetByWorkflow(ctx, otherWorkspaceID, w.ID()); !errors.Is(err, execution.ErrWebhookNotFound) {
			t.Errorf("err = %v, want ErrWebhookNotFound", err)
		}
	})
	t.Run("lookups of unknown values", func(t *testing.T) {
		if _, err := repo.GetByWorkflow(ctx, workspaceID, ids.NewUUID()); !errors.Is(err, execution.ErrWebhookNotFound) {
			t.Errorf("unknown workflow: err = %v", err)
		}
		if _, err := repo.GetByWorkflow(ctx, workspaceID, "not-a-uuid"); !errors.Is(err, execution.ErrWebhookNotFound) {
			t.Errorf("malformed workflow id: err = %v", err)
		}
		if _, err := repo.FindEnabledByPublicID(ctx, "AAAAAAAAAAAAAAAAAAAAAA"); !errors.Is(err, execution.ErrWebhookNotFound) {
			t.Errorf("unknown public id: err = %v", err)
		}
	})
}
