package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"
)

// decodeJSON lee un único objeto JSON del body en dst. El límite se aplica
// mientras se lee, antes de decodificar: así un body enorme o muy anidado se
// corta sin cargarlo entero en memoria. Los errores son *requestError con
// mensajes pensados para el cliente: nunca exponen nombres de tipos de Go.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	dec.DisallowUnknownFields()

	if err := dec.Decode(dst); err != nil {
		return decodeError(err, maxBytes)
	}
	// Un segundo valor después del objeto ("{}{}" o basura al final) indica un
	// cliente roto: mejor rechazarlo que ignorar en silencio parte del body.
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return decodeError(err, maxBytes)
		}
		return invalidJSON("request body must contain a single JSON object")
	}
	return nil
}

func decodeError(err error, maxBytes int64) error {
	var (
		syntaxErr *json.SyntaxError
		typeErr   *json.UnmarshalTypeError
		tooLarge  *http.MaxBytesError
	)
	switch {
	case errors.As(err, &tooLarge):
		return errorf(http.StatusRequestEntityTooLarge, codeBodyTooLarge,
			fmt.Sprintf("request body must not exceed %d bytes", maxBytes))
	case errors.Is(err, io.EOF):
		return invalidJSON("request body is required")
	case errors.As(err, &syntaxErr):
		return invalidJSON(fmt.Sprintf("malformed JSON at byte %d", syntaxErr.Offset))
	case errors.Is(err, io.ErrUnexpectedEOF):
		return invalidJSON("malformed JSON: unexpected end of body")
	case errors.As(err, &typeErr):
		// typeErr.Type es el tipo de Go destino: no se expone, solo el campo y
		// el tipo JSON recibido.
		if typeErr.Field == "" {
			return invalidJSON("request body must be a JSON object")
		}
		return invalidJSON(fmt.Sprintf("field %q has the wrong type (got %s)", typeErr.Field, typeErr.Value))
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		// encoding/json no exporta un tipo para este error; el prefijo es estable.
		return invalidJSON("unknown field " + strings.TrimPrefix(err.Error(), "json: unknown field "))
	default:
		return invalidJSON("malformed JSON")
	}
}

// checkStorableJSON valida un JSON que se guarda tal cual (jsonb) sin pasar
// por un tipo de Go: tiene que ser UTF-8 válido y no contener el carácter
// NUL (\u0000) en ningún texto ni clave. encoding/json acepta los dos, pero
// PostgreSQL los rechaza, y eso no debe terminar en un 500. raw ya es JSON
// válido; what nombra el valor en el mensaje ("payload", "request body").
func checkStorableJSON(raw []byte, what string) error {
	if !utf8.Valid(raw) {
		return invalidJSON(what + " must be valid UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	// Sin UseNumber, un número fuera del rango de float64 (1e400) fallaría
	// acá aunque jsonb lo acepta.
	dec.UseNumber()
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return invalidJSON(what + " must be valid JSON")
		}
		// Token devuelve como string tanto los textos como las claves.
		if s, ok := tok.(string); ok && strings.ContainsRune(s, 0) {
			return invalidJSON(what + " must not contain NUL characters")
		}
	}
}

func invalidJSON(message string) error {
	return errorf(http.StatusBadRequest, codeInvalidJSON, message)
}
