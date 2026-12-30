package execution

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	domain "github.com/Juampi095/Orkestria/backend/internal/domain/execution"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

const classifyInput = `{"provider": "fake", "model": "fake-1", "input": "  Ana@Example.COM "}`

func TestRunClassify(t *testing.T) {
	f := newEngineFixture(t, "ai", 1)
	f.ai.raw = `{"category": "sales", "confidence": 0.75, "rationale": "asks for a price"}`
	if err := f.process(t); err != nil {
		t.Fatalf("ProcessNext: %v", err)
	}

	want := workflow.ClassifyTask{Input: "  Ana@Example.COM ", Categories: []string{"sales", "support"}}
	if !reflect.DeepEqual(f.ai.classify, want) {
		t.Errorf("task = %+v, want %+v", f.ai.classify, want)
	}
	if remaining := time.Until(f.ai.deadline); remaining <= 0 || remaining > AITimeout {
		t.Errorf("call deadline in %s, want within %s", remaining, AITimeout)
	}
	done := f.completion(t)
	assertJSON(t, "input", done.Input, classifyInput)
	assertJSON(t, "output", done.Output, `{"category": "sales", "confidence": 0.75, "rationale": "asks for a price"}`)
}

func TestRunExtract(t *testing.T) {
	f := newEngineFixture(t, "extract", 1)
	f.ai.raw = `{"email": "ana@example.com", "budget": 12345678901234567890, "phone": null}`
	if err := f.process(t); err != nil {
		t.Fatalf("ProcessNext: %v", err)
	}
	if f.ai.extract.Input != `{"email":"  Ana@Example.COM "}` || len(f.ai.extract.Fields) != 3 {
		t.Errorf("task = %+v, want the payload as JSON and 3 fields", f.ai.extract)
	}
	done := f.completion(t)
	assertJSON(t, "output", done.Output,
		`{"data": {"email": "ana@example.com", "budget": 12345678901234567890, "phone": null}, "missing_fields": ["phone"]}`)
	if !strings.Contains(string(done.Output), "12345678901234567890") {
		t.Errorf("output = %s, want the number with every digit", done.Output)
	}
}

func TestRunAIRejectsInvalidOutput(t *testing.T) {
	for _, raw := range []string{``, `not json`, `{"category": "sales"`, `["sales"]`,
		`{"category": "billing", "confidence": 0.9, "rationale": "x"}`} {
		t.Run(raw, func(t *testing.T) {
			f := newEngineFixture(t, "ai", 1)
			f.ai.raw = raw
			if err := f.process(t); err != nil {
				t.Fatalf("ProcessNext: %v", err)
			}
			got := f.failure(t)
			if got.Error.Kind != domain.ErrorPermanent || got.Error.Code != CodeAIInvalidOutput || got.RetryAt != nil {
				t.Errorf("failure = %+v, want permanent %s without a retry", got.Error, CodeAIInvalidOutput)
			}
			assertJSON(t, "input", got.Input, classifyInput)
		})
	}
}

func TestRunAIClassifiesProviderErrors(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode string
		wantKind domain.ErrorKind
	}{
		{"timeout", fmt.Errorf("call model: %w", context.DeadlineExceeded), CodeAITimeout, domain.ErrorRetryable},
		{"rate limit", fmt.Errorf("status 429: %w", ErrAIRateLimited), CodeAIRateLimited, domain.ErrorRetryable},
		{"rejected", fmt.Errorf("status 403: %w", ErrAIRejected), CodeAIRejected, domain.ErrorPermanent},
		{"unusable answer", fmt.Errorf("cut: %w", ErrAIInvalidAnswer), CodeAIInvalidOutput, domain.ErrorPermanent},
		{"anything else", errBoom, CodeAIUnavailable, domain.ErrorRetryable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newEngineFixture(t, "ai", 1)
			f.ai.err = tt.err
			var logs bytes.Buffer
			f.engine.deps.Logger = slog.New(slog.NewTextHandler(&logs, nil))
			if err := f.process(t); err != nil {
				t.Fatalf("ProcessNext: %v", err)
			}
			got := f.failure(t)
			if got.Error.Code != tt.wantCode || got.Error.Kind != tt.wantKind {
				t.Errorf("error = %+v, want %s %s", got.Error, tt.wantKind, tt.wantCode)
			}
			if retried := got.RetryAt != nil; retried != (tt.wantKind == domain.ErrorRetryable) {
				t.Errorf("retried = %t for a %s error", retried, tt.wantKind)
			}
			// La causa es para el operador: va al log y no al historial.
			if strings.Contains(got.Error.Message, tt.err.Error()) || !strings.Contains(logs.String(), tt.err.Error()) {
				t.Errorf("message %q, logs %q; want the cause only in the logs", got.Error.Message, logs.String())
			}
			if strings.Contains(logs.String(), "Example.COM") {
				t.Errorf("logs contain the node input: %s", logs.String())
			}
		})
	}
}

