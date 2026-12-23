package execution

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"strings"
	"unicode/utf8"

	domain "github.com/Juampi095/Orkestria/backend/internal/domain/execution"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

// MaxHTTPResponseBytes es el máximo body de respuesta de un action.http (spec
// §5.6). El cliente deja de leer al pasarlo.
const MaxHTTPResponseBytes = 1 << 20

// maxHTTPRequestBytes acota el body que manda un action.http. La spec no lo
// fija: el mismo límite que la respuesta alcanza para cualquier payload que
// pueda armar un workflow y evita usar el motor para mandar volúmenes grandes.
const maxHTTPRequestBytes = 1 << 20

// userAgent identifica a Orkestria ante el servidor si el nodo no pone uno.
const userAgent = "Orkestria-Workflow/1.0"

// Errores que devuelve un HTTPClient, para clasificar el fallo del nodo.
// Cualquier otro error de Do se trata como una falla de conexión.
var (
	ErrHTTPDestinationBlocked = errors.New("http destination is not allowed")
	ErrHTTPResponseTooLarge   = errors.New("http response body is too large")
	ErrHTTPTimeout            = errors.New("http request timed out")
	ErrHTTPHostNotFound       = errors.New("http host could not be resolved")
	ErrHTTPTLS                = errors.New("http TLS handshake or certificate failed")
)

// HTTPClient manda el request de un action.http (lo implementa
// adapters/egress, con la protección SSRF). Do lee el body entero, como
// máximo MaxHTTPResponseBytes; si es más largo devuelve
// ErrHTTPResponseTooLarge. No sigue redirects: un 3xx vuelve como respuesta.
type HTTPClient interface {
	Do(ctx context.Context, req OutboundRequest) (OutboundResponse, error)
}

type OutboundRequest struct {
	Method  string
	URL     string
	Headers map[string]string
	Body    []byte
}

// OutboundResponse lleva los headers con nombres canónicos (Content-Type).
type OutboundResponse struct {
	StatusCode int
	Headers    map[string][]string
	Body       []byte
}

// Códigos de error de un action.http.
const (
	CodeHTTPDestinationBlocked = "http_destination_blocked"
	CodeHTTPTimeout            = "http_timeout"
	CodeHTTPConnectionFailed   = "http_connection_failed"
	CodeHTTPTLSFailed          = "http_tls_failed"
	CodeHTTPRequestTooLarge    = "http_request_too_large"
	CodeHTTPResponseTooLarge   = "http_response_too_large"
	CodeHTTPRedirect           = "http_redirect"
	CodeHTTPStatus             = "http_status"
	CodeHTTPInvalidResponse    = "http_invalid_response"
)

// retryableStatuses son los códigos que indican un problema pasajero del
// servidor o de la red (spec §4.4: 429 y algunos 5xx). Un 500 o un 4xx se
// repetirían igual: fallan sin reintento.
var retryableStatuses = map[int]bool{408: true, 429: true, 502: true, 503: true, 504: true}

// outputHeaders son los headers de la respuesta que pasan a la salida del
// nodo. Una lista cerrada deja afuera Set-Cookie y cualquier dato de sesión.
var outputHeaders = []string{"Content-Type", "Content-Length", "Etag", "Location", "Retry-After", "X-Request-Id"}

// maxBodyExcerpt acota cuánto del body de una respuesta fallida queda en el
// error: suele traer el motivo ("missing field email"), pero el historial no
// es lugar para respuestas enteras.
const maxBodyExcerpt = 256

