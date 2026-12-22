package main

// Tests de action.http de punta a punta: el workflow se publica por el API,
// el worker real lo ejecuta contra un servidor HTTP local y el resultado se
// lee por el API, como lo vería el usuario. Solo corren con
// ORKESTRIA_TEST_DATABASE_URL.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/Juampi095/Orkestria/backend/internal/adapters/egress"
	appexec "github.com/Juampi095/Orkestria/backend/internal/application/execution"
)

// httpWorkflow es trigger.manual -> action.http con el payload como body.
func httpWorkflow(method, url string) string {
	return fmt.Sprintf(`{"schema_version": "1.0",
  "nodes": [
    {"id": "start", "type": "trigger.manual"},
    {"id": "send", "type": "action.http", "config": {"method": %q, "url": %q,
      "body": {"kind": "reference", "node_id": "start", "path": "/payload"}}}
  ],
  "edges": [{"id": "e1", "source_node_id": "start", "source_port": "next", "target_node_id": "send"}]}`, method, url)
}

// recordingServer responde con respond(n) al request número n (desde 1) y
// guarda la Idempotency-Key y el body de cada uno.
type recordingServer struct {
	mu     sync.Mutex
	keys   []string
	bodies []string
}

func newRecordingServer(t *testing.T, respond func(n int, w http.ResponseWriter)) (*recordingServer, string) {
	t.Helper()
	rs := &recordingServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rs.mu.Lock()
		rs.keys = append(rs.keys, r.Header.Get("Idempotency-Key"))
		rs.bodies = append(rs.bodies, string(body))
		n := len(rs.keys)
		rs.mu.Unlock()
		respond(n, w)
	}))
	t.Cleanup(srv.Close)
	return rs, srv.URL
}

func (rs *recordingServer) requests() (keys, bodies []string) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return append([]string(nil), rs.keys...), append([]string(nil), rs.bodies...)
}

// nodeView es un nodo como lo devuelve GET /executions/{id}/nodes.
type nodeView struct {
	ID           string          `json:"id"`
	NodeID       string          `json:"node_id"`
	Status       string          `json:"status"`
	AttemptCount int             `json:"attempt_count"`
	Input        json.RawMessage `json:"input"`
	Output       json.RawMessage `json:"output"`
	Error        json.RawMessage `json:"error"`
}

func (e *workerEnv) node(executionID, nodeID string) nodeView {
	e.t.Helper()
	var list struct{ Items []nodeView }
	e.do(http.MethodGet, "/api/v1/executions/"+executionID+"/nodes", e.editorA.token, e.workspaceA, "").
		expect(http.StatusOK).decode(&list)
	for _, n := range list.Items {
		if n.NodeID == nodeID {
			return n
		}
	}
	e.t.Fatalf("node %s not in execution %s: %+v", nodeID, executionID, list.Items)
	return nodeView{}
}

func assertSameJSON(t *testing.T, what string, got json.RawMessage, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("%s is not JSON: %s", what, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("want %s is not JSON: %v", what, err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s = %s\nwant %s", what, got, want)
	}
}

// Un PUT que recibe un 503 se reintenta con la misma Idempotency-Key, que es
// el id del NodeExecution, y la respuesta final queda como salida del nodo.
func TestHTTPActionRetriesWithTheSameIdempotencyKey(t *testing.T) {
	rs, url := newRecordingServer(t, func(n int, w http.ResponseWriter) {
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Set-Cookie", "session=secret")
		_, _ = io.WriteString(w, `{"stored": true}`)
	})
	e := newWorkerEnvWith(t, httpWorkflow("PUT", url+"/leads/1"))
	id := e.start("ana@example.com")
	e.runWorker(1)
	e.waitAllSucceeded(1)

	send := e.node(id, "send")
	keys, bodies := rs.requests()
	if len(keys) != 2 || keys[0] != send.ID || keys[1] != send.ID {
		t.Errorf("idempotency keys = %v, want the node execution id %s twice", keys, send.ID)
	}
	for _, b := range bodies {
		if b != `{"email":"ana@example.com"}` {
			t.Errorf("body sent = %s", b)
		}
	}
	if send.Status != "SUCCEEDED" || send.AttemptCount != 2 {
		t.Errorf("node = %s after %d attempts, want SUCCEEDED after 2", send.Status, send.AttemptCount)
	}
	assertSameJSON(t, "output", send.Output, `{"status_code": 200,
		"headers": {"content-type": "application/json", "content-length": "16"}, "body": {"stored": true}}`)
}

// Un POST rechazado falla la ejecución sin reintentos y el error muestra el
// status y el comienzo de la respuesta.
func TestHTTPActionRecordsAFailedResponse(t *testing.T) {
	rs, url := newRecordingServer(t, func(_ int, w http.ResponseWriter) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, `{"error": "email already exists"}`)
	})
	e := newWorkerEnvWith(t, httpWorkflow("POST", url+"/leads"))
	id := e.start("ana@example.com")
	e.runWorker(1)
	if succeeded := e.waitFinished(); succeeded != 0 {
		t.Fatalf("%d executions succeeded, want the execution failed", succeeded)
	}

	send := e.node(id, "send")
	if keys, _ := rs.requests(); len(keys) != 1 {
		t.Errorf("requests = %d, want 1 (a POST is not retried)", len(keys))
	}
	if send.Status != "FAILED" || send.AttemptCount != 1 {
		t.Errorf("node = %s after %d attempts, want FAILED after 1", send.Status, send.AttemptCount)
	}
	assertSameJSON(t, "error", send.Error, `{"kind": "permanent", "code": "http_status", "message": "the server answered 422",
		"details": {"status_code": 422, "body_excerpt": "{\"error\": \"email already exists\"}"}}`)
	var input struct {
		Method  string
		Headers map[string]string
	}
	if err := json.Unmarshal(send.Input, &input); err != nil || input.Method != "POST" || input.Headers["Idempotency-Key"] != send.ID {
		t.Errorf("input = %s, want the request that was sent", send.Input)
	}
}

