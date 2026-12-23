package egress

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"

	appexec "github.com/Juampi095/Orkestria/backend/internal/application/execution"
)

// Doer implementa appexec.HTTPClient sobre un *http.Client. En producción el
// cliente es el de NewClient, con la política de destinos; recibirlo permite
// probar el motor contra un servidor local sin abrir la política.
type Doer struct {
	client *http.Client
}

func NewDoer(client *http.Client) *Doer {
	return &Doer{client: client}
}

// Do manda el request y lee el body hasta appexec.MaxHTTPResponseBytes. Los
// errores se traducen a los del puerto para que el motor los clasifique.
func (d *Doer) Do(ctx context.Context, req appexec.OutboundRequest) (appexec.OutboundResponse, error) {
	var body io.Reader = http.NoBody
	if req.Body != nil {
		body = bytes.NewReader(req.Body)
	}
	httpReq, err := http.NewRequestWithContext(ctx, req.Method, req.URL, body)
	if err != nil {
		return appexec.OutboundResponse{}, fmt.Errorf("build request: %w", err)
	}
	for name, value := range req.Headers {
		httpReq.Header.Set(name, value)
	}

	resp, err := d.client.Do(httpReq)
	if err != nil {
		return appexec.OutboundResponse{}, translate(err)
	}
	defer func() { _ = resp.Body.Close() }()
	// Un byte de más alcanza para saber si el body pasa el límite sin leerlo
	// entero. El cliente descomprime gzip antes: el límite es sobre el body
	// real y una "bomba" comprimida no lo esquiva.
	data, err := io.ReadAll(io.LimitReader(resp.Body, appexec.MaxHTTPResponseBytes+1))
	if err != nil {
		return appexec.OutboundResponse{}, translate(err)
	}
	if len(data) > appexec.MaxHTTPResponseBytes {
		return appexec.OutboundResponse{}, appexec.ErrHTTPResponseTooLarge
	}
	return appexec.OutboundResponse{StatusCode: resp.StatusCode, Headers: resp.Header, Body: data}, nil
}

// translate envuelve el error de net/http con el del puerto que corresponde,
// sin perder la causa: el motor la loguea (nunca va al historial). Del
// *url.Error queda solo la causa: repite la URL entera, que ya está en la
// versión del workflow y no hace falta en cada log.
func translate(err error) error {
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		err = urlErr.Err
	}
	var (
		dnsErr  *net.DNSError
		certErr *tls.CertificateVerificationError
		unknown x509.UnknownAuthorityError
		netErr  net.Error
	)
	switch {
	case errors.Is(err, ErrDestinationBlocked):
		return fmt.Errorf("%w: %w", appexec.ErrHTTPDestinationBlocked, err)
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return fmt.Errorf("%w: %w", appexec.ErrHTTPTimeout, err)
	case errors.As(err, &dnsErr):
		return fmt.Errorf("%w: %w", appexec.ErrHTTPHostNotFound, err)
	case errors.As(err, &certErr), errors.As(err, &unknown):
		return fmt.Errorf("%w: %w", appexec.ErrHTTPTLS, err)
	default:
		return err
	}
}
