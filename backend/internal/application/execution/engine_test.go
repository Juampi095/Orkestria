package execution

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	domain "github.com/Juampi095/Orkestria/backend/internal/domain/execution"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

// engineDefinition reúne todos los casos del motor. El motor no valida el
// grafo (eso pasó al publicar), así que hay nodos sueltos para cada escenario.
//
//	start -> shape -> check -(true)-> tag     (false: sin edge, la rama termina)
//	hook, lonely, broken, los ai.* y los action.http: nodos sueltos
const engineDefinition = `{
  "schema_version": "1.0",
  "nodes": [
    {"id": "start", "type": "trigger.manual"},
    {"id": "shape", "type": "data.transform", "config": {"fields": {
      "email": {"kind": "operation", "name": "lowercase", "args": [
        {"kind": "operation", "name": "trim", "args": [{"kind": "reference", "node_id": "start", "path": "/payload/email"}]}]},
      "source": {"kind": "reference", "node_id": "start", "path": "/trigger_type"}
    }}},
    {"id": "check", "type": "logic.condition", "config": {
      "left": {"kind": "reference", "node_id": "shape", "path": "/email"},
      "operator": "contains",
      "right": {"kind": "literal", "value": "@example.com"}
    }},
    {"id": "tag", "type": "data.transform", "config": {"fields": {"tag": {"kind": "literal", "value": "lead"}}}},
    {"id": "hook", "type": "trigger.webhook"},
    {"id": "lonely", "type": "trigger.manual"},
    {"id": "broken", "type": "data.transform", "config": {"fields": {
      "m": {"kind": "operation", "name": "trim", "args": [{"kind": "literal", "value": 42}]}
    }}},
    {"id": "ai", "type": "ai.classify", "config": {"input": {"kind": "reference", "node_id": "start", "path": "/payload/email"}, "categories": ["sales", "support"]}},
    {"id": "extract", "type": "ai.extract", "config": {"input": {"kind": "reference", "node_id": "start", "path": "/payload"}, "fields": [
      {"name": "email", "type": "string", "required": true}, {"name": "budget", "type": "number"}, {"name": "phone", "type": "string", "required": true}]}},
    {"id": "post", "type": "action.http", "config": {"method": "POST", "url": "https://api.example.com/leads",
      "headers": {"X-Source": {"kind": "reference", "node_id": "start", "path": "/trigger_type"},
                  "X-Optional": {"kind": "literal", "value": null}},
      "body": {"kind": "reference", "node_id": "start", "path": "/payload"}}},
    {"id": "fetch", "type": "action.http", "config": {"method": "GET", "url": "https://api.example.com/leads",
      "headers": {"Content-Type": {"kind": "literal", "value": "text/plain"}}, "timeout_ms": 2000}},
    {"id": "fetch2", "type": "action.http", "config": {"method": "GET", "url": "https://api.example.com/leads",
      "retry_policy": {"max_attempts": 2}}},
    {"id": "badheader", "type": "action.http", "config": {"method": "GET", "url": "https://api.example.com/leads",
      "headers": {"X-Bad": {"kind": "reference", "node_id": "ghost", "path": "/x"}}}}
  ],
  "edges": [
    {"id": "e1", "source_node_id": "start", "source_port": "next", "target_node_id": "shape"},
    {"id": "e2", "source_node_id": "shape", "source_port": "next", "target_node_id": "check"},
    {"id": "e3", "source_node_id": "check", "source_port": "true", "target_node_id": "tag"},
    {"id": "e4", "source_node_id": "hook", "source_port": "next", "target_node_id": "shape"}
  ]
}`

const (
	jitter     = 0.5
	createdAt  = "2026-12-15T09:59:58.123456Z"
	startEmail = `{"email": "  Ana@Example.COM "}`
)

var manualStartOutput = `{"payload": ` + startEmail + `, "trigger_type": "manual", "received_at": "` + createdAt + `"}`

type engineFixture struct {
	engine   *Engine
	queue    *fakeQueue
	versions *fakeWorkflows
	http     *fakeHTTP
	ai       *fakeAI
	now      time.Time
}

