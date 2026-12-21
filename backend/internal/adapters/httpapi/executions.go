package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	appexec "github.com/Juampi095/Orkestria/backend/internal/application/execution"
	domain "github.com/Juampi095/Orkestria/backend/internal/domain/execution"
)

// maxExecutionBodyBytes acota el body de una ejecución manual: el mismo
// tope que el de un webhook (spec §5.6, decisión D10).
const maxExecutionBodyBytes = 256 << 10

// ExecutionService son los casos de uso de ejecución que expone el API.
type ExecutionService interface {
	StartManual(ctx context.Context, actor appexec.Actor, workflowID string, payload json.RawMessage) (domain.Execution, error)
	RequestCancel(ctx context.Context, actor appexec.Actor, executionID string) (domain.Execution, error)
	GetExecution(ctx context.Context, actor appexec.Actor, executionID string) (domain.Execution, error)
	ListExecutions(ctx context.Context, actor appexec.Actor, in appexec.ListExecutionsInput) (appexec.ExecutionPage, error)
	ListNodes(ctx context.Context, actor appexec.Actor, executionID string) ([]domain.NodeExecution, error)
	ListEvents(ctx context.Context, actor appexec.Actor, executionID string) ([]domain.Event, error)
}

type startExecutionRequest struct {
	Payload json.RawMessage `json:"payload"`
}

// executionAcceptedResponse es la respuesta de crear una ejecución (manual
// o por webhook): se procesa después, en el worker.
type executionAcceptedResponse struct {
	ExecutionID string `json:"execution_id"`
}

// executionSummaryResponse es lo que lista GET /executions: sin payloads,
// que pueden pesar hasta 256 KiB cada uno.
type executionSummaryResponse struct {
	ID                string     `json:"id"`
	WorkspaceID       string     `json:"workspace_id"`
	WorkflowID        string     `json:"workflow_id"`
	WorkflowVersionID string     `json:"workflow_version_id"`
	TriggerType       string     `json:"trigger_type"`
	Status            string     `json:"status"`
	CreatedAt         time.Time  `json:"created_at"`
	StartedAt         *time.Time `json:"started_at"`
	FinishedAt        *time.Time `json:"finished_at"`
	CancelRequestedAt *time.Time `json:"cancel_requested_at"`
}

// executionResponse es el detalle: el resumen más lo que entró y lo que salió.
type executionResponse struct {
	executionSummaryResponse
	IdempotencyKey *string         `json:"idempotency_key"`
	TriggerPayload json.RawMessage `json:"trigger_payload"`
	FinalOutput    json.RawMessage `json:"final_output"` // null hasta SUCCEEDED
}

type executionListResponse struct {
	Items      []executionSummaryResponse `json:"items"`
	NextCursor *string                    `json:"next_cursor"`
}

type nodeExecutionResponse struct {
	ID           string          `json:"id"`
	NodeID       string          `json:"node_id"`
	NodeType     string          `json:"node_type"`
	Status       string          `json:"status"`
	AttemptCount int             `json:"attempt_count"`
	Input        json.RawMessage `json:"input"`
	Output       json.RawMessage `json:"output"`
	Error        json.RawMessage `json:"error"`
	CreatedAt    time.Time       `json:"created_at"`
	StartedAt    *time.Time      `json:"started_at"`
	FinishedAt   *time.Time      `json:"finished_at"`
}

type eventResponse struct {
	ID              string          `json:"id"`
	NodeExecutionID *string         `json:"node_execution_id"`
	Sequence        int64           `json:"sequence"`
	Type            string          `json:"type"`
	Payload         json.RawMessage `json:"payload"`
	OccurredAt      time.Time       `json:"occurred_at"`
}

// itemsResponse envuelve las listas sin paginar (nodos y eventos de una
// ejecución, acotados por el límite de nodos) con la misma forma que los
// listados paginados: sumarles paginación no rompería el contrato.
type itemsResponse[T any] struct {
	Items []T `json:"items"`
}

func newExecutionSummary(x domain.Execution) executionSummaryResponse {
	return executionSummaryResponse{
		ID:                x.ID,
		WorkspaceID:       x.WorkspaceID,
		WorkflowID:        x.WorkflowID,
		WorkflowVersionID: x.WorkflowVersionID,
		TriggerType:       string(x.TriggerType),
		Status:            string(x.Status),
		CreatedAt:         x.CreatedAt.UTC(),
		StartedAt:         utcOrNil(x.StartedAt),
		FinishedAt:        utcOrNil(x.FinishedAt),
		CancelRequestedAt: utcOrNil(x.CancelRequestedAt),
	}
}

func newExecutionResponse(x domain.Execution) executionResponse {
	return executionResponse{
		executionSummaryResponse: newExecutionSummary(x),
		IdempotencyKey:           nilIfEmpty(x.IdempotencyKey),
		TriggerPayload:           x.TriggerPayload,
		FinalOutput:              x.FinalOutput,
	}
}

