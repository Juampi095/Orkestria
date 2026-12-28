package execution

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	domain "github.com/Juampi095/Orkestria/backend/internal/domain/execution"
	"github.com/Juampi095/Orkestria/backend/internal/domain/identity"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

const (
	workspaceID = "ws-1"
	workflowID  = "wf-1"
	versionID   = "v-1"
	userID      = "user-1"
)

var (
	errBoom = errors.New("boom")
	t0      = time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
)

// fakeMembers devuelve el rol configurado por usuario; sin entrada, no es miembro.
type fakeMembers struct {
	roles map[string]identity.Role
	err   error
}

func (m fakeMembers) Role(_ context.Context, _, userID string) (identity.Role, error) {
	if m.err != nil {
		return "", m.err
	}
	role, ok := m.roles[userID]
	if !ok {
		return "", identity.ErrNotMember
	}
	return role, nil
}

// fakeWorkflows guarda un workflow y sus versiones, aislados por workspace.
type fakeWorkflows struct {
	workflow     *workflow.Workflow
	versions     map[string]*workflow.Version
	versionErr   error
	versionPanic any // si no es nil, GetVersion entra en panic con este valor
	calls        int
}

func (f *fakeWorkflows) Get(_ context.Context, ws, id string) (*workflow.Workflow, error) {
	f.calls++
	if f.workflow == nil || ws != f.workflow.WorkspaceID() || id != f.workflow.ID() {
		return nil, workflow.ErrWorkflowNotFound
	}
	return f.workflow, nil
}

func (f *fakeWorkflows) GetVersion(_ context.Context, ws, wfID, id string) (*workflow.Version, error) {
	f.calls++
	if f.versionPanic != nil {
		panic(f.versionPanic)
	}
	if f.versionErr != nil {
		return nil, f.versionErr
	}
	v, ok := f.versions[id]
	if !ok || ws != workspaceID || wfID != workflowID {
		return nil, workflow.ErrVersionNotFound
	}
	return v, nil
}

func newWorkflow(status workflow.Status) *workflow.Workflow {
	published := versionID
	if status == workflow.StatusDraft {
		published = ""
	}
	return workflow.RestoreWorkflow(workflow.WorkflowSnapshot{
		ID: workflowID, WorkspaceID: workspaceID, Name: "Leads", Status: status,
		PublishedVersionID: published, CreatedBy: userID, CreatedAt: t0, UpdatedAt: t0,
	})
}

func newVersion(t *testing.T, definition string) *workflow.Version {
	t.Helper()
	def, err := workflow.ParseDefinition([]byte(definition))
	if err != nil {
		t.Fatalf("parse definition: %v", err)
	}
	return workflow.RestoreVersion(workflow.VersionSnapshot{
		ID: versionID, WorkflowID: workflowID, Number: 1, Definition: def, CreatedBy: userID, CreatedAt: t0,
	})
}

// fakeExecutions registra lo que le pide el servicio y devuelve lo configurado.
type fakeExecutions struct {
	created      []domain.NewExecution
	createErr    error
	beforeCreate func()                      // simula lo que otro request hace justo antes del INSERT
	byKey        map[string]domain.Execution // por "endpoint/clave"
	findErr      error
	executions   map[string]domain.Execution // por id, todas en workspaceID
	cancelErr    error
	cancelAt     time.Time
	list         []domain.Execution
	listCall     struct {
		filter domain.ExecutionFilter
		after  *domain.ExecutionCursor
		limit  int
	}
	nodes  []domain.NodeExecution
	events []domain.Event
	calls  int
}

func (f *fakeExecutions) Create(_ context.Context, n domain.NewExecution) error {
	f.calls++
	if f.beforeCreate != nil {
		f.beforeCreate()
	}
	if f.createErr != nil {
		return f.createErr
	}
	f.created = append(f.created, n)
	return nil
}

func (f *fakeExecutions) FindByIdempotencyKey(_ context.Context, endpointID, key string) (domain.Execution, error) {
	f.calls++
	if f.findErr != nil {
		return domain.Execution{}, f.findErr
	}
	e, ok := f.byKey[endpointID+"/"+key]
	if !ok {
		return domain.Execution{}, domain.ErrExecutionNotFound
	}
	return e, nil
}

