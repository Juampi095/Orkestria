package egress

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// Los tests no salen a internet: el servidor es local (127.0.0.1, un puerto
// al azar), así que la política por defecto lo bloquea y para los casos
// permitidos se abre loopback como excepción, igual que se abriría la red de
// Docker Compose en desarrollo.

// newLocalServer levanta un servidor y devuelve su URL, su puerto y cuántos
// requests le llegaron.
func newLocalServer(t *testing.T, h http.Handler) (string, uint16, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return srv.URL, mustPort(t, u.Port()), &hits
}

func mustPort(t *testing.T, text string) uint16 {
	t.Helper()
	port, err := strconv.ParseUint(text, 10, 16)
	if err != nil {
		t.Fatal(err)
	}
	return uint16(port)
}

// policyFor es la política por defecto con el puerto del servidor de prueba
// permitido y las excepciones dadas.
func policyFor(port uint16, allowed ...string) Policy {
	prefixes := make([]netip.Prefix, len(allowed))
	for i, a := range allowed {
		prefixes[i] = netip.MustParsePrefix(a)
	}
	p := NewPolicy(prefixes)
	p.ports = map[uint16]bool{port: true}
	return p
}

var okHandler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })

func TestClientBlocksPrivateDestinations(t *testing.T) {
	srvURL, port, hits := newLocalServer(t, okHandler)
	client := NewClient(policyFor(port))

	// Por IP y por nombre: con "localhost" el chequeo corre sobre la IP a la
	// que resolvió, que es lo que frena el DNS rebinding.
	byName := strings.Replace(srvURL, "127.0.0.1", "localhost", 1)
	for _, target := range []string{srvURL, byName} {
		resp, err := client.Get(target)
		if err == nil {
			_ = resp.Body.Close()
			t.Fatalf("GET %s succeeded, want blocked", target)
		}
		var blocked *BlockedError
		if !errors.Is(err, ErrDestinationBlocked) || !errors.As(err, &blocked) || blocked.Reason != "loopback" {
			t.Errorf("GET %s: err = %v, want blocked as loopback", target, err)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the server received %d requests", n)
	}
}

func TestClientBlocksPortsOutsideThePolicy(t *testing.T) {
	srvURL, _, hits := newLocalServer(t, okHandler)
	// Loopback abierto, pero el puerto al azar del servidor no está entre los
	// permitidos por defecto.
	client := NewClient(NewPolicy([]netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}))
	resp, err := client.Get(srvURL)
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("request succeeded, want blocked")
	}
	if !errors.Is(err, ErrDestinationBlocked) || hits.Load() != 0 {
		t.Errorf("err = %v, hits = %d", err, hits.Load())
	}
}

func TestClientReachesAllowedDestination(t *testing.T) {
	srvURL, port, _ := newLocalServer(t, okHandler)
	resp, err := NewClient(policyFor(port, "127.0.0.0/8")).Get(srvURL)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Errorf("got %d %q", resp.StatusCode, body)
	}
}

// Un redirect se devuelve tal cual: seguirlo sería ir a una URL que el
// usuario no configuró (y que podría ser interna).
func TestClientDoesNotFollowRedirects(t *testing.T) {
	var targetHits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/target", http.StatusFound)
	})
	mux.HandleFunc("/target", func(http.ResponseWriter, *http.Request) { targetHits.Add(1) })
	srvURL, port, _ := newLocalServer(t, mux)

	resp, err := NewClient(policyFor(port, "127.0.0.0/8")).Get(srvURL)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/target" {
		t.Errorf("got %d to %q, want the 302 itself", resp.StatusCode, resp.Header.Get("Location"))
	}
	if targetHits.Load() != 0 {
		t.Error("the redirect was followed")
	}
}

func TestClientLimitsResponseHeaders(t *testing.T) {
	srvURL, port, _ := newLocalServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Big", strings.Repeat("a", maxResponseHeaderSize+1))
	}))
	resp, err := NewClient(policyFor(port, "127.0.0.0/8")).Get(srvURL)
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("a response with oversized headers was accepted")
	}
}

// Con un proxy, el request iría al proxy y la política solo vería la IP del
// proxy. El test no puede probarlo con un servidor local, porque net/http
// nunca usa proxy para loopback: por eso se verifica la configuración.
func TestClientIgnoresProxyEnvironment(t *testing.T) {
	transport, ok := NewClient(NewPolicy(nil)).Transport.(*http.Transport)
	if !ok || transport.Proxy != nil {
		t.Error("the transport must not use a proxy")
	}
}
