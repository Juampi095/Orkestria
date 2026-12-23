package egress

import (
	"crypto/tls"
	"net"
	"net/http"
	"time"
)

// Tiempos y límites del transporte. El timeout total de cada request lo pone
// quien llama con el contexto (timeout_ms del nodo, spec §4.4); estos acotan
// cada etapa para que una sola no consuma todo ese tiempo.
const (
	dialTimeout           = 5 * time.Second
	tlsHandshakeTimeout   = 5 * time.Second
	maxResponseHeaderSize = 64 << 10 // 64 KiB
	idleConnTimeout       = 90 * time.Second
)

// NewClient devuelve un cliente HTTP que aplica policy en cada conexión:
//   - Sin proxy: Proxy nil ignora HTTP_PROXY/HTTPS_PROXY, que si no podrían
//     mandar el request a un destino que la política no ve.
//   - Sin redirects: se devuelve la respuesta 3xx tal cual (spec §11). Seguir
//     uno sería salir hacia una URL que el usuario no configuró.
//   - Headers de respuesta acotados y TLS 1.2 como mínimo.
//
// No limita el body ni el tiempo total: eso es por request, lo hace quien
// llama (con el contexto y leyendo el body con tope).
func NewClient(policy Policy) *http.Client {
	dialer := &net.Dialer{Timeout: dialTimeout, Control: policy.control}
	transport := &http.Transport{
		Proxy:                  nil,
		DialContext:            dialer.DialContext,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:    tlsHandshakeTimeout,
		MaxResponseHeaderBytes: maxResponseHeaderSize,
		IdleConnTimeout:        idleConnTimeout,
		ForceAttemptHTTP2:      true,
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