func newNodeExecutionResponse(n domain.NodeExecution) nodeExecutionResponse {
	return nodeExecutionResponse{
		ID:           n.ID,
		NodeID:       n.NodeID,
		NodeType:     n.NodeType,
		Status:       string(n.Status),
		AttemptCount: n.AttemptCount,
		Input:        n.Input,
		Output:       n.Output,
		Error:        n.Error,
		CreatedAt:    n.CreatedAt.UTC(),
		StartedAt:    utcOrNil(n.StartedAt),
		FinishedAt:   utcOrNil(n.FinishedAt),
	}
}

func newEventResponse(ev domain.Event) eventResponse {
	return eventResponse{
		ID:              ev.ID,
		NodeExecutionID: nilIfEmpty(ev.NodeExecutionID),
		Sequence:        ev.Sequence,
		Type:            string(ev.Type),
		Payload:         ev.Payload,
		OccurredAt:      ev.OccurredAt.UTC(),
	}
}

func (a *api) handleStartExecution(w http.ResponseWriter, r *http.Request) {
	actor, err := executionActorFrom(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var req startExecutionRequest
	if err := decodeJSON(w, r, &req, maxExecutionBodyBytes); err != nil {
		a.fail(w, r, err)
		return
	}
	// payload se guarda tal cual: sin esto, un texto con NUL sería un 500.
	if len(req.Payload) > 0 {
		if err := checkStorableJSON(req.Payload, "payload"); err != nil {
			a.fail(w, r, err)
			return
		}
	}
	x, err := a.deps.Executions.StartManual(r.Context(), actor, r.PathValue("workflowID"), req.Payload)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/executions/"+x.ID)
	writeJSON(w, http.StatusAccepted, executionAcceptedResponse{ExecutionID: x.ID})
}

func (a *api) handleListExecutions(w http.ResponseWriter, r *http.Request) {
	actor, err := executionActorFrom(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	q := r.URL.Query()
	page, err := parsePageQuery(q, appexec.MaxPageSize)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	in := appexec.ListExecutionsInput{
		// El estado lo valida el caso de uso (ErrInvalidStatusFilter); un
		// workflow_id mal formado o ajeno simplemente no tiene ejecuciones.
		Filter: domain.ExecutionFilter{WorkflowID: q.Get("workflow_id"), Status: domain.Status(q.Get("status"))},
		Limit:  page.Limit,
	}
	if page.After != nil {
		in.After = &domain.ExecutionCursor{CreatedAt: page.After.At, ID: page.After.ID}
	}
	result, err := a.deps.Executions.ListExecutions(r.Context(), actor, in)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	resp := executionListResponse{Items: make([]executionSummaryResponse, len(result.Executions))}
	for i, x := range result.Executions {
		resp.Items[i] = newExecutionSummary(x)
	}
	if result.Next != nil {
		cursor := encodeCursor(result.Next.CreatedAt, result.Next.ID)
		resp.NextCursor = &cursor
	}
	writeJSON(w, http.StatusOK, resp)
}

func (a *api) handleGetExecution(w http.ResponseWriter, r *http.Request) {
	a.respondExecution(w, r, ExecutionService.GetExecution)
}

// handleCancelExecution responde 200 con la ejecución: CANCELLED si todavía
// no había empezado, CANCEL_REQUESTED si un worker la está procesando (cierra
// al terminar el nodo en curso, decisión D4).
func (a *api) handleCancelExecution(w http.ResponseWriter, r *http.Request) {
	a.respondExecution(w, r, ExecutionService.RequestCancel)
}

// respondExecution aplica a la ejecución del path un caso de uso que la
// devuelve. apply es una expresión de método, como en handleTransition.
func (a *api) respondExecution(w http.ResponseWriter, r *http.Request,
	apply func(ExecutionService, context.Context, appexec.Actor, string) (domain.Execution, error),
) {
	actor, err := executionActorFrom(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	x, err := apply(a.deps.Executions, r.Context(), actor, r.PathValue("executionID"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newExecutionResponse(x))
}

func (a *api) handleListNodes(w http.ResponseWriter, r *http.Request) {
	actor, err := executionActorFrom(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	nodes, err := a.deps.Executions.ListNodes(r.Context(), actor, r.PathValue("executionID"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	resp := itemsResponse[nodeExecutionResponse]{Items: make([]nodeExecutionResponse, len(nodes))}
	for i, n := range nodes {
		resp.Items[i] = newNodeExecutionResponse(n)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (a *api) handleListEvents(w http.ResponseWriter, r *http.Request) {
	actor, err := executionActorFrom(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	events, err := a.deps.Executions.ListEvents(r.Context(), actor, r.PathValue("executionID"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	resp := itemsResponse[eventResponse]{Items: make([]eventResponse, len(events))}
	for i, ev := range events {
		resp.Items[i] = newEventResponse(ev)
	}
	writeJSON(w, http.StatusOK, resp)
}

// executionActorFrom es actorFrom para los casos de uso de ejecución: cada
// paquete de aplicación define su propio Actor, con los mismos campos.
func executionActorFrom(r *http.Request) (appexec.Actor, error) {
	actor, err := actorFrom(r)
	return appexec.Actor(actor), err
}

func utcOrNil(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	utc := t.UTC()
	return &utc
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