func (f *fakeExecutions) RequestCancel(_ context.Context, ws, id string, now time.Time) (domain.Execution, error) {
	f.calls++
	if f.cancelErr != nil {
		return domain.Execution{}, f.cancelErr
	}
	e, ok := f.executions[id]
	if !ok || ws != workspaceID {
		return domain.Execution{}, domain.ErrExecutionNotFound
	}
	f.cancelAt = now
	e.Status = domain.StatusCancelled
	return e, nil
}

func (f *fakeExecutions) Get(_ context.Context, ws, id string) (domain.Execution, error) {
	f.calls++
	e, ok := f.executions[id]
	if !ok || ws != workspaceID {
		return domain.Execution{}, domain.ErrExecutionNotFound
	}
	return e, nil
}

func (f *fakeExecutions) List(_ context.Context, _ string, filter domain.ExecutionFilter, after *domain.ExecutionCursor, limit int) ([]domain.Execution, error) {
	f.calls++
	f.listCall.filter, f.listCall.after, f.listCall.limit = filter, after, limit
	return f.list[:min(limit, len(f.list))], nil
}

func (f *fakeExecutions) Nodes(context.Context, string, string) ([]domain.NodeExecution, error) {
	f.calls++
	return f.nodes, nil
}

func (f *fakeExecutions) Events(context.Context, string, string) ([]domain.Event, error) {
	f.calls++
	return f.events, nil
}

// fakeQueue entrega un único claim y registra cómo lo cierra el motor.
type fakeQueue struct {
	claim      *domain.Claim
	claimErr   error
	leaseUntil time.Time
	outputs    map[string]json.RawMessage
	outputsErr error
	writeErr   error // lo devuelven Complete, Fail y CancelClaimed
	// Como Postgres, las escrituras con el contexto cancelado fallan sin
	// registrar nada (ver write).
	completeErr error // solo Complete
	completions []domain.Completion
	failures    []domain.Failure
	cancelled   []json.RawMessage // el input de cada CancelClaimed
	reaped      struct {
		now         time.Time
		maxAttempts int
		limit       int
	}

	// ExecutionStatus lo llama el vigilante de cancelación desde otra
	// goroutine: status decide la respuesta según el número de llamada
	// (desde 1); nil responde RUNNING.
	mu          sync.Mutex
	status      func(call int) (domain.Status, error)
	statusCalls int
}

func (q *fakeQueue) ExecutionStatus(context.Context, string) (domain.Status, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.statusCalls++
	if q.status == nil {
		return domain.StatusRunning, nil
	}
	return q.status(q.statusCalls)
}

func (q *fakeQueue) statusReads() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.statusCalls
}

func (q *fakeQueue) RecoverExpiredLeases(_ context.Context, now time.Time, maxAttempts, limit int) (int, error) {
	q.reaped.now, q.reaped.maxAttempts, q.reaped.limit = now, maxAttempts, limit
	return 2, q.writeErr
}

func (q *fakeQueue) Claim(_ context.Context, _ string, _, leaseUntil time.Time) (*domain.Claim, error) {
	q.leaseUntil = leaseUntil
	c := q.claim
	q.claim = nil
	return c, q.claimErr
}

// write es lo que comparten las escrituras: un contexto cancelado o writeErr
// hacen fallar la escritura.
func (q *fakeQueue) write(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return q.writeErr
}

func (q *fakeQueue) Complete(ctx context.Context, _ domain.Claim, done domain.Completion) error {
	if err := q.write(ctx); err != nil {
		return err
	}
	if q.completeErr != nil {
		return q.completeErr
	}
	q.completions = append(q.completions, done)
	return nil
}

func (q *fakeQueue) Fail(ctx context.Context, _ domain.Claim, f domain.Failure) error {
	if err := q.write(ctx); err != nil {
		return err
	}
	q.failures = append(q.failures, f)
	return nil
}

