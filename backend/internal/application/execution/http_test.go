package execution

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	domain "github.com/Juampi095/Orkestria/backend/internal/domain/execution"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

func jsonResponse(status int, body string) OutboundResponse {
	return OutboundResponse{
		StatusCode: status,
		Headers:    map[string][]string{"Content-Type": {"application/json; charset=utf-8"}},
		Body:       []byte(body),
	}
}

func TestRunHTTPSendsTheRequestAndRecordsTheResponse(t *testing.T) {
	f := newEngineFixture(t, "post", 1)
	f.http.resp = OutboundResponse{
		StatusCode: 201,
		Headers: map[string][]string{
			"Content-Type": {"application/json"},
			"Location":     {"/leads/7"},
			"Set-Cookie":   {"session=secret"},
		},
		Body: []byte(`{"id": 7}`),
	}
	if err := f.process(t); err != nil {
		t.Fatalf("ProcessNext: %v", err)
	}

	if len(f.http.requests) != 1 {
		t.Fatalf("requests = %d, want 1", len(f.http.requests))
	}
	got := f.http.requests[0]
	want := OutboundRequest{
		Method: "POST",
		URL:    "https://api.example.com/leads",
		Headers: map[string]string{
			"X-Source":        "manual",
			"Content-Type":    "application/json",
			"User-Agent":      userAgent,
			"Idempotency-Key": "ne-1",
		},
		Body: []byte(`{"email":"  Ana@Example.COM "}`),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("request = %+v (body %s)\nwant %+v (body %s)", got, got.Body, want, want.Body)
	}
	if remaining := time.Until(f.http.deadline); remaining <= 0 || remaining > workflow.DefaultHTTPTimeout {
		t.Errorf("request deadline in %s, want within the default timeout %s", remaining, workflow.DefaultHTTPTimeout)
	}

	done := f.completion(t)
	assertJSON(t, "input", done.Input, `{"method": "POST", "url": "https://api.example.com/leads",
		"headers": {"X-Source": "manual", "Content-Type": "application/json", "User-Agent": "`+userAgent+`", "Idempotency-Key": "ne-1"},
		"body": {"email": "  Ana@Example.COM "}}`)
	// Set-Cookie no está en la lista de headers que pasan a la salida.
	assertJSON(t, "output", done.Output, `{"status_code": 201,
		"headers": {"content-type": "application/json", "location": "/leads/7"}, "body": {"id": 7}}`)
	if done.Next != nil {
		t.Errorf("next = %+v, want none (the node has no edges)", done.Next)
	}
}

func TestRunHTTPKeepsHeadersTheNodeSets(t *testing.T) {
	f := newEngineFixture(t, "fetch", 1)
	if err := f.process(t); err != nil {
		t.Fatalf("ProcessNext: %v", err)
	}
	got := f.http.requests[0]
	// Sin body no se agrega Content-Type, y el que puso el nodo queda tal cual.
	wantHeaders := map[string]string{"Content-Type": "text/plain", "User-Agent": userAgent, "Idempotency-Key": "ne-1"}
	if !reflect.DeepEqual(got.Headers, wantHeaders) || got.Body != nil {
		t.Errorf("request = %+v, want headers %v and no body", got, wantHeaders)
	}
	if remaining := time.Until(f.http.deadline); remaining <= 0 || remaining > 2*time.Second {
		t.Errorf("request deadline in %s, want within timeout_ms (2s)", remaining)
	}
	assertJSON(t, "output", f.completion(t).Output, `{"status_code": 200, "headers": {}, "body": null}`)
}

func TestBuildOutboundDoesNotDuplicateDefaultHeaders(t *testing.T) {
	req := workflow.HTTPRequest{
		Method: "POST", URL: "https://x.example",
		Headers: map[string]string{"content-type": "application/vnd.api+json", "user-agent": "custom"},
		Body:    map[string]any{"a": true}, HasBody: true,
	}
	out, _, err := buildOutbound(req, "ne-9")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"content-type": "application/vnd.api+json", "user-agent": "custom", "Idempotency-Key": "ne-9"}
	if !reflect.DeepEqual(out.Headers, want) {
		t.Errorf("headers = %v, want %v", out.Headers, want)
	}
}

