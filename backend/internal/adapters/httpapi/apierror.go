package httpapi

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/Juampi095/Orkestria/backend/internal/application/auth"
	"github.com/Juampi095/Orkestria/backend/internal/application/authoring"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

// Códigos de error estables del API (spec §8). Son parte del contrato: el
// frontend decide qué mostrar según el código, no según el mensaje.
const (
	codeInternal           = "internal_error"
	codeInvalidJSON        = "invalid_json"
	codeBodyTooLarge       = "body_too_large"
	codeBadRequest         = "bad_request"
	codeUnauthenticated    = "unauthenticated"
	codeInvalidToken       = "invalid_token"
	codeInvalidCredentials = "invalid_credentials"
	codeRateLimited        = "rate_limited"
	codeServerBusy         = "server_busy"
	codeMissingWorkspace   = "missing_workspace"
	codeInvalidCursor      = "invalid_cursor"
	codeForbidden          = "forbidden"
	codeValidationFailed   = "validation_failed"
	codeWorkflowNotFound   = "workflow_not_found"
	codeVersionNotFound    = "version_not_found"
	codeInvalidTransition  = "invalid_transition"
	codeWorkflowArchived   = "workflow_archived"
	codeNotFound           = "not_found"
	codeMethodNotAllowed   = "method_not_allowed"
)

// errorEnvelope es la forma de toda respuesta de error del API.
type errorEnvelope struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code      string        `json:"code"`
	Message   string        `json:"message"`
	RequestID string        `json:"request_id,omitempty"`
	Details   []errorDetail `json:"details,omitempty"`
}

// errorDetail ubica un problema puntual. Path es un JSON Pointer (RFC 6901)
// al campo afectado del body; al publicar, a la definición de la versión.
type errorDetail struct {
	Code    string `json:"code"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
}

// requestError es un error del cliente que ya sabe cómo responderse. El
// mensaje se muestra tal cual, así que nunca lleva detalles internos.
type requestError struct {
	status  int
	code    string
	message string
}

func (e *requestError) Error() string { return e.message }

func errorf(status int, code, message string) error {
	return &requestError{status: status, code: code, message: message}
}

// fail traduce un error a su respuesta. Lo que no se reconoce es un 500: el
// detalle va solo al log, porque puede incluir información interna. Los
// mensajes son fijos y no err.Error(): los repositorios envuelven los errores
// del dominio con contexto interno ("update workflow: ...").
func (a *api) fail(w http.ResponseWriter, r *http.Request, err error) {
	var (
		reqErr        *requestError
		validationErr *workflow.ValidationError
	)
	switch {
	case errors.As(err, &reqErr):
		writeError(w, r, reqErr.status, reqErr.code, reqErr.message, nil)
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, r, http.StatusUnauthorized, codeInvalidCredentials, "invalid email or password", nil)
	case errors.Is(err, auth.ErrInvalidToken):
		// RFC 6750 §3: todo 401 por token inválido lleva el desafío, también
		// cuando lo detecta el caso de uso (usuario deshabilitado, sesión vencida).
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		writeError(w, r, http.StatusUnauthorized, codeInvalidToken, "invalid or expired token", nil)
	case errors.Is(err, authoring.ErrForbidden):
		writeError(w, r, http.StatusForbidden, codeForbidden, "you do not have access to this workspace or operation", nil)
	case errors.As(err, &validationErr):
		writeError(w, r, http.StatusUnprocessableEntity, codeValidationFailed, "validation failed", problemDetails(validationErr))
	case errors.Is(err, workflow.ErrWorkflowNotFound):
		writeError(w, r, http.StatusNotFound, codeWorkflowNotFound, "workflow not found", nil)
	// Una versión de otro workflow se trata como inexistente, igual que un
	// recurso de otro workspace.
	case errors.Is(err, workflow.ErrVersionNotFound), errors.Is(err, workflow.ErrVersionNotInWorkflow):
		writeError(w, r, http.StatusNotFound, codeVersionNotFound, "workflow version not found", nil)
	// Guardar una versión de un workflow archivado; las transiciones sobre uno
	// archivado devuelven ErrInvalidTransition.
	case errors.Is(err, workflow.ErrWorkflowArchived):
		writeError(w, r, http.StatusConflict, codeWorkflowArchived, "the workflow is archived and read-only", nil)
	case errors.Is(err, workflow.ErrInvalidTransition):
		writeError(w, r, http.StatusConflict, codeInvalidTransition, "the workflow's current status does not allow this operation", nil)
	default:
		a.logger.ErrorContext(r.Context(), "request failed",
			slog.String("request_id", requestIDFrom(r.Context())),
			slog.Any("error", err))
		writeError(w, r, http.StatusInternalServerError, codeInternal, "internal server error", nil)
	}
}

func problemDetails(err *workflow.ValidationError) []errorDetail {
	details := make([]errorDetail, len(err.Problems))
	for i, p := range err.Problems {
		details[i] = errorDetail{Code: p.Code, Path: p.Path, Message: p.Message}
	}
	return details
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string, details []errorDetail) {
	writeJSON(w, status, errorEnvelope{Error: errorBody{
		Code:      code,
		Message:   message,
		RequestID: requestIDFrom(r.Context()),
		Details:   details,
	}})
}