func (q *fakeQueue) CancelClaimed(ctx context.Context, _ domain.Claim, input json.RawMessage, _ time.Time) error {
	if err := q.write(ctx); err != nil {
		return err
	}
	q.cancelled = append(q.cancelled, input)
	return nil
}

func (q *fakeQueue) SucceededOutputs(context.Context, string) (map[string]json.RawMessage, error) {
	return q.outputs, q.outputsErr
}

// fakeHTTP registra los requests y devuelve resp/err, o lo que decida do.
type fakeHTTP struct {
	requests []OutboundRequest
	deadline time.Time // la del contexto del último request
	resp     OutboundResponse
	err      error
	do       func(ctx context.Context) (OutboundResponse, error)
}

func (h *fakeHTTP) Do(ctx context.Context, req OutboundRequest) (OutboundResponse, error) {
	h.requests = append(h.requests, req)
	h.deadline, _ = ctx.Deadline()
	if h.do != nil {
		return h.do(ctx)
	}
	return h.resp, h.err
}

// fakeAI registra la última tarea y devuelve raw/err, o lo que decida do.
type fakeAI struct {
	calls    int
	classify workflow.ClassifyTask
	extract  workflow.ExtractTask
	deadline time.Time
	raw      string
	err      error
	do       func(ctx context.Context) error
}

func (a *fakeAI) Info() AIModel { return AIModel{Provider: "fake", Model: "fake-1"} }

func (a *fakeAI) Classify(ctx context.Context, task workflow.ClassifyTask) ([]byte, error) {
	a.classify = task
	return a.answer(ctx)
}

func (a *fakeAI) Extract(ctx context.Context, task workflow.ExtractTask) ([]byte, error) {
	a.extract = task
	return a.answer(ctx)
}

func (a *fakeAI) answer(ctx context.Context) ([]byte, error) {
	a.calls++
	a.deadline, _ = ctx.Deadline()
	if a.do != nil {
		return nil, a.do(ctx)
	}
	return []byte(a.raw), a.err
}

// fakeWebhooks guarda a lo sumo un webhook, como la tabla (uno por workflow).
type fakeWebhooks struct {
	endpoint  *domain.WebhookEndpoint
	rotations []domain.WebhookRotation
	err       error // lo devuelven todos los métodos
	calls     int
}

func (f *fakeWebhooks) Rotate(_ context.Context, rot domain.WebhookRotation) (domain.WebhookEndpoint, error) {
	f.calls++
	if f.err != nil {
		return domain.WebhookEndpoint{}, f.err
	}
	f.rotations = append(f.rotations, rot)
	if f.endpoint == nil {
		f.endpoint = &domain.WebhookEndpoint{
			ID: rot.ID, WorkspaceID: rot.WorkspaceID, WorkflowID: rot.WorkflowID, PublicID: rot.PublicID, CreatedAt: rot.Now,
		}
	}
	f.endpoint.SecretHash, f.endpoint.Enabled, f.endpoint.UpdatedAt = rot.SecretHash, true, rot.Now
	return f.metadata(), nil
}

func (f *fakeWebhooks) GetByWorkflow(_ context.Context, ws, wf string) (domain.WebhookEndpoint, error) {
	f.calls++
	if f.err != nil {
		return domain.WebhookEndpoint{}, f.err
	}
	if f.endpoint == nil || f.endpoint.WorkspaceID != ws || f.endpoint.WorkflowID != wf {
		return domain.WebhookEndpoint{}, domain.ErrWebhookNotFound
	}
	return f.metadata(), nil
}

func (f *fakeWebhooks) FindEnabledByPublicID(_ context.Context, publicID string) (domain.WebhookEndpoint, error) {
	f.calls++
	if f.err != nil {
		return domain.WebhookEndpoint{}, f.err
	}
	if f.endpoint == nil || !f.endpoint.Enabled || f.endpoint.PublicID != publicID {
		return domain.WebhookEndpoint{}, domain.ErrWebhookNotFound
	}
	return *f.endpoint, nil
}

// metadata devuelve el webhook sin el hash, como el repositorio real.
func (f *fakeWebhooks) metadata() domain.WebhookEndpoint {
	e := *f.endpoint
	e.SecretHash = nil
	return e
}