// newEngineFixture prepara un claim del nodo nodeID en su intento attempt.
// La ejecución empezó un segundo antes de now.
func newEngineFixture(t *testing.T, nodeID string, attempt int) *engineFixture {
	t.Helper()
	created, err := time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		t.Fatal(err)
	}
	started := created.Add(time.Second)
	f := &engineFixture{now: started.Add(time.Second)}
	f.versions = &fakeWorkflows{versions: map[string]*workflow.Version{versionID: newVersion(t, engineDefinition)}}
	f.queue = &fakeQueue{
		claim: &domain.Claim{
			JobID: "job-1", WorkerID: "worker-1", Attempt: attempt, NodeExecutionID: "ne-1", NodeID: nodeID,
			Execution: domain.Execution{
				ID: "exec-1", WorkspaceID: workspaceID, WorkflowID: workflowID, WorkflowVersionID: versionID,
				TriggerType: domain.TriggerManual, Status: domain.StatusRunning,
				TriggerPayload: json.RawMessage(startEmail), CreatedAt: created, StartedAt: &started,
			},
		},
		outputs: map[string]json.RawMessage{"start": json.RawMessage(manualStartOutput)},
	}
	f.http = &fakeHTTP{resp: OutboundResponse{StatusCode: 200}}
	f.ai = &fakeAI{}
	f.engine = NewEngine(EngineDependencies{
		Queue:    f.queue,
		Versions: f.versions,
		HTTP:     f.http,
		AI:       f.ai,
		WorkerID: "worker-1",
		Now:      func() time.Time { return f.now },
		Jitter:   func() float64 { return jitter },
		// Corto para que los tests de cancelación en vuelo no esperen 2 s.
		CancelPoll: 5 * time.Millisecond,
	})
	return f
}

func (f *engineFixture) process(t *testing.T) error {
	t.Helper()
	processed, err := f.engine.ProcessNext(context.Background())
	if !processed {
		t.Fatalf("ProcessNext reported no job (err %v)", err)
	}
	return err
}

// completion devuelve el único Complete registrado o falla el test.
func (f *engineFixture) completion(t *testing.T) domain.Completion {
	t.Helper()
	if len(f.queue.completions) != 1 || len(f.queue.failures) != 0 || len(f.queue.cancelled) != 0 {
		t.Fatalf("want exactly one completion, got %d completions, %d failures, %d cancels",
			len(f.queue.completions), len(f.queue.failures), len(f.queue.cancelled))
	}
	return f.queue.completions[0]
}

// failure devuelve el único Fail registrado o falla el test.
func (f *engineFixture) failure(t *testing.T) domain.Failure {
	t.Helper()
	if len(f.queue.failures) != 1 || len(f.queue.completions) != 0 || len(f.queue.cancelled) != 0 {
		t.Fatalf("want exactly one failure, got %d completions, %d failures, %d cancels",
			len(f.queue.completions), len(f.queue.failures), len(f.queue.cancelled))
	}
	return f.queue.failures[0]
}

