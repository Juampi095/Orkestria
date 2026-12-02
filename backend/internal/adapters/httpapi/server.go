package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

// Serve atiende requests en ln hasta que ctx se cancele y luego hace un apagado ordenado:
// deja de aceptar conexiones nuevas y espera a que terminen los requests en curso,
// como máximo shutdownTimeout. Recibe un net.Listener ya abierto para que un error
// de puerto ocupado aparezca al arrancar y para poder testearlo con el puerto 0.
func Serve(ctx context.Context, ln net.Listener, handler http.Handler, shutdownTimeout time.Duration) error {
	srv := &http.Server{
		Handler: handler,
		// Timeouts explícitos: sin ellos un cliente lento puede retener conexiones indefinidamente (Slowloris).
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	select {
	case err := <-serveErr:
		// Serve terminó sin que se lo pidiéramos: es un error real.
		return fmt.Errorf("http server stopped unexpectedly: %w", err)
	case <-ctx.Done():
	}

	// Usamos un contexto nuevo: ctx ya está cancelado y cortaría el shutdown de inmediato.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		// Venció el plazo: cerramos a la fuerza las conexiones que quedaron abiertas.
		_ = srv.Close()
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("http server: %w", err)
	}
	return nil
}
