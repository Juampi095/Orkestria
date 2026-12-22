package egress

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	appexec "github.com/Juampi095/Orkestria/backend/internal/application/execution"
)

// loopbackDoer permite el servidor de prueba (loopback, en su puerto).
func loopbackDoer(port uint16) *Doer {
	return NewDoer(NewClient(policyFor(port, "127.0.0.0/8")))
}

func TestDoerSendsTheRequestAndReadsTheResponse(t *testing.T) {
	var got struct {
		method, path, contentType, key string
		body                           []byte
	}
	srvURL, port, _ := newLocalServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.method, got.path = r.Method, r.URL.Path
		got.contentType, got.key = r.Header.Get("Content-Type"), r.Header.Get("Idempotency-Key")
		got.body, _ = io.ReadAll(r.Body)
		w.Header().Set("X-Request-Id", "r-1")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"ok": true}`)
	}))

	resp, err := loopbackDoer(port).Do(context.Background(), appexec.OutboundRequest{
		Method:  "POST",
		URL:     srvURL + "/leads",
		Headers: map[string]string{"Content-Type": "application/json", "Idempotency-Key": "ne-1"},
		Body:    []byte(`{"a": 1}`),
	})
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if got.method != "POST" || got.path != "/leads" || got.contentType != "application/json" ||
		got.key != "ne-1" || string(got.body) != `{"a": 1}` {
		t.Errorf("server got %+v (body %s)", got, got.body)
	}
	if resp.StatusCode != http.StatusCreated || string(resp.Body) != `{"ok": true}` ||
		!reflect.DeepEqual(resp.Headers["X-Request-Id"], []string{"r-1"}) {
		t.Errorf("response = %+v (body %s)", resp, resp.Body)
	}
}

func TestDoerDoesNotFollowRedirects(t *testing.T) {
	srvURL, port, hits := newLocalServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	resp, err := loopbackDoer(port).Do(context.Background(), appexec.OutboundRequest{Method: "GET", URL: srvURL})
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if resp.StatusCode != http.StatusFound || hits.Load() != 1 {
		t.Errorf("status %d after %d requests, want the 302 itself", resp.StatusCode, hits.Load())
	}
}

func TestDoerLimitsTheResponseBody(t *testing.T) {
	tests := []struct {
		name    string
		size    int
		gzipped bool
		wantErr bool
	}{
		{"at the limit", appexec.MaxHTTPResponseBytes, false, false},
		{"one byte over", appexec.MaxHTTPResponseBytes + 1, false, true},
		// Comprimido ocupa pocos KB: el límite tiene que aplicarse al body
		// descomprimido.
		{"compressed over the limit", 8 * appexec.MaxHTTPResponseBytes, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srvURL, port, _ := newLocalServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				body := bytes.Repeat([]byte("a"), tt.size)
				if tt.gzipped {
					var buf bytes.Buffer
					zw := gzip.NewWriter(&buf)
					_, _ = zw.Write(body)
					_ = zw.Close()
					w.Header().Set("Content-Encoding", "gzip")
					body = buf.Bytes()
				}
				_, _ = w.Write(body)
			}))
			resp, err := loopbackDoer(port).Do(context.Background(), appexec.OutboundRequest{Method: "GET", URL: srvURL})
			if tt.wantErr {
				if !errors.Is(err, appexec.ErrHTTPResponseTooLarge) {
					t.Fatalf("err = %v, want ErrHTTPResponseTooLarge", err)
				}
				return
			}
			if err != nil || len(resp.Body) != tt.size {
				t.Fatalf("Do = %d bytes, %v; want %d bytes", len(resp.Body), err, tt.size)
			}
		})
	}
}

func TestDoerTranslatesErrors(t *testing.T) {
	srvURL, port, _ := newLocalServer(t, okHandler)

	release := make(chan struct{})
	slowURL, slowPort, _ := newLocalServer(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(func() { close(release) }) // antes de cerrar el servidor (las Cleanup corren al revés)

	tlsSrv := httptest.NewTLSServer(okHandler)
	t.Cleanup(tlsSrv.Close)
	_, tlsPortText, _ := net.SplitHostPort(strings.TrimPrefix(tlsSrv.URL, "https://"))

	tests := []struct {
		name string
		doer *Doer
		url  string
		ctx  func() (context.Context, context.CancelFunc)
		want error
	}{
		{"blocked destination", NewDoer(NewClient(policyFor(port))), srvURL, nil, appexec.ErrHTTPDestinationBlocked},
		{"timeout", loopbackDoer(slowPort), slowURL, func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 50*time.Millisecond)
		}, appexec.ErrHTTPTimeout},
		{"unknown host", loopbackDoer(port), "http://orkestria-test.invalid", nil, appexec.ErrHTTPHostNotFound},
		{"untrusted certificate", loopbackDoer(mustPort(t, tlsPortText)), tlsSrv.URL, nil, appexec.ErrHTTPTLS},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.Background(), context.CancelFunc(func() {})
			if tt.ctx != nil {
				ctx, cancel = tt.ctx()
			}
			defer cancel()
			_, err := tt.doer.Do(ctx, appexec.OutboundRequest{Method: "GET", URL: tt.url + "/path-marker?q=query-marker"})
			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			// La causa queda para el log; la URL no se repite.
			if msg := err.Error(); strings.Contains(msg, "path-marker") || strings.Contains(msg, "query-marker") {
				t.Errorf("err = %q, want it without the URL", msg)
			}
		})
	}
}

// El log del motor necesita el motivo del bloqueo y la dirección resuelta.
func TestDoerKeepsTheBlockedAddressAndReason(t *testing.T) {
	srvURL, port, _ := newLocalServer(t, okHandler)
	_, err := NewDoer(NewClient(policyFor(port))).Do(context.Background(), appexec.OutboundRequest{Method: "GET", URL: srvURL})
	var blocked *BlockedError
	if !errors.As(err, &blocked) || blocked.Reason != "loopback" || !strings.HasPrefix(blocked.Address, "127.0.0.1:") {
		t.Errorf("err = %v, want a *BlockedError for the loopback address", err)
	}
}

// Un error sin traducción (conexión rechazada) vuelve tal cual: el motor lo
// trata como una falla de conexión.
func TestDoerKeepsOtherErrors(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close() // nadie escucha en ese puerto
	_, portText, _ := net.SplitHostPort(addr)

	_, err = loopbackDoer(mustPort(t, portText)).Do(context.Background(), appexec.OutboundRequest{Method: "GET", URL: "http://" + addr})
	portErrors := []error{appexec.ErrHTTPDestinationBlocked, appexec.ErrHTTPTimeout, appexec.ErrHTTPHostNotFound, appexec.ErrHTTPTLS}
	for _, pe := range portErrors {
		if errors.Is(err, pe) {
			t.Errorf("err = %v, should not be %v", err, pe)
		}
	}
	if err == nil {
		t.Error("err = nil, want the connection error")
	}
}
