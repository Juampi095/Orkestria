package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Juampi095/Orkestria/backend/internal/application/authoring"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

// maxWorkflowBodyBytes acota create y save version. Una definición dentro de
// los límites (25 nodos, 30 edges) ocupa mucho menos; se usa el mismo tope
// que la spec fija para el body de un webhook (§5.6).
const maxWorkflowBodyBytes = 256 << 10

// maxPublishBodyBytes alcanza para {"version_id": "<uuid>"} con margen.
const maxPublishBodyBytes = 1 << 10

// workspaceHeader elige el workspace de la operación (ADR-013). El valor no
// se cree a ciegas: el caso de uso verifica que el usuario sea miembro.
const workspaceHeader = "X-Workspace-ID"

// WorkflowAuthoring son los casos de uso de autoría que expone el API.
type WorkflowAuthoring interface {
	CreateWorkflow(ctx context.Context, actor authoring.Actor, in authoring.CreateWorkflowInput) (*workflow.Workflow, *workflow.Version, error)
	ListWorkflows(ctx context.Context, actor authoring.Actor, in authoring.ListWorkflowsInput) (authoring.WorkflowPage, error)
	GetWorkflow(ctx context.Context, actor authoring.Actor, workflowID string) (authoring.WorkflowDetails, error)
	SaveVersion(ctx context.Context, actor authoring.Actor, workflowID string, definition []byte) (*workflow.Version, error)
	Publish(ctx context.Context, actor authoring.Actor, workflowID, versionID string) (*workflow.Workflow, error)
	Pause(ctx context.Context, actor authoring.Actor, workflowID string) (*workflow.Workflow, error)
	Resume(ctx context.Context, actor authoring.Actor, workflowID string) (*workflow.Workflow, error)
	Archive(ctx context.Context, actor authoring.Actor, workflowID string) (*workflow.Workflow, error)
}

type createWorkflowRequest struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Definition  json.RawMessage `json:"definition"`
}

type saveVersionRequest struct {
	Definition json.RawMessage `json:"definition"`
}

type publishRequest struct {
	VersionID string `json:"version_id"`
}

