package httpapi

import (
	"net/http"
)

// Códigos de error estables del API (spec §8). Son parte del contrato: el
// frontend decide qué mostrar según el código, no según el mensaje.
const (
	codeInternal     = "internal_error"
	codeInvalidJSON  = "invalid_json"
	codeBodyTooLarge = "body_too_large"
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

func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string, details []errorDetail) {
	writeJSON(w, status, errorEnvelope{Error: errorBody{
		Code:      code,
		Message:   message,
		RequestID: requestIDFrom(r.Context()),
		Details:   details,
	}})
}