func TestRunHTTPRejectsAnOversizedRequestBody(t *testing.T) {
	f := newEngineFixture(t, "post", 1)
	big := strings.Repeat("a", maxHTTPRequestBytes)
	f.queue.outputs["start"] = json.RawMessage(`{"payload": "` + big + `", "trigger_type": "manual"}`)
	if err := f.process(t); err != nil {
		t.Fatalf("ProcessNext: %v", err)
	}
	if len(f.http.requests) != 0 {
		t.Fatalf("sent %d requests, want none", len(f.http.requests))
	}
	got := f.failure(t)
	if got.Error.Code != CodeHTTPRequestTooLarge || got.Error.Kind != domain.ErrorPermanent || got.RetryAt != nil {
		t.Errorf("failure = %+v, want permanent %s", got, CodeHTTPRequestTooLarge)
	}
	if got.Input == nil {
		t.Error("input not recorded, want the request that could not be sent")
	}
}

func TestRunHTTPEvaluationErrorSendsNothing(t *testing.T) {
	f := newEngineFixture(t, "badheader", 1)
	if err := f.process(t); err != nil {
		t.Fatalf("ProcessNext: %v", err)
	}
	if len(f.http.requests) != 0 {
		t.Fatalf("sent %d requests, want none", len(f.http.requests))
	}
	got := f.failure(t)
	if got.Error.Code != workflow.EvalCodeReferenceUnavailable || !strings.HasPrefix(got.Error.Message, "/headers/X-Bad/node_id: ") {
		t.Errorf("error = %+v, want reference_unavailable at /headers/X-Bad/node_id", got.Error)
	}
}

// Los status no 2xx fallan el nodo; se reintentan solo los pasajeros y solo
// con métodos idempotentes.
func TestRunHTTPClassifiesStatuses(t *testing.T) {
	tests := []struct {
		node      string
		status    int
		wantCode  string
		wantRetry bool
	}{
		{"fetch", 503, CodeHTTPStatus, true},
		{"fetch", 429, CodeHTTPStatus, true},
		{"fetch", 408, CodeHTTPStatus, true},
		{"fetch", 502, CodeHTTPStatus, true},
		{"fetch", 504, CodeHTTPStatus, true},
		{"fetch", 500, CodeHTTPStatus, false},
		{"fetch", 404, CodeHTTPStatus, false},
		{"fetch", 301, CodeHTTPRedirect, false},
		{"post", 503, CodeHTTPStatus, false},
		{"post", 429, CodeHTTPStatus, false},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s %d", tt.node, tt.status), func(t *testing.T) {
			f := newEngineFixture(t, tt.node, 1)
			f.http.resp = jsonResponse(tt.status, `{"error": "missing field email"}`)
			if err := f.process(t); err != nil {
				t.Fatalf("ProcessNext: %v", err)
			}
			got := f.failure(t)
			if got.Error.Code != tt.wantCode || (got.RetryAt != nil) != tt.wantRetry {
				t.Errorf("failure = %+v (retry at %v), want %s with retry %v", got.Error, got.RetryAt, tt.wantCode, tt.wantRetry)
			}
			wantDetails := map[string]any{"status_code": tt.status, "body_excerpt": `{"error": "missing field email"}`}
			if !reflect.DeepEqual(got.Error.Details, wantDetails) {
				t.Errorf("details = %v, want %v", got.Error.Details, wantDetails)
			}
			if got.Input == nil {
				t.Error("input not recorded")
			}
		})
	}
}

func TestRunHTTPHonoursRetryPolicy(t *testing.T) {
	for attempt, wantRetry := range map[int]bool{1: true, 2: false} {
		t.Run(fmt.Sprintf("attempt %d", attempt), func(t *testing.T) {
			f := newEngineFixture(t, "fetch2", attempt)
			f.http.resp = OutboundResponse{StatusCode: 503}
			if err := f.process(t); err != nil {
				t.Fatalf("ProcessNext: %v", err)
			}
			if got := f.failure(t); (got.RetryAt != nil) != wantRetry {
				t.Errorf("retry at %v, want retry %v with max_attempts 2", got.RetryAt, wantRetry)
			}
		})
	}
}

