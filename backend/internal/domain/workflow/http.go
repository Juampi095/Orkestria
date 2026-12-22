package workflow

import (
	"encoding/json"
	"maps"
	"slices"
	"time"
)

// DefaultHTTPTimeout es el timeout de un action.http sin timeout_ms (spec §4.4).
const DefaultHTTPTimeout = 10 * time.Second

// EvalCodeInvalidHeaderValue: un header resolvió a un texto que no puede ir en
// HTTP (saltos de línea u otros caracteres de control). Sin este chequeo el
// cliente HTTP lo rechazaría como si fuera un error de red.
const EvalCodeInvalidHeaderValue = "invalid_header_value"

// HTTPRequest es un action.http con sus expresiones resueltas.
type HTTPRequest struct {
	Method string
	URL    string
	// Headers con el nombre tal como está en la config. Un header que resolvió
	// a null no se manda: así un campo opcional ausente no produce "null".
	Headers map[string]string
	// Body es el valor a mandar como JSON; HasBody distingue "sin body" de un
	// body que resolvió a null.
	Body    any
	HasBody bool
	Timeout time.Duration
}

// EvaluateHTTPRequest resuelve la config de un action.http con las salidas de
// los nodos anteriores. Los valores de los headers se convierten a texto como
// en concat (números y booleanos sí; objetos y arrays, error).
func EvaluateHTTPRequest(config json.RawMessage, out Outputs) (HTTPRequest, error) {
	var c httpConfig
	if err := decodeNodeConfig(config, &c); err != nil {
		return HTTPRequest{}, err
	}
	req := HTTPRequest{Method: c.Method, URL: c.URL, Headers: map[string]string{}, Timeout: DefaultHTTPTimeout}
	if c.TimeoutMS != nil {
		req.Timeout = time.Duration(*c.TimeoutMS) * time.Millisecond
	}
	for _, name := range slices.Sorted(maps.Keys(c.Headers)) {
		path := "/headers/" + escapePointerToken(name)
		v, err := c.Headers[name].Evaluate(path, out)
		if err != nil {
			return HTTPRequest{}, err
		}
		if v == nil {
			continue
		}
		s, err := scalarString(path, "header", v)
		if err != nil {
			return HTTPRequest{}, err
		}
		if !validHeaderValue(s) {
			return HTTPRequest{}, evalError(EvalCodeInvalidHeaderValue, path,
				"header %q must not contain line breaks or control characters", name)
		}
		req.Headers[name] = s
	}
	if c.Body != nil {
		v, err := c.Body.Evaluate("/body", out)
		if err != nil {
			return HTTPRequest{}, err
		}
		req.Body, req.HasBody = v, true
	}
	return req, nil
}

// validHeaderValue aplica RFC 9110 §5.5: sin caracteres de control salvo el
// tabulador. Un salto de línea permitiría inyectar headers.
func validHeaderValue(s string) bool {
	for _, r := range s {
		if (r < 0x20 && r != '\t') || r == 0x7f {
			return false
		}
	}
	return true
}

// MaxAttemptsOverride devuelve retry_policy.max_attempts de un action.http
// (ok = true) o ok = false si el nodo no cambia los intentos: el valor por
// defecto es parte de la política de reintentos del motor, no del grafo.
func (n Node) MaxAttemptsOverride() (int, bool) {
	if n.Type != NodeActionHTTP {
		return 0, false
	}
	var c httpConfig
	if err := decodeStrict(n.Config, &c); err != nil || c.RetryPolicy == nil {
		return 0, false
	}
	return c.RetryPolicy.MaxAttempts, true
}