type workflowResponse struct {
	ID                 string    `json:"id"`
	WorkspaceID        string    `json:"workspace_id"`
	Name               string    `json:"name"`
	Description        string    `json:"description"`
	Status             string    `json:"status"`
	PublishedVersionID *string   `json:"published_version_id"`
	CreatedBy          string    `json:"created_by"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

type versionResponse struct {
	ID          string              `json:"id"`
	WorkflowID  string              `json:"workflow_id"`
	Number      int                 `json:"version_number"`
	Definition  workflow.Definition `json:"definition"`
	CreatedBy   string              `json:"created_by"`
	CreatedAt   time.Time           `json:"created_at"`
	PublishedAt *time.Time          `json:"published_at"`
}

type createWorkflowResponse struct {
	Workflow workflowResponse `json:"workflow"`
	Version  versionResponse  `json:"version"`
}

type workflowDetailsResponse struct {
	Workflow         workflowResponse `json:"workflow"`
	LatestVersion    versionResponse  `json:"latest_version"`
	PublishedVersion *versionResponse `json:"published_version"`
}

type workflowListResponse struct {
	Items      []workflowResponse `json:"items"`
	NextCursor *string            `json:"next_cursor"`
}

// Los opcionales salen como null explícito y no se omiten: el frontend
// distingue "sin valor" sin tener que tratar campos ausentes.
func newWorkflowResponse(w *workflow.Workflow) workflowResponse {
	resp := workflowResponse{
		ID:          w.ID(),
		WorkspaceID: w.WorkspaceID(),
		Name:        w.Name(),
		Description: w.Description(),
		Status:      string(w.Status()),
		CreatedBy:   w.CreatedBy(),
		CreatedAt:   w.CreatedAt().UTC(),
		UpdatedAt:   w.UpdatedAt().UTC(),
	}
	if id := w.PublishedVersionID(); id != "" {
		resp.PublishedVersionID = &id
	}
	return resp
}

func newVersionResponse(v *workflow.Version) versionResponse {
	resp := versionResponse{
		ID:         v.ID(),
		WorkflowID: v.WorkflowID(),
		Number:     v.Number(),
		Definition: v.Definition(),
		CreatedBy:  v.CreatedBy(),
		CreatedAt:  v.CreatedAt().UTC(),
	}
	if at, ok := v.PublishedAt(); ok {
		at = at.UTC()
		resp.PublishedAt = &at
	}
	return resp
}

func (a *api) handleCreateWorkflow(w http.ResponseWriter, r *http.Request) {
	actor, err := actorFrom(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var req createWorkflowRequest
	if err := decodeJSON(w, r, &req, maxWorkflowBodyBytes); err != nil {
		a.fail(w, r, err)
		return
	}
	wf, v, err := a.deps.Workflows.CreateWorkflow(r.Context(), actor, authoring.CreateWorkflowInput{
		Name: req.Name, Description: req.Description, Definition: req.Definition,
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/workflows/"+wf.ID())
	writeJSON(w, http.StatusCreated, createWorkflowResponse{Workflow: newWorkflowResponse(wf), Version: newVersionResponse(v)})
}

func (a *api) handleListWorkflows(w http.ResponseWriter, r *http.Request) {
	actor, err := actorFrom(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	in, err := parseListQuery(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	page, err := a.deps.Workflows.ListWorkflows(r.Context(), actor, in)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	resp := workflowListResponse{Items: make([]workflowResponse, len(page.Workflows))}
	for i, wf := range page.Workflows {
		resp.Items[i] = newWorkflowResponse(wf)
	}
	if page.Next != nil {
		cursor := encodeCursor(*page.Next)
		resp.NextCursor = &cursor
	}
	writeJSON(w, http.StatusOK, resp)
}

// parseListQuery lee ?limit= y ?cursor=. Sin limit, el caso de uso aplica el
// tamaño por defecto; uno fuera de rango es un error del cliente y no se
// corrige en silencio.
func parseListQuery(r *http.Request) (authoring.ListWorkflowsInput, error) {
	var in authoring.ListWorkflowsInput
	q := r.URL.Query()
	if raw := q.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > authoring.MaxPageSize {
			return in, errorf(http.StatusBadRequest, codeBadRequest,
				"limit must be an integer between 1 and "+strconv.Itoa(authoring.MaxPageSize))
		}
		in.Limit = limit
	}
	if raw := q.Get("cursor"); raw != "" {
		cursor, err := decodeCursor(raw)
		if err != nil {
			return in, err
		}
		in.After = &cursor
	}
	return in, nil
}

func (a *api) handleGetWorkflow(w http.ResponseWriter, r *http.Request) {
	actor, err := actorFrom(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	details, err := a.deps.Workflows.GetWorkflow(r.Context(), actor, r.PathValue("workflowID"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	resp := workflowDetailsResponse{
		Workflow:      newWorkflowResponse(details.Workflow),
		LatestVersion: newVersionResponse(details.Latest),
	}
	if details.Published != nil {
		published := newVersionResponse(details.Published)
		resp.PublishedVersion = &published
	}
	writeJSON(w, http.StatusOK, resp)
}

func (a *api) handleSaveVersion(w http.ResponseWriter, r *http.Request) {
	actor, err := actorFrom(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var req saveVersionRequest
	if err := decodeJSON(w, r, &req, maxWorkflowBodyBytes); err != nil {
		a.fail(w, r, err)
		return
	}
	v, err := a.deps.Workflows.SaveVersion(r.Context(), actor, r.PathValue("workflowID"), req.Definition)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, newVersionResponse(v))
}

func (a *api) handlePublish(w http.ResponseWriter, r *http.Request) {
	actor, err := actorFrom(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var req publishRequest
	if err := decodeJSON(w, r, &req, maxPublishBodyBytes); err != nil {
		a.fail(w, r, err)
		return
	}
	if strings.TrimSpace(req.VersionID) == "" {
		writeError(w, r, http.StatusUnprocessableEntity, codeValidationFailed, "request validation failed",
			[]errorDetail{{Code: workflow.CodeRequired, Path: "/version_id", Message: "version_id is required"}})
		return
	}
	wf, err := a.deps.Workflows.Publish(r.Context(), actor, r.PathValue("workflowID"), req.VersionID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newWorkflowResponse(wf))
}

// handleTransition atiende pause, resume y archive: sin body, solo cambian
// el estado y devuelven el workflow actualizado. apply es una expresión de
// método (WorkflowAuthoring.Pause): se aplica a a.deps.Workflows en cada
// request, sin evaluar la dependencia al registrar la ruta.
func (a *api) handleTransition(apply func(WorkflowAuthoring, context.Context, authoring.Actor, string) (*workflow.Workflow, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, err := actorFrom(r)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		wf, err := apply(a.deps.Workflows, r.Context(), actor, r.PathValue("workflowID"))
		if err != nil {
			a.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, newWorkflowResponse(wf))
	}
}

// actorFrom arma el actor con el usuario del token y el workspace del header.
// Solo se usa en handlers envueltos por requireAuth.
func actorFrom(r *http.Request) (authoring.Actor, error) {
	workspaceID := strings.TrimSpace(r.Header.Get(workspaceHeader))
	if workspaceID == "" {
		return authoring.Actor{}, errorf(http.StatusBadRequest, codeMissingWorkspace,
			"the "+workspaceHeader+" header is required")
	}
	return authoring.Actor{UserID: sessionFrom(r.Context()).UserID, WorkspaceID: workspaceID}, nil
}