func TestRunAIWithoutInputDoesNotCallTheModel(t *testing.T) {
	f := newEngineFixture(t, "ai", 1)
	f.queue.outputs["start"] = []byte(`{"payload": {}}`)
	if err := f.process(t); err != nil {
		t.Fatalf("ProcessNext: %v", err)
	}
	if got := f.failure(t); got.Error.Code != workflow.EvalCodeEmptyInput || got.Error.Kind != domain.ErrorPermanent {
		t.Errorf("error = %+v, want permanent %s", got.Error, workflow.EvalCodeEmptyInput)
	}
	if f.ai.calls != 0 {
		t.Errorf("the model was called %d times, want none", f.ai.calls)
	}
}

func TestRunAIIsCutWhenTheExecutionIsCancelled(t *testing.T) {
	for _, nodeID := range []string{"ai", "extract"} {
		t.Run(nodeID, func(t *testing.T) {
			f := newEngineFixture(t, nodeID, 1)
			f.queue.status = func(int) (domain.Status, error) { return domain.StatusCancelRequested, nil }
			var cause error
			block := blockUntilCancelled(&cause)
			f.ai.do = func(ctx context.Context) error {
				_, err := block(ctx)
				return err
			}
			if err := f.process(t); err != nil {
				t.Fatalf("ProcessNext: %v", err)
			}
			if !errors.Is(cause, errCancelRequested) {
				t.Errorf("call cut by %v, want the cancellation", cause)
			}
			if len(f.queue.cancelled) != 1 || len(f.queue.completions)+len(f.queue.failures) != 0 {
				t.Errorf("cancelled %d, completions %d, failures %d; want only the cancellation",
					len(f.queue.cancelled), len(f.queue.completions), len(f.queue.failures))
			}
		})
	}
}

// El corte del contexto del nodo no es un timeout del proveedor, aunque el
// error sea el mismo: no puede quedar como ai_timeout.
func TestRunAIInterruptedIsNotANodeFailure(t *testing.T) {
	f := newEngineFixture(t, "ai", 1)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	f.ai.do = func(ctx context.Context) error { return ctx.Err() }
	def := f.versions.versions[versionID].Definition()
	node, _ := def.Node("ai")
	_, err := f.engine.runNode(ctx, *f.queue.claim, node)
	var nodeErr *domain.NodeError
	if err == nil || errors.As(err, &nodeErr) {
		t.Errorf("err = %v, want an interruption, not a node error", err)
	}
}

func TestRunNodeWithoutRunner(t *testing.T) {
	f := newEngineFixture(t, "ai", 1)
	_, err := f.engine.runNode(context.Background(), *f.queue.claim, workflow.Node{ID: "n", Type: "future.node"})
	var nodeErr *domain.NodeError
	if !errors.As(err, &nodeErr) || nodeErr.Code != CodeUnsupportedNode || nodeErr.Kind != domain.ErrorPermanent {
		t.Errorf("err = %v, want permanent %s", err, CodeUnsupportedNode)
	}
}

func TestAITimeoutFitsInTheNodeDeadline(t *testing.T) {
	if AITimeout >= MaxNodeDuration {
		t.Errorf("AITimeout %s must be shorter than MaxNodeDuration %s", AITimeout, MaxNodeDuration)
	}
}
