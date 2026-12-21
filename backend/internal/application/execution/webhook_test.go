package execution

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	domain "github.com/Juampi095/Orkestria/backend/internal/domain/execution"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

func TestRotateWebhookCreatesEndpoint(t *testing.T) {
	for _, status := range []workflow.Status{workflow.StatusDraft, workflow.StatusActive, workflow.StatusPaused} {
		t.Run(string(status), func(t *testing.T) {
			f := newServiceFixture(t, status, webhookDefinition)
			f.webhooks.endpoint = nil
			got, err := f.svc.RotateWebhook(context.Background(), actorFor("editor"), workflowID)
			if err != nil {
				t.Fatalf("RotateWebhook: %v", err)
			}
			want := domain.WebhookRotation{
				ID: "exec-new", WorkspaceID: workspaceID, WorkflowID: workflowID,
				PublicID: "token-16", SecretHash: domain.HashWebhookSecret("token-32"), Now: t0,
			}
			if len(f.webhooks.rotations) != 1 || !reflect.DeepEqual(f.webhooks.rotations[0], want) {
				t.Fatalf("rotations = %+v\nwant %+v", f.webhooks.rotations, want)
			}
			if got.Secret != "token-32" || got.Endpoint.PublicID != "token-16" || got.Endpoint.SecretHash != nil {
				t.Errorf("credentials = %+v", got)
			}
		})
	}
}

func TestRotateWebhookReplacesOnlyTheSecret(t *testing.T) {
	f := newServiceFixture(t, workflow.StatusActive, webhookDefinition)
	got, err := f.svc.RotateWebhook(context.Background(), actorFor("owner"), workflowID)
	if err != nil {
		t.Fatalf("RotateWebhook: %v", err)
	}
	if got.Endpoint.ID != endpointID || got.Endpoint.PublicID != publicID {
		t.Errorf("rotation changed the endpoint identity: %+v", got.Endpoint)
	}
	if f.webhooks.endpoint.VerifySecret(webhookSecret) {
		t.Error("the previous secret still verifies")
	}
	if !f.webhooks.endpoint.VerifySecret(got.Secret) {
		t.Error("the new secret does not verify")
	}
}

func TestRotateWebhookRejections(t *testing.T) {
	tests := []struct {
		name       string
		status     workflow.Status
		workflowID string
		storeErr   error
		want       error
	}{
		{"archived", workflow.StatusArchived, workflowID, nil, workflow.ErrWorkflowArchived},
		{"unknown workflow", workflow.StatusActive, "wf-other", nil, workflow.ErrWorkflowNotFound},
		{"store fails", workflow.StatusActive, workflowID, errBoom, errBoom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newServiceFixture(t, tt.status, webhookDefinition)
			f.webhooks.err = tt.storeErr
			got, err := f.svc.RotateWebhook(context.Background(), actorFor("owner"), tt.workflowID)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if got.Secret != "" || len(f.webhooks.rotations) != 0 {
				t.Errorf("a secret leaked or was stored: %+v, %d rotations", got, len(f.webhooks.rotations))
			}
		})
	}
}

func TestGetWebhook(t *testing.T) {
	f := newServiceFixture(t, workflow.StatusActive, webhookDefinition)
	got, err := f.svc.GetWebhook(context.Background(), actorFor("editor"), workflowID)
	if err != nil {
		t.Fatalf("GetWebhook: %v", err)
	}
	if got.ID != endpointID || got.PublicID != publicID || !got.Enabled || got.SecretHash != nil {
		t.Errorf("webhook = %+v", got)
	}

	t.Run("workflow without webhook", func(t *testing.T) {
		f := newServiceFixture(t, workflow.StatusActive, webhookDefinition)
		f.webhooks.endpoint = nil
		if _, err := f.svc.GetWebhook(context.Background(), actorFor("editor"), workflowID); !errors.Is(err, domain.ErrWebhookNotFound) {
			t.Errorf("err = %v, want ErrWebhookNotFound", err)
		}
	})
	t.Run("unknown workflow", func(t *testing.T) {
		f := newServiceFixture(t, workflow.StatusActive, webhookDefinition)
		if _, err := f.svc.GetWebhook(context.Background(), actorFor("editor"), "wf-other"); !errors.Is(err, workflow.ErrWorkflowNotFound) {
			t.Errorf("err = %v, want ErrWorkflowNotFound", err)
		}
		if f.webhooks.calls != 0 {
			t.Errorf("the webhook store was read for an unknown workflow")
		}
	})
}

