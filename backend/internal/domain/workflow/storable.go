package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"unicode/utf8"
)

// Lo que encoding/json acepta y el tipo jsonb de PostgreSQL rechaza. Todo JSON
// que se guarda tal cual (la config de un nodo, un payload, el body de un
// webhook, la respuesta de un action.http) pasa por estas reglas: si no, el
// error aparecería recién al insertar, como un fallo interno sin explicación.
// Los motivos completan una frase cuyo sujeto pone quien llama ("payload must
// be valid UTF-8").
const (
	reasonInvalidUTF8 = "must be valid UTF-8"
	reasonSurrogate   = "must not contain unpaired UTF-16 surrogate escapes"
	reasonNUL         = "must not contain NUL characters"
	reasonNumber      = "contains a number outside the supported range (magnitude 1e-1000 to 1e1000, at most 100 characters)"
	reasonInvalidJSON = "must be valid JSON"
)

// UnstorableJSON describe el primer valor de un JSON que no se puede guardar.
// Path es un JSON Pointer al valor, vacío cuando el problema es de la
// codificación del texto entero.
type UnstorableJSON struct {
	Path   string
	Reason string
}

// CheckStorableJSON devuelve nil si raw, que tiene que ser JSON válido, se
// puede guardar en jsonb, o el primer problema encontrado. Los números se
// acotan además al rango soportado (SupportedNumber): un exponente enorme ocupa
// pocos bytes en la entrada pero miles de dígitos en cada lectura.
func CheckStorableJSON(raw []byte) *UnstorableJSON {
	if reason := encodingProblem(raw); reason != "" {
		return &UnstorableJSON{Reason: reason}
	}
	doc, err := decodeWithNumbers(raw)
	if err != nil {
		return &UnstorableJSON{Reason: reasonInvalidJSON}
	}
	var first *UnstorableJSON
	walkUnstorable(doc, "", func(path, reason string) bool {
		first = &UnstorableJSON{Path: path, Reason: reason}
		return false
	})
	return first
}

// encodingProblem revisa el texto crudo: lo que encoding/json reemplaza en
// silencio por U+FFFD al decodificar y por eso no se ve en los valores.
func encodingProblem(raw []byte) string {
	if !utf8.Valid(raw) {
		return reasonInvalidUTF8
	}
	if hasLoneSurrogate(raw) {
		return reasonSurrogate
	}
	return ""
}

// decodeWithNumbers decodifica sin pasar los números por float64: con
// float64, uno fuera de su rango (1e400) fallaría acá aunque jsonb lo acepta,
// y el error de encoding/json nombra tipos de Go.
func decodeWithNumbers(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("decode JSON: %w", err)
	}
	return doc, nil
}

// walkUnstorable recorre un valor decodificado con decodeWithNumbers y llama
// a report con cada texto, clave o número que jsonb no acepta. Para cuando
// report devuelve false. Las claves se recorren ordenadas para que el orden
// de los problemas sea estable.
func walkUnstorable(v any, path string, report func(path, reason string) bool) bool {
	switch t := v.(type) {
	case string:
		if containsNUL(t) {
			return report(path, reasonNUL)
		}
	case json.Number:
		if !SupportedNumber(t.String()) {
			return report(path, reasonNumber)
		}
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(t)) {
			childPath := path + "/" + escapePointerToken(key)
			if containsNUL(key) {
				if !report(childPath, reasonNUL) {
					return false
				}
				continue
			}
			if !walkUnstorable(t[key], childPath, report) {
				return false
			}
		}
	case []any:
		for i, item := range t {
			if !walkUnstorable(item, fmt.Sprintf("%s/%d", path, i), report) {
				return false
			}
		}
	}
	return true
}

// hasLoneSurrogate busca escapes \uXXXX de un surrogate UTF-16 sin pareja.
// encoding/json los convierte en U+FFFD, así que no se ven en los valores; hay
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
