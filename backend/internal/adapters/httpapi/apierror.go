package httpapi

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/Juampi095/Orkestria/backend/internal/application/auth"
	"github.com/Juampi095/Orkestria/backend/internal/application/authoring"
	appexec "github.com/Juampi095/Orkestria/backend/internal/application/execution"
	domain "github.com/Juampi095/Orkestria/backend/internal/domain/execution"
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
	codeExecutionNotFound  = "execution_not_found"
	codeExecutionFinished  = "execution_finished"
	codeWorkflowNotActive  = "workflow_not_active"
	codeTriggerMismatch    = "trigger_mismatch"
	codeWebhookNotFound    = "webhook_not_found"
	codeInvalidIdemKey     = "invalid_idempotency_key"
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
	case errors.Is(err, authoring.ErrForbidden), errors.Is(err, appexec.ErrForbidden):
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
	case errors.Is(err, domain.ErrWorkflowNotActive):
		writeError(w, r, http.StatusConflict, codeWorkflowNotActive, "only an active workflow can run; this one is a draft, paused or archived", nil)
	// La versión publicada empieza con otro trigger: una corrida manual de un
	// workflow de webhook, o un request al webhook de uno manual.
	case errors.Is(err, appexec.ErrTriggerNotManual), errors.Is(err, appexec.ErrTriggerNotWebhook):
		writeError(w, r, http.StatusConflict, codeTriggerMismatch, "the published version does not start with this kind of trigger", nil)
	case errors.Is(err, appexec.ErrInvalidStatusFilter):
		writeError(w, r, http.StatusBadRequest, codeBadRequest,
			"status must be one of QUEUED, RUNNING, CANCEL_REQUESTED, SUCCEEDED, FAILED, CANCELLED", nil)
	case errors.Is(err, domain.ErrExecutionNotFound):
		writeError(w, r, http.StatusNotFound, codeExecutionNotFound, "execution not found", nil)
	case errors.Is(err, domain.ErrExecutionFinished):
		writeError(w, r, http.StatusConflict, codeExecutionFinished, "the execution already finished", nil)
	// Un public_id desconocido, un webhook deshabilitado y un secreto ausente
	// o incorrecto responden igual (decisión D8); también un workflow que
	// todavía no tiene webhook.
	case errors.Is(err, domain.ErrWebhookNotFound):
		writeError(w, r, http.StatusNotFound, codeWebhookNotFound, "webhook not found", nil)
	case errors.Is(err, appexec.ErrInvalidIdempotencyKey):
		writeError(w, r, http.StatusBadRequest, codeInvalidIdemKey, "Idempotency-Key must be 1 to 255 characters of valid UTF-8", nil)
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
