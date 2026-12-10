// Package httpapi es el adaptador de transporte HTTP: router, handlers y ciclo de vida del servidor.
package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"
)

// readinessTimeout acota cuánto puede tardar el chequeo de dependencias.
// Un orquestador que consulta /readyz necesita una respuesta rápida, aunque sea negativa.
const readinessTimeout = 2 * time.Second

// Pinger es lo único que el chequeo de readiness necesita de la base de datos.
// Definirlo acá (en el consumidor) permite testear el handler sin PostgreSQL.
type Pinger interface {
	Ping(ctx context.Context) error
}

// NewRouter registra las rutas del API.
func NewRouter(logger *slog.Logger, db Pinger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", handleHealthz)
	mux.Handle("GET /readyz", handleReadyz(logger, db))
	// Orden: el request id existe antes de loguear, y el recover queda dentro
	// del access log para que un panic se registre con su status 500.
	return withRequestID(withAccessLog(logger, withRecover(logger, mux)))
}

// handleHealthz responde si el proceso está vivo. No consulta dependencias a propósito:
// si la base se cae, reiniciar el proceso no lo arregla.
func handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleReadyz responde si el proceso puede atender tráfico, es decir, si sus dependencias responden.
func handleReadyz(logger *slog.Logger, db Pinger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), readinessTimeout)
		defer cancel()

		if err := db.Ping(ctx); err != nil {
			// El detalle va al log, no a la respuesta: /readyz es público y no debe filtrar infraestructura.
			logger.WarnContext(ctx, "readiness check failed", slog.String("dependency", "postgres"), slog.Any("error", err))
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "not_ready"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// Si falla la escritura el cliente ya se desconectó; no hay nada útil que hacer.
	_ = json.NewEncoder(w).Encode(body)
}
