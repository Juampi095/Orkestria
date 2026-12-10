package httpapi

import (
	"log/slog"
	"net/http"
	"time"
)

// Dependencies son los puertos que usan los handlers. Now es el reloj del
// limitador de logins, inyectable para los tests.
type Dependencies struct {
	DB     Pinger
	Auth   Authenticator
	Tokens TokenVerifier
	Now    func() time.Time
}

// api agrupa las dependencias y el estado compartido de los handlers.
type api struct {
	logger       *slog.Logger
	deps         Dependencies
	loginLimiter *ipRateLimiter
	loginGate    *concurrencyGate
}

// NewRouter registra las rutas del API.
func NewRouter(logger *slog.Logger, deps Dependencies) http.Handler {
	a := &api{
		logger:       logger,
		deps:         deps,
		loginLimiter: newIPRateLimiter(loginBurst, loginRefill, deps.Now),
		loginGate:    newConcurrencyGate(maxConcurrentLogins, loginQueueWait),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", handleHealthz)
	mux.Handle("GET /readyz", handleReadyz(logger, deps.DB))

	mux.HandleFunc("POST /api/v1/auth/login", a.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/token/renew", a.requireAuth(a.handleRenew))
	mux.HandleFunc("GET /api/v1/auth/me", a.requireAuth(a.handleMe))

	// Orden: el request id existe antes de loguear, y el recover queda dentro
	// del access log para que un panic se registre con su status 500.
	return withRequestID(withAccessLog(logger, withRecover(logger, mux)))
}