// runHTTP ejecuta un action.http. La entrada guardada es el request tal como
// se mandó, también cuando falla: es lo primero que hace falta para depurarlo.
func (e *Engine) runHTTP(ctx context.Context, c domain.Claim, node workflow.Node, out workflow.Outputs) (nodeResult, error) {
	req, err := workflow.EvaluateHTTPRequest(node.Config, out)
	if err != nil {
		return nodeResult{}, evaluationFailure(err)
	}
	outbound, input, err := buildOutbound(req, c.NodeExecutionID)
	if err != nil {
		return nodeResult{input: input}, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()
	resp, err := e.deps.HTTP.Do(reqCtx, outbound)
	if err != nil {
		// Si se cortó el contexto del nodo (cancelación de la ejecución,
		// apagado del worker o el límite del motor), el fallo no es del
		// servidor: no se registra como error del nodo, que con un POST sería
		// definitivo. El motor decide según la causa.
		if ctx.Err() != nil {
			return nodeResult{input: input}, fmt.Errorf("http request interrupted: %w", ctx.Err())
		}
		nodeErr := transportFailure(req.Method, err)
		// El historial lleva un mensaje genérico; la causa (la IP resuelta y
		// el motivo del bloqueo, el error de DNS o de TLS) va al log, que es
		// del operador.
		e.deps.Logger.WarnContext(ctx, "action.http request failed",
			slog.String("execution_id", c.Execution.ID),
			slog.String("node_id", c.NodeID),
			slog.String("node_execution_id", c.NodeExecutionID),
			slog.Int("attempt", c.Attempt),
			slog.String("error_code", nodeErr.Code),
			slog.Any("error", err))
		return nodeResult{input: input}, nodeErr
	}
	output, nodeErr := responseOutput(req.Method, resp)
	if nodeErr != nil {
		return nodeResult{input: input}, nodeErr
	}
	return nodeResult{input: input, output: output, port: workflow.PortNext}, nil
}

// buildOutbound arma el request: el body como JSON, los headers por defecto
// que el nodo no puso y la idempotency key, que es el id del NodeExecution
// (spec §5.5): es la misma en cada reintento, así el servidor puede
// reconocer una repetición.
//
// Devuelve un *domain.NodeError si el request no se puede mandar, u otro
// error si falla algo que no depende del usuario.
func buildOutbound(req workflow.HTTPRequest, nodeExecutionID string) (OutboundRequest, map[string]any, error) {
	headers := make(map[string]string, len(req.Headers)+3)
	for name, value := range req.Headers {
		headers[name] = value
	}
	input := map[string]any{"method": req.Method, "url": req.URL, "headers": headers}
	outbound := OutboundRequest{Method: req.Method, URL: req.URL, Headers: headers}
	if req.HasBody {
		// Los valores vienen de JSON ya decodificado: no fallar acá es un
		// invariante, y si se rompe es una falla interna.
		body, err := json.Marshal(req.Body)
		if err != nil {
			return OutboundRequest{}, input, fmt.Errorf("encode request body: %w", err)
		}
		if len(body) > maxHTTPRequestBytes {
			return OutboundRequest{}, input, domain.PermanentError(CodeHTTPRequestTooLarge,
				"the request body is %d bytes; the maximum is %d", len(body), maxHTTPRequestBytes)
		}
		outbound.Body = body
		input["body"] = req.Body
		setDefaultHeader(headers, "Content-Type", "application/json")
	}
	setDefaultHeader(headers, "User-Agent", userAgent)
	headers["Idempotency-Key"] = nodeExecutionID
	return outbound, input, nil
}

func setDefaultHeader(headers map[string]string, name, value string) {
	for existing := range headers {
		if strings.EqualFold(existing, name) {
			return
		}
	}
	headers[name] = value
}

// idempotent: repetir el request no cambia el resultado (RFC 9110 §9.2.2).
// POST y PATCH no lo son: si falló de forma ambigua, el servidor puede haberlo
// aplicado, así que no se reintentan (spec §4.4).
func idempotent(method string) bool {
	return method == "GET" || method == "PUT" || method == "DELETE"
}

// transient es un fallo pasajero: se reintenta si el método es idempotente.
func transient(method, code, message string, details map[string]any) *domain.NodeError {
	var err *domain.NodeError
	if idempotent(method) {
		err = domain.RetryableError(code, "%s", message)
	} else {
		err = domain.PermanentError(code, "%s; a %s is not retried because it may already have taken effect", message, method)
	}
	err.Details = details
	return err
}

// transportFailure clasifica un error de HTTPClient.Do. Los mensajes no
// repiten el error de red: puede nombrar IPs internas que resolvió el DNS.
func transportFailure(method string, err error) *domain.NodeError {
	switch {
	case errors.Is(err, ErrHTTPDestinationBlocked):
		return domain.PermanentError(CodeHTTPDestinationBlocked,
			"the destination is not allowed: only public addresses on ports 80, 443, 8080 and 8443 can be called")
	case errors.Is(err, ErrHTTPResponseTooLarge):
		return domain.PermanentError(CodeHTTPResponseTooLarge, "the response body exceeds %d bytes", MaxHTTPResponseBytes)
	case errors.Is(err, ErrHTTPTLS):
		return domain.PermanentError(CodeHTTPTLSFailed, "the TLS connection failed (for example, an invalid certificate)")
	case errors.Is(err, ErrHTTPTimeout):
		return transient(method, CodeHTTPTimeout, "the request did not finish within its timeout", nil)
	case errors.Is(err, ErrHTTPHostNotFound):
		return transient(method, CodeHTTPConnectionFailed, "the host name could not be resolved", nil)
	default:
		return transient(method, CodeHTTPConnectionFailed, "the connection to the server failed", nil)
	}
}

// responseOutput convierte la respuesta en la salida del nodo (spec §4.4) o
// en el error del nodo si no es 2xx (decisión D6).
func responseOutput(method string, resp OutboundResponse) (map[string]any, *domain.NodeError) {
	status := resp.StatusCode
	details := map[string]any{"status_code": status}
	if excerpt := bodyExcerpt(resp.Body); excerpt != "" {
		details["body_excerpt"] = excerpt
	}
	switch {
	case status >= 200 && status < 300:
	case status >= 300 && status < 400:
		err := domain.PermanentError(CodeHTTPRedirect, "the server answered with a redirect (%d), which is not followed", status)
		err.Details = details
		return nil, err
	case retryableStatuses[status]:
		return nil, transient(method, CodeHTTPStatus, fmt.Sprintf("the server answered %d", status), details)
	default:
		err := domain.PermanentError(CodeHTTPStatus, "the server answered %d", status)
		err.Details = details
		return nil, err
	}

	body, nodeErr := decodeResponseBody(resp)
	if nodeErr != nil {
		return nil, nodeErr
	}
	headers := map[string]any{}
	for _, name := range outputHeaders {
		if values := resp.Headers[name]; len(values) > 0 {
			headers[strings.ToLower(name)] = values[0]
		}
	}
	return map[string]any{"status_code": status, "headers": headers, "body": body}, nil
}

// decodeResponseBody interpreta el body según su Content-Type: JSON si lo
// declara, texto si no. Todo queda guardado tal cual en jsonb, así que pasa
// por las mismas reglas que un payload (workflow.CheckStorableJSON). Un body
// binario no tiene representación JSON útil: falla en vez de guardarse roto.
func decodeResponseBody(resp OutboundResponse) (any, *domain.NodeError) {
	if len(resp.Body) == 0 {
		return nil, nil
	}
	if isJSONMediaType(first(resp.Headers["Content-Type"])) {
		if !json.Valid(resp.Body) {
			return nil, domain.PermanentError(CodeHTTPInvalidResponse, "the response declares JSON but its body is not valid JSON")
		}
		if problem := workflow.CheckStorableJSON(resp.Body); problem != nil {
			return nil, domain.PermanentError(CodeHTTPInvalidResponse, "the JSON response %s", problem.Reason)
		}
		v, err := workflow.DecodeValue(resp.Body)
		if err != nil {
			return nil, domain.PermanentError(CodeHTTPInvalidResponse, "the response declares JSON but its body is not valid JSON")
		}
		return v, nil
	}
	if !utf8.Valid(resp.Body) || strings.ContainsRune(string(resp.Body), 0) {
		return nil, domain.PermanentError(CodeHTTPInvalidResponse, "the response body is binary or not UTF-8 text, which is not supported")
	}
	return string(resp.Body), nil
}

func isJSONMediaType(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	return err == nil && (mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"))
}

func first(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

// bodyExcerpt es el comienzo del body como texto válido: se descartan los
// bytes que no son UTF-8 (incluido un carácter cortado al truncar) y los NUL,
// que jsonb no acepta.
func bodyExcerpt(body []byte) string {
	if len(body) > maxBodyExcerpt {
		body = body[:maxBodyExcerpt]
	}
	return strings.ReplaceAll(strings.ToValidUTF8(string(body), ""), "\x00", "")
}