func TestRunHTTPClassifiesTransportErrors(t *testing.T) {
	wrapped := func(port error) error { return fmt.Errorf("%w: dial tcp 10.0.0.1:443: boom", port) }
	tests := []struct {
		name      string
		node      string
		err       error
		wantCode  string
		wantRetry bool
	}{
		{"blocked", "fetch", wrapped(ErrHTTPDestinationBlocked), CodeHTTPDestinationBlocked, false},
		{"response too large", "fetch", ErrHTTPResponseTooLarge, CodeHTTPResponseTooLarge, false},
		{"tls", "fetch", wrapped(ErrHTTPTLS), CodeHTTPTLSFailed, false},
		{"timeout GET", "fetch", wrapped(ErrHTTPTimeout), CodeHTTPTimeout, true},
		{"timeout POST", "post", wrapped(ErrHTTPTimeout), CodeHTTPTimeout, false},
		{"dns GET", "fetch", wrapped(ErrHTTPHostNotFound), CodeHTTPConnectionFailed, true},
		{"connection GET", "fetch", errors.New("connection refused"), CodeHTTPConnectionFailed, true},
		{"connection POST", "post", errors.New("connection reset"), CodeHTTPConnectionFailed, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newEngineFixture(t, tt.node, 1)
			f.http.err = tt.err
			if err := f.process(t); err != nil {
				t.Fatalf("ProcessNext: %v", err)
			}
			got := f.failure(t)
			if got.Error.Code != tt.wantCode || (got.RetryAt != nil) != tt.wantRetry {
				t.Errorf("failure = %+v (retry at %v), want %s with retry %v", got.Error, got.RetryAt, tt.wantCode, tt.wantRetry)
			}
			// El mensaje no repite el error de red, que puede nombrar IPs internas.
			if strings.Contains(got.Error.Message, "10.0.0.1") || strings.Contains(got.Error.Message, "connection re") {
				t.Errorf("message %q leaks the network error", got.Error.Message)
			}
			if tt.node == "post" && !tt.wantRetry && !strings.Contains(got.Error.Message, "not retried") {
				t.Errorf("message %q does not explain why a POST is not retried", got.Error.Message)
			}
		})
	}
}

// Si el apagado del worker corta el request (pasado SHUTDOWN_TIMEOUT), no es
// un fallo del servidor: un POST no debe quedar fallado para siempre por eso.
// Con el contexto del worker cancelado tampoco se puede escribir el resultado:
// el job queda tomado y el reaper lo recupera como lease_expired, un intento
// más (ADR-014).
func TestRunHTTPCutByShutdownIsLeftToTheReaper(t *testing.T) {
	f := newEngineFixture(t, "post", 1)
	ctx, cancel := context.WithCancel(context.Background())
	f.http.do = func(reqCtx context.Context) (OutboundResponse, error) {
		cancel()
		return OutboundResponse{}, reqCtx.Err()
	}
	processed, err := f.engine.ProcessNext(ctx)
	if !processed || err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("ProcessNext = %v, %v; want processed with the cancellation", processed, err)
	}
	if n := len(f.queue.failures) + len(f.queue.completions) + len(f.queue.cancelled); n != 0 {
		t.Errorf("recorded %d results, want none: the node did not fail", n)
	}
}