// Con el cliente de producción, un servidor en loopback está bloqueado: el
// request ni siquiera se conecta.
func TestHTTPActionBlocksPrivateDestinations(t *testing.T) {
	rs, url := newRecordingServer(t, func(_ int, w http.ResponseWriter) { w.WriteHeader(http.StatusOK) })
	e := newWorkerEnvWith(t, httpWorkflow("PUT", url))
	e.http = egress.NewDoer(egress.NewClient(egress.NewPolicy(nil)))
	id := e.start("ana@example.com")
	e.runWorker(1)
	if succeeded := e.waitFinished(); succeeded != 0 {
		t.Fatalf("%d executions succeeded, want the execution failed", succeeded)
	}

	if keys, _ := rs.requests(); len(keys) != 0 {
		t.Errorf("the server got %d requests, want none", len(keys))
	}
	var nodeErr struct{ Kind, Code string }
	if err := json.Unmarshal(e.node(id, "send").Error, &nodeErr); err != nil ||
		nodeErr.Kind != "permanent" || nodeErr.Code != "http_destination_blocked" {
		t.Errorf("error = %+v, want permanent http_destination_blocked", nodeErr)
	}
}

// Cancelar la ejecución por el API corta el request en vuelo, con el wiring de
// producción (el worker revisa cada 2 s): el servidor ve que el cliente se fue
// y el nodo queda cancelado, no fallado, con el request que se mandó.
func TestHTTPActionIsCutWhenTheExecutionIsCancelled(t *testing.T) {
	arrived := make(chan struct{}, 1)
	cut := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// net/http recién nota que el cliente cortó la conexión (y cancela
		// r.Context) cuando el body se leyó entero.
		_, _ = io.Copy(io.Discard, r.Body)
		notify(arrived)
		select {
		case <-r.Context().Done():
			notify(cut)
		case <-time.After(20 * time.Second):
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(srv.Close)
	e := newWorkerEnvWith(t, httpWorkflow("POST", srv.URL+"/leads"))
	id := e.start("ana@example.com")
	e.runWorker(1)
	waitSignal(t, arrived, "the request to reach the server")

	e.do(http.MethodPost, "/api/v1/executions/"+id+"/cancel", e.editorA.token, e.workspaceA, "").expect(http.StatusOK)
	cancelledAt := time.Now()
	waitSignal(t, cut, "the request to be cut")
	if took := time.Since(cancelledAt); took > appexec.CancelPollInterval+time.Second {
		t.Errorf("the request was cut %s after the cancellation, want within one poll interval", took)
	}
	if succeeded := e.waitFinished(); succeeded != 0 {
		t.Fatalf("%d executions succeeded, want the execution cancelled", succeeded)
	}

	var x struct{ Status string }
	e.do(http.MethodGet, "/api/v1/executions/"+id, e.editorA.token, e.workspaceA, "").expect(http.StatusOK).decode(&x)
	send := e.node(id, "send")
	if x.Status != "CANCELLED" || send.Status != "CANCELLED" || send.AttemptCount != 1 {
		t.Errorf("execution %s, node %s after %d attempts; want both CANCELLED after 1", x.Status, send.Status, send.AttemptCount)
	}
	if string(send.Error) != "null" && len(send.Error) != 0 {
		t.Errorf("error = %s, want none: a cancellation is not a failure", send.Error)
	}
	var input struct{ Method string }
	if err := json.Unmarshal(send.Input, &input); err != nil || input.Method != "POST" {
		t.Errorf("input = %s, want the request that was sent", send.Input)
	}
}

// notify avisa sin bloquear: un request de más no debe colgar al servidor.
func notify(ch chan<- struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func waitSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}
