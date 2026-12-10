package httpapi

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/Juampi095/Orkestria/backend/internal/application/auth"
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
// al campo afectado del body.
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
// detalle va solo al log, porque puede incluir información interna.
func (a *api) fail(w http.ResponseWriter, r *http.Request, err error) {
	var reqErr *requestError
	switch {
	case errors.As(err, &reqErr):
		writeError(w, r, reqErr.status, reqErr.code, reqErr.message, nil)
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, r, http.StatusUnauthorized, codeInvalidCredentials, "invalid email or password", nil)
	case errors.Is(err, auth.ErrInvalidToken):
		writeError(w, r, http.StatusUnauthorized, codeInvalidToken, "invalid or expired token", nil)
	default:
		a.logger.ErrorContext(r.Context(), "request failed",
			slog.String("request_id", requestIDFrom(r.Context())),
			slog.Any("error", err))
		writeError(w, r, http.StatusInternalServerError, codeInternal, "internal server error", nil)
	}
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string, details []errorDetail) {
	writeJSON(w, status, errorEnvelope{Error: errorBody{
		Code:      code,
		Message:   message,
		RequestID: requestIDFrom(r.Context()),
		Details:   details,
	}})
}