func assertJSON(t *testing.T, what string, got json.RawMessage, want string) {
	t.Helper()
	if want == "" {
		if got != nil {
			t.Errorf("%s = %s, want nil", what, got)
		}
		return
	}
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("%s is not JSON: %s", what, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("bad expectation for %s: %v", what, err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s = %s\nwant %s", what, got, want)
	}
}

func assertNext(t *testing.T, got *domain.NextNode, wantID, wantType string) {
	t.Helper()
	switch {
	case wantID == "" && got != nil:
		t.Errorf("next = %+v, want end of branch", got)
	case wantID != "" && (got == nil || got.NodeID != wantID || got.NodeType != wantType):
		t.Errorf("next = %+v, want %s (%s)", got, wantID, wantType)
	}
}

func TestProcessNextWithoutWork(t *testing.T) {
	f := newEngineFixture(t, "start", 1)
	f.queue.claim = nil
	processed, err := f.engine.ProcessNext(context.Background())
	if processed || err != nil {
		t.Fatalf("ProcessNext = %v, %v; want false, nil", processed, err)
	}
	if !f.queue.leaseUntil.Equal(f.now.Add(LeaseDuration)) {
		t.Errorf("lease until %v, want now + %s", f.queue.leaseUntil, LeaseDuration)
	}
}

func TestProcessNextClaimFailure(t *testing.T) {
	f := newEngineFixture(t, "start", 1)
	f.queue.claim, f.queue.claimErr = nil, errBoom
	processed, err := f.engine.ProcessNext(context.Background())
	if processed || !errors.Is(err, errBoom) {
		t.Fatalf("ProcessNext = %v, %v; want false, %v", processed, err, errBoom)
	}
}

func TestProcessNextSucceeds(t *testing.T) {
	tests := []struct {
		name       string
		nodeID     string
		payload    string // trigger_payload guardado; vacío = el del fixture
		outputs    map[string]string
		wantInput  string
		wantOutput string
		wantNext   string
		wantType   string
	}{
		{
			name: "manual trigger", nodeID: "start",
			wantOutput: manualStartOutput, wantNext: "shape", wantType: "data.transform",
		},
		{
			name: "webhook trigger", nodeID: "hook",
			payload:    `{"body": {"id": 7}, "query": {"src": "ads"}, "headers": {"user-agent": "curl"}}`,
			wantOutput: `{"body": {"id": 7}, "query": {"src": "ads"}, "headers": {"user-agent": "curl"}, "received_at": "` + createdAt + `"}`,
			wantNext:   "shape", wantType: "data.transform",
		},
		{
			name: "webhook trigger with missing parts", nodeID: "hook", payload: `{"body": [1]}`,
			wantOutput: `{"body": [1], "query": null, "headers": null, "received_at": "` + createdAt + `"}`,
			wantNext:   "shape", wantType: "data.transform",
		},
		{
			name: "trigger without successor", nodeID: "lonely",
			wantOutput: manualStartOutput,
		},
		{
			name: "transform resolves references", nodeID: "shape",
			wantOutput: `{"email": "ana@example.com", "source": "manual"}`,
			wantNext:   "check", wantType: "logic.condition",
		},
		{
			name: "condition true follows its edge", nodeID: "check",
			outputs:   map[string]string{"shape": `{"email": "ana@example.com"}`},
			wantInput: `{"left": "ana@example.com", "right": "@example.com"}`, wantOutput: `{"matched": true}`,
			wantNext: "tag", wantType: "data.transform",
		},
		{
			name: "condition false without edge ends the branch", nodeID: "check",
			outputs:   map[string]string{"shape": `{"email": "bob@gmail.com"}`},
			wantInput: `{"left": "bob@gmail.com", "right": "@example.com"}`, wantOutput: `{"matched": false}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newEngineFixture(t, tt.nodeID, 1)
			if tt.payload != "" {
				f.queue.claim.Execution.TriggerPayload = json.RawMessage(tt.payload)
			}
			if tt.outputs != nil {
				f.queue.outputs = map[string]json.RawMessage{}
				for id, out := range tt.outputs {
					f.queue.outputs[id] = json.RawMessage(out)
				}
			}
			if err := f.process(t); err != nil {
				t.Fatalf("ProcessNext: %v", err)
			}
			done := f.completion(t)
			assertJSON(t, "input", done.Input, tt.wantInput)
			assertJSON(t, "output", done.Output, tt.wantOutput)
			assertNext(t, done.Next, tt.wantNext, tt.wantType)
			if !done.Now.Equal(f.now) {
				t.Errorf("completed at %v, want %v", done.Now, f.now)
			}
		})
	}
}

func TestProcessNextNodeFailures(t *testing.T) {
	tests := []struct {
		name     string
		nodeID   string
		payload  string
		wantCode string
	}{
		{"evaluation error", "broken", "", workflow.EvalCodeTypeMismatch},
		{"node missing from the version", "ghost", "", CodeInvalidDefinition},
		{"unreadable webhook request", "hook", `[1, 2]`, CodeInvalidTriggerPayload},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newEngineFixture(t, tt.nodeID, 1)
			if tt.payload != "" {
				f.queue.claim.Execution.TriggerPayload = json.RawMessage(tt.payload)
			}
			if err := f.process(t); err != nil {
				t.Fatalf("ProcessNext: %v", err)
			}
			got := f.failure(t)
			if got.Error.Kind != domain.ErrorPermanent || got.Error.Code != tt.wantCode {
				t.Errorf("error = %+v, want permanent %s", got.Error, tt.wantCode)
			}
			if got.RetryAt != nil || got.Input != nil || !got.Now.Equal(f.now) {
				t.Errorf("failure = %+v, want no retry, no input, now", got)
			}
		})
	}
}

func TestProcessNextEvaluationErrorKeepsPath(t *testing.T) {
	f := newEngineFixture(t, "broken", 1)
	if err := f.process(t); err != nil {
		t.Fatalf("ProcessNext: %v", err)
	}
	// El mensaje lleva el path dentro de la config: el usuario sabe qué corregir.
	if msg := f.failure(t).Error.Message; msg != "/fields/m/args/0: trim requires a string, got number" {
		t.Errorf("message = %q", msg)
	}
}

func TestProcessNextCancelRequested(t *testing.T) {
	f := newEngineFixture(t, "shape", 1)
	f.queue.claim.Execution.Status = domain.StatusCancelRequested
	if err := f.process(t); err != nil {
		t.Fatalf("ProcessNext: %v", err)
	}
	if len(f.queue.cancelled) != 1 || len(f.queue.completions)+len(f.queue.failures) != 0 {
		t.Errorf("cancelled %d, completions %d, failures %d; want only the cancellation",
			len(f.queue.cancelled), len(f.queue.completions), len(f.queue.failures))
	}
	if f.versions.calls != 0 {
		t.Error("the engine read the version of a cancelled execution")
	}
	if f.queue.cancelled[0] != nil {
		t.Errorf("input = %s, want none: the node never ran", f.queue.cancelled[0])
	}
}

func TestProcessNextRuntimeLimit(t *testing.T) {
	tests := []struct {
		name        string
		sinceStart  time.Duration
		wantTimeout bool
	}{
		{"just under the limit", MaxRuntime - time.Microsecond, false},
		{"at the limit", MaxRuntime, true},
		{"well over the limit", 3 * MaxRuntime, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newEngineFixture(t, "shape", 1)
			f.now = f.queue.claim.Execution.StartedAt.Add(tt.sinceStart)
			if err := f.process(t); err != nil {
				t.Fatalf("ProcessNext: %v", err)
			}
			if !tt.wantTimeout {
				f.completion(t)
				return
			}
			got := f.failure(t)
			if got.Error.Code != CodeExecutionTimeout || got.Error.Kind != domain.ErrorPermanent || got.RetryAt != nil {
				t.Errorf("failure = %+v (error %+v), want permanent %s without retry", got, got.Error, CodeExecutionTimeout)
			}
		})
	}
}

func TestProcessNextInfrastructureErrors(t *testing.T) {
	tests := []struct {
		name    string
		nodeID  string
		attempt int
		setup   func(*engineFixture)
		retry   bool
	}{
		{"version unreadable", "shape", 1, func(f *engineFixture) { f.versions.versionErr = errBoom }, true},
		{"outputs unreadable", "shape", 2, func(f *engineFixture) { f.queue.outputsErr = errBoom }, true},
		{"stored output corrupt", "check", 1, func(f *engineFixture) {
			f.queue.outputs = map[string]json.RawMessage{"shape": json.RawMessage(`{"email": `)}
		}, true},
		{"last attempt", "shape", domain.DefaultMaxAttempts, func(f *engineFixture) { f.versions.versionErr = errBoom }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newEngineFixture(t, tt.nodeID, tt.attempt)
			tt.setup(f)
			err := f.process(t)
			if err == nil {
				t.Fatal("ProcessNext returned no error; the worker needs it to log the cause")
			}
			got := f.failure(t)
			if got.Error.Kind != domain.ErrorRetryable || got.Error.Code != CodeInternalError {
				t.Errorf("error = %+v, want retryable %s", got.Error, CodeInternalError)
			}
			if got.Error.Message != "the engine could not process this node" {
				t.Errorf("message %q leaks internal details", got.Error.Message)
			}
			if !tt.retry {
				if got.RetryAt != nil {
					t.Errorf("retry at %v after the last attempt", got.RetryAt)
				}
				return
			}
			want := f.now.Add(domain.RetryDelay(tt.attempt, jitter))
			if got.RetryAt == nil || !got.RetryAt.Equal(want) {
				t.Errorf("retry at %v, want %v", got.RetryAt, want)
			}
		})
	}
}

func TestProcessNextReportsLostLease(t *testing.T) {
	for _, nodeID := range []string{"shape", "http"} { // Complete y Fail
		t.Run(nodeID, func(t *testing.T) {
			f := newEngineFixture(t, nodeID, 1)
			f.queue.writeErr = domain.ErrLeaseLost
			if err := f.process(t); !errors.Is(err, domain.ErrLeaseLost) {
				t.Fatalf("err = %v, want ErrLeaseLost", err)
			}
		})
	}
}

func TestProcessNextReportsBothErrorsWhenFailCannotBeRecorded(t *testing.T) {
	f := newEngineFixture(t, "shape", 1)
	f.versions.versionErr = errBoom
	f.queue.writeErr = domain.ErrLeaseLost
	err := f.process(t)
	if !errors.Is(err, errBoom) || !errors.Is(err, domain.ErrLeaseLost) {
		t.Fatalf("err = %v, want both the cause and ErrLeaseLost", err)
	}
}

func TestProcessNextCancelFailure(t *testing.T) {
	f := newEngineFixture(t, "shape", 1)
	f.queue.claim.Execution.Status = domain.StatusCancelRequested
	f.queue.writeErr = domain.ErrLeaseLost
	if err := f.process(t); !errors.Is(err, domain.ErrLeaseLost) {
		t.Fatalf("err = %v, want ErrLeaseLost", err)
	}
}

func TestRecoverExpiredLeases(t *testing.T) {
	f := newEngineFixture(t, "start", 1)
	n, err := f.engine.RecoverExpiredLeases(context.Background())
	if err != nil || n != 2 {
		t.Fatalf("RecoverExpiredLeases = %d, %v; want 2, nil", n, err)
	}
	got := f.queue.reaped
	if !got.now.Equal(f.now) || got.maxAttempts != domain.DefaultMaxAttempts || got.limit != reapBatch {
		t.Errorf("queue called with %+v", got)
	}

	f.queue.writeErr = errBoom
	if _, err := f.engine.RecoverExpiredLeases(context.Background()); !errors.Is(err, errBoom) {
		t.Errorf("err = %v, want wrapped %v", err, errBoom)
	}
}

func TestProcessNextRecordsAFailureWhenTheResultCannotBeSaved(t *testing.T) {
	f := newEngineFixture(t, "shape", 1)
	f.queue.completeErr = errBoom // por ejemplo, un valor que la base rechaza
	err := f.process(t)
	if !errors.Is(err, errBoom) {
		t.Fatalf("err = %v, want the cause for the logs", err)
	}
	got := f.failure(t)
	if got.Error.Code != CodeInternalError || got.Error.Kind != domain.ErrorRetryable || got.RetryAt == nil {
		t.Errorf("failure = %+v (error %+v), want a retryable %s", got, got.Error, CodeInternalError)
	}
}

// Un panic mientras corre el nodo se registra como internal_error
// reintentable. Antes lo atrapaba solo el worker: el job quedaba tomado hasta
// que vencía el lease y, si el panic se repetía, la ejecución fallaba recién
// después de tres leases (más de tres minutos) con un lease_expired engañoso.
func TestProcessNextRecordsAPanicAsAnInternalError(t *testing.T) {
	f := newEngineFixture(t, "shape", 1)
	f.versions.versionPanic = "boom"
	err := f.process(t)
	if err == nil || !strings.Contains(err.Error(), "panicked: boom") || !strings.Contains(err.Error(), "goroutine") {
		t.Fatalf("err = %v, want the panic value and its stack for the logs", err)
	}
	got := f.failure(t)
	if got.Error.Code != CodeInternalError || got.Error.Kind != domain.ErrorRetryable || got.RetryAt == nil {
		t.Errorf("failure = %+v (error %+v), want a retryable %s", got, got.Error, CodeInternalError)
	}
	if strings.Contains(got.Error.Message, "boom") {
		t.Errorf("the panic value reached the user-facing error: %q", got.Error.Message)
	}
}