func TestStartFromWebhook(t *testing.T) {
	tests := []struct {
		name        string
		req         WebhookRequest
		wantPayload string
	}{
		{
			name: "full request",
			req: WebhookRequest{
				Body:           json.RawMessage(`{"id": 7}`),
				Query:          map[string]string{"src": "ads"},
				Headers:        map[string]string{"user-agent": "curl"},
				IdempotencyKey: "order-42",
			},
			wantPayload: `{"body":{"id":7},"query":{"src":"ads"},"headers":{"user-agent":"curl"}}`,
		},
		{
			name:        "no body, query, headers nor key",
			req:         WebhookRequest{},
			wantPayload: `{"body":null,"query":{},"headers":{}}`,
		},
		{
			name:        "key of 255 characters",
			req:         WebhookRequest{Body: json.RawMessage(`[]`), IdempotencyKey: strings.Repeat("ñ", 255)},
			wantPayload: `{"body":[],"query":{},"headers":{}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newServiceFixture(t, workflow.StatusActive, webhookDefinition)
			got, err := f.svc.StartFromWebhook(context.Background(), publicID, webhookSecret, tt.req)
			if err != nil {
				t.Fatalf("StartFromWebhook: %v", err)
			}
			want := domain.NewExecution{
				ID: "exec-new", WorkspaceID: workspaceID, WorkflowID: workflowID, WorkflowVersionID: versionID,
				WebhookEndpointID: endpointID, TriggerType: domain.TriggerWebhook, TriggerPayload: json.RawMessage(tt.wantPayload),
				IdempotencyKey: tt.req.IdempotencyKey, TriggerNodeID: "hook", TriggerNodeType: "trigger.webhook", Now: t0,
			}
			if len(f.executions.created) != 1 || !reflect.DeepEqual(f.executions.created[0], want) {
				t.Fatalf("created = %+v\nwant %+v", f.executions.created, want)
			}
			e := got.Execution
			if got.Replayed || e.ID != "exec-new" || e.Status != domain.StatusQueued || e.WebhookEndpointID != endpointID ||
				e.IdempotencyKey != tt.req.IdempotencyKey || e.TriggerType != domain.TriggerWebhook {
				t.Errorf("returned %+v", got)
			}
		})
	}
}

// TestStartFromWebhookAuthentication: sin el secreto correcto la respuesta
// es siempre la misma, exista o no el endpoint, y no se toca nada más.
func TestStartFromWebhookAuthentication(t *testing.T) {
	tests := []struct {
		name     string
		publicID string
		secret   string
		disabled bool
	}{
		{"unknown public id", "public-x", webhookSecret, false},
		{"wrong secret", publicID, "s3cres", false},
		{"empty secret", publicID, "", false},
		{"disabled endpoint", publicID, webhookSecret, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newServiceFixture(t, workflow.StatusActive, webhookDefinition)
			f.webhooks.endpoint.Enabled = !tt.disabled
			_, err := f.svc.StartFromWebhook(context.Background(), tt.publicID, tt.secret, WebhookRequest{IdempotencyKey: "k"})
			if !errors.Is(err, domain.ErrWebhookNotFound) {
				t.Fatalf("err = %v, want ErrWebhookNotFound", err)
			}
			if f.executions.calls+f.workflows.calls != 0 {
				t.Errorf("an unauthenticated request touched the stores (%d executions, %d workflows)",
					f.executions.calls, f.workflows.calls)
			}
		})
	}

	t.Run("store fails", func(t *testing.T) {
		f := newServiceFixture(t, workflow.StatusActive, webhookDefinition)
		f.webhooks.err = errBoom
		_, err := f.svc.StartFromWebhook(context.Background(), publicID, webhookSecret, WebhookRequest{})
		if !errors.Is(err, errBoom) || errors.Is(err, domain.ErrWebhookNotFound) {
			t.Fatalf("err = %v, want wrapped %v (not a 404)", err, errBoom)
		}
	})
}

func TestStartFromWebhookRejections(t *testing.T) {
	tests := []struct {
		name       string
		status     workflow.Status
		definition string
		key        string
		createErr  error
		want       error
	}{
		{"draft", workflow.StatusDraft, webhookDefinition, "", nil, domain.ErrWorkflowNotActive},
		{"paused", workflow.StatusPaused, webhookDefinition, "", nil, domain.ErrWorkflowNotActive},
		{"archived", workflow.StatusArchived, webhookDefinition, "", nil, domain.ErrWorkflowNotActive},
		{"paused before the insert", workflow.StatusActive, webhookDefinition, "", domain.ErrWorkflowNotActive, domain.ErrWorkflowNotActive},
		{"manual trigger", workflow.StatusActive, manualDefinition, "", nil, ErrTriggerNotWebhook},
		{"key too long", workflow.StatusActive, webhookDefinition, strings.Repeat("k", 256), nil, ErrInvalidIdempotencyKey},
		{"key not UTF-8", workflow.StatusActive, webhookDefinition, "order-\xff", nil, ErrInvalidIdempotencyKey},
		{"store fails", workflow.StatusActive, webhookDefinition, "", errBoom, errBoom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newServiceFixture(t, tt.status, tt.definition)
			f.executions.createErr = tt.createErr
			got, err := f.svc.StartFromWebhook(context.Background(), publicID, webhookSecret, WebhookRequest{IdempotencyKey: tt.key})
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if len(f.executions.created) != 0 || got.Execution.ID != "" {
				t.Errorf("an execution was created or returned: %+v, %+v", f.executions.created, got)
			}
		})
	}
}

func TestStartFromWebhookIdempotency(t *testing.T) {
	original := domain.Execution{ID: "exec-original", WebhookEndpointID: endpointID, IdempotencyKey: "order-42", Status: domain.StatusSucceeded}
	req := WebhookRequest{Body: json.RawMessage(`{"other": true}`), IdempotencyKey: "order-42"}

	t.Run("repeated key returns the original even if the workflow was paused", func(t *testing.T) {
		f := newServiceFixture(t, workflow.StatusPaused, webhookDefinition)
		f.executions.byKey = map[string]domain.Execution{endpointID + "/order-42": original}
		got, err := f.svc.StartFromWebhook(context.Background(), publicID, webhookSecret, req)
		if err != nil {
			t.Fatalf("StartFromWebhook: %v", err)
		}
		if !got.Replayed || got.Execution.ID != original.ID {
			t.Errorf("got %+v, want the original replayed", got)
		}
		if len(f.executions.created) != 0 || f.workflows.calls != 0 {
			t.Errorf("a replay created an execution or read the workflow")
		}
	})

	t.Run("same key on another endpoint is a new execution", func(t *testing.T) {
		f := newServiceFixture(t, workflow.StatusActive, webhookDefinition)
		f.executions.byKey = map[string]domain.Execution{"hook-other/order-42": original}
		got, err := f.svc.StartFromWebhook(context.Background(), publicID, webhookSecret, req)
		if err != nil || got.Replayed || got.Execution.ID != "exec-new" {
			t.Fatalf("got %+v, err %v; want a new execution", got, err)
		}
	})

	t.Run("concurrent request with the same key wins the insert", func(t *testing.T) {
		f := newServiceFixture(t, workflow.StatusActive, webhookDefinition)
		f.executions.beforeCreate = func() {
			f.executions.byKey = map[string]domain.Execution{endpointID + "/order-42": original}
			f.executions.createErr = domain.ErrDuplicateIdempotencyKey
		}
		got, err := f.svc.StartFromWebhook(context.Background(), publicID, webhookSecret, req)
		if err != nil {
			t.Fatalf("StartFromWebhook: %v", err)
		}
		if !got.Replayed || got.Execution.ID != original.ID {
			t.Errorf("got %+v, want the original replayed", got)
		}
	})

	t.Run("duplicate without an original is an error", func(t *testing.T) {
		f := newServiceFixture(t, workflow.StatusActive, webhookDefinition)
		f.executions.createErr = domain.ErrDuplicateIdempotencyKey
		got, err := f.svc.StartFromWebhook(context.Background(), publicID, webhookSecret, req)
		if err == nil || got.Execution.ID != "" {
			t.Fatalf("got %+v, err %v; want an error", got, err)
		}
	})

	t.Run("lookup fails", func(t *testing.T) {
		f := newServiceFixture(t, workflow.StatusActive, webhookDefinition)
		f.executions.findErr = errBoom
		_, err := f.svc.StartFromWebhook(context.Background(), publicID, webhookSecret, req)
		if !errors.Is(err, errBoom) {
			t.Fatalf("err = %v, want wrapped %v", err, errBoom)
		}
		if len(f.executions.created) != 0 {
			t.Errorf("an execution was created after a failed lookup")
		}
	})
}

func TestStartFromWebhookInvalidBody(t *testing.T) {
	f := newServiceFixture(t, workflow.StatusActive, webhookDefinition)
	_, err := f.svc.StartFromWebhook(context.Background(), publicID, webhookSecret, WebhookRequest{Body: json.RawMessage(`{`)})
	if err == nil || len(f.executions.created) != 0 {
		t.Fatalf("err = %v, created %d; want an error and nothing created", err, len(f.executions.created))
	}
}
