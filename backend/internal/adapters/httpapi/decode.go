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

	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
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
// por un tipo de Go. encoding/json acepta cosas que PostgreSQL rechaza, y eso
// no debe terminar en un 500: UTF-8 inválido, el carácter NUL (\u0000) en un
// texto o una clave, un escape \uD800–\uDFFF sin su pareja y números fuera
// del rango de numeric. Los números se acotan además al rango soportado
// (workflow.SupportedNumber): un exponente enorme ocupa pocos bytes en el
// request pero miles de dígitos en cada lectura. raw ya es JSON válido; what
// nombra el valor en el mensaje ("payload", "request body").
func checkStorableJSON(raw []byte, what string) error {
	if !utf8.Valid(raw) {
		return invalidJSON(what + " must be valid UTF-8")
	}
	if hasLoneSurrogate(raw) {
		return invalidJSON(what + " must not contain unpaired UTF-16 surrogate escapes")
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
		switch v := tok.(type) {
		case string: // Token devuelve como string tanto los textos como las claves.
			if strings.ContainsRune(v, 0) {
				return invalidJSON(what + " must not contain NUL characters")
			}
		case json.Number:
			if !workflow.SupportedNumber(v.String()) {
				return invalidJSON(what + " contains a number outside the supported range (magnitude 1e-1000 to 1e1000, at most 100 characters)")
			}
		}
	}
}

// hasLoneSurrogate busca escapes \uXXXX de un surrogate UTF-16 sin pareja.
// encoding/json los convierte en U+FFFD, así que no se ven en los tokens; hay
// que mirar el texto. En un JSON válido toda barra invertida abre un escape
// dentro de un string, por eso alcanza con recorrer los escapes.
func hasLoneSurrogate(raw []byte) bool {
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		i++ // el carácter escapado
		if raw[i] != 'u' {
			continue
		}
		r := hexRune(raw[i+1 : i+5])
		i += 4
		switch {
		case r >= 0xDC00 && r <= 0xDFFF: // low sin high delante
			return true
		case r >= 0xD800 && r <= 0xDBFF:
			if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return true
			}
			if low := hexRune(raw[i+3 : i+7]); low < 0xDC00 || low > 0xDFFF {
				return true
			}
			i += 6
		}
	}
	return false
}

// hexRune decodifica 4 dígitos hexadecimales ya validados por el parser JSON.
func hexRune(digits []byte) rune {
	var r rune
	for _, c := range digits {
		r <<= 4
		switch {
		case c >= '0' && c <= '9':
			r |= rune(c - '0')
		case c >= 'a' && c <= 'f':
			r |= rune(c - 'a' + 10)
		default:
			r |= rune(c - 'A' + 10)
		}
	}
	return r
}

func invalidJSON(message string) error {
	return errorf(http.StatusBadRequest, codeInvalidJSON, message)
}