func TestDecodeResponseBody(t *testing.T) {
	jsonType := map[string][]string{"Content-Type": {"application/json"}}
	tests := []struct {
		name     string
		headers  map[string][]string
		body     string
		want     any
		wantFail bool
	}{
		{"empty", jsonType, "", nil, false},
		{"json object", jsonType, `{"n": 1.5}`, map[string]any{"n": json.Number("1.5")}, false},
		{"json suffix type", map[string][]string{"Content-Type": {"application/problem+json"}}, `"x"`, "x", false},
		{"invalid json", jsonType, `{"n":`, nil, true},
		{"json with NUL", jsonType, `{"s": "a\u0000b"}`, nil, true},
		{"json number out of range", jsonType, `1e5000`, nil, true},
		{"text", map[string][]string{"Content-Type": {"text/plain"}}, "hola", "hola", false},
		{"no content type", nil, "<p>hi</p>", "<p>hi</p>", false},
		{"json body without json type", nil, `{"a": 1}`, `{"a": 1}`, false},
		{"binary", map[string][]string{"Content-Type": {"image/png"}}, "\x89PNG\xff", nil, true},
		{"text with NUL", nil, "a\x00b", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, nodeErr := decodeResponseBody(OutboundResponse{Headers: tt.headers, Body: []byte(tt.body)})
			if tt.wantFail {
				if nodeErr == nil || nodeErr.Code != CodeHTTPInvalidResponse || nodeErr.Kind != domain.ErrorPermanent {
					t.Fatalf("error = %+v, want permanent %s", nodeErr, CodeHTTPInvalidResponse)
				}
				return
			}
			if nodeErr != nil {
				t.Fatalf("unexpected error %+v", nodeErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("body = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestBodyExcerpt(t *testing.T) {
	long := strings.Repeat("a", maxBodyExcerpt-1) + "ñ" // la ñ queda cortada al truncar
	tests := map[string]struct{ body, want string }{
		"short":         {"oops", "oops"},
		"empty":         {"", ""},
		"cut rune":      {long, strings.Repeat("a", maxBodyExcerpt-1)},
		"invalid utf-8": {"a\xffb\x00c", "abc"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := bodyExcerpt([]byte(tt.body)); got != tt.want {
				t.Errorf("bodyExcerpt = %q, want %q", got, tt.want)
			}
		})
	}
}

// Solo se reintenta lo que se puede repetir sin efectos dobles (RFC 9110).
func TestIdempotentMethods(t *testing.T) {
	for method, want := range map[string]bool{"GET": true, "PUT": true, "DELETE": true, "POST": false, "PATCH": false} {
		if got := idempotent(method); got != want {
			t.Errorf("idempotent(%s) = %v, want %v", method, got, want)
		}
	}
}

// waitUntil espera a que cond se cumpla, como mucho un segundo.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// blockUntilCancelled simula un servidor que no responde: el request termina
// solo cuando se corta su contexto. Guarda la causa del corte.
func blockUntilCancelled(cause *error) func(ctx context.Context) (OutboundResponse, error) {
	return func(ctx context.Context) (OutboundResponse, error) {
		select {
		case <-ctx.Done():
			*cause = context.Cause(ctx)
			return OutboundResponse{}, ctx.Err()
		case <-time.After(5 * time.Second):
			return OutboundResponse{}, errors.New("the request was never cut")
		}
	}
}

// Si se pide cancelar la ejecución mientras el request está en vuelo, el
// request se corta y el nodo queda cancelado (no fallado) con el request que
// se llegó a mandar: con un POST, es lo que dice si pudo aplicarse.
func TestRunHTTPIsCutWhenTheExecutionIsCancelled(t *testing.T) {
	f := newEngineFixture(t, "post", 1)
	f.queue.status = func(call int) (domain.Status, error) {
		if call < 3 {
			return domain.StatusRunning, nil
		}
		return domain.StatusCancelRequested, nil
	}
	var cause error
	f.http.do = blockUntilCancelled(&cause)
	if err := f.process(t); err != nil {
		t.Fatalf("ProcessNext: %v", err)
	}

	if !errors.Is(cause, errCancelRequested) {
		t.Errorf("request cut by %v, want the cancellation", cause)
	}
	if len(f.queue.cancelled) != 1 || len(f.queue.completions)+len(f.queue.failures) != 0 {
		t.Fatalf("cancelled %d, completions %d, failures %d; want only the cancellation",
			len(f.queue.cancelled), len(f.queue.completions), len(f.queue.failures))
	}
	assertJSON(t, "input", f.queue.cancelled[0], `{"method": "POST", "url": "https://api.example.com/leads",
		"headers": {"X-Source": "manual", "Content-Type": "application/json", "User-Agent": "`+userAgent+`", "Idempotency-Key": "ne-1"},
		"body": {"email": "  Ana@Example.COM "}}`)
	if reads := f.queue.statusReads(); reads != 3 {
		t.Errorf("status read %d times, want 3 (it stops once it sees the request)", reads)
	}
}

// Una falla al leer el estado no corta el request: el nodo sigue y termina
// bien. Al terminar, la vigilancia se detiene.
func TestRunHTTPKeepsRunningWhenTheStatusCannotBeRead(t *testing.T) {
	f := newEngineFixture(t, "post", 1)
	f.queue.status = func(int) (domain.Status, error) { return "", errBoom }
	f.http.do = func(ctx context.Context) (OutboundResponse, error) {
		waitUntil(t, "the status was read three times", func() bool { return f.queue.statusReads() >= 3 })
		if ctx.Err() != nil {
			return OutboundResponse{}, ctx.Err()
		}
		return jsonResponse(201, `{}`), nil
	}
	if err := f.process(t); err != nil {
		t.Fatalf("ProcessNext: %v", err)
	}
	f.completion(t)

	reads := f.queue.statusReads()
	time.Sleep(10 * f.engine.deps.CancelPoll)
	if after := f.queue.statusReads(); after != reads {
		t.Errorf("status read %d more times after the node finished, want none", after-reads)
	}
}

// Si la respuesta llega aunque ya se pidió cancelar, el nodo terminó: se
// registra su éxito y es Complete el que no sigue con el próximo nodo.
func TestRunHTTPResponseThatArrivesIsRecorded(t *testing.T) {
	f := newEngineFixture(t, "post", 1)
	f.queue.status = func(int) (domain.Status, error) { return domain.StatusCancelRequested, nil }
	f.http.do = func(context.Context) (OutboundResponse, error) {
		waitUntil(t, "the cancellation was seen", func() bool { return f.queue.statusReads() >= 1 })
		return jsonResponse(201, `{"id": 7}`), nil
	}
	if err := f.process(t); err != nil {
		t.Fatalf("ProcessNext: %v", err)
	}
	assertJSON(t, "output", f.completion(t).Output, `{"status_code": 201,
		"headers": {"content-type": "application/json; charset=utf-8"}, "body": {"id": 7}}`)
}

// La causa de un fallo de red va al log del operador, con los ids para
// encontrarlo; el historial lleva solo el mensaje genérico.
func TestRunHTTPLogsTheTransportCause(t *testing.T) {
	f := newEngineFixture(t, "fetch", 1)
	var logs bytes.Buffer
	f.engine.deps.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
	f.http.err = fmt.Errorf("%w: %w", ErrHTTPDestinationBlocked, errors.New("10.0.0.5:443 (private network)"))
	if err := f.process(t); err != nil {
		t.Fatalf("ProcessNext: %v", err)
	}
	if msg := f.failure(t).Error.Message; strings.Contains(msg, "10.0.0.5") {
		t.Errorf("message = %q, want it without the internal address", msg)
	}

	var entry map[string]any
	if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
		t.Fatalf("want one JSON log entry, got %q", logs.String())
	}
	want := map[string]any{
		"level": "WARN", "execution_id": "exec-1", "node_id": "fetch", "node_execution_id": "ne-1",
		"attempt": float64(1), "error_code": CodeHTTPDestinationBlocked,
	}
	for key, value := range want {
		if entry[key] != value {
			t.Errorf("log %s = %v, want %v", key, entry[key], value)
		}
	}
	if cause, _ := entry["error"].(string); !strings.Contains(cause, "10.0.0.5:443 (private network)") {
		t.Errorf("log error = %q, want the cause", cause)
	}
}

// Un request cortado por el contexto del nodo (el deadline del motor o el
// apagado) no es un error del nodo: con un POST sería definitivo. El motor lo
// registra como internal_error reintentable si todavía puede escribir.
func TestRunHTTPInterruptedIsNotANodeFailure(t *testing.T) {
	f := newEngineFixture(t, "post", 1)
	node, ok := f.versions.versions[versionID].Definition().Node("post")
	if !ok {
		t.Fatal("node post not in the test definition")
	}
	out, err := f.engine.outputs(context.Background(), "exec-1")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.http.do = func(context.Context) (OutboundResponse, error) {
		cancel()
		return OutboundResponse{}, fmt.Errorf("%w: connection reset", ErrHTTPTimeout)
	}
	_, err = f.engine.runHTTP(ctx, *f.queue.claim, node, out)
	var nodeErr *domain.NodeError
	if err == nil || errors.As(err, &nodeErr) || !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want the interruption, not a node error", err)
	}
}
