package httpapi

import (
	"log/slog"
	"net/http"
	"time"
)

// Dependencies son los puertos que usan los handlers. Now es el reloj del
// limitador de logins, inyectable para los tests.
type Dependencies struct {
	DB        Pinger
	Auth      Authenticator
	Tokens    TokenVerifier
	Workflows WorkflowAuthoring
	Now       func() time.Time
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

	mux.HandleFunc("POST /api/v1/workflows", a.requireAuth(a.handleCreateWorkflow))
	mux.HandleFunc("GET /api/v1/workflows", a.requireAuth(a.handleListWorkflows))
	mux.HandleFunc("GET /api/v1/workflows/{workflowID}", a.requireAuth(a.handleGetWorkflow))
	mux.HandleFunc("POST /api/v1/workflows/{workflowID}/versions", a.requireAuth(a.handleSaveVersion))
	mux.HandleFunc("POST /api/v1/workflows/{workflowID}/publish", a.requireAuth(a.handlePublish))
	mux.HandleFunc("POST /api/v1/workflows/{workflowID}/pause", a.requireAuth(a.handleTransition(WorkflowAuthoring.Pause)))
	mux.HandleFunc("POST /api/v1/workflows/{workflowID}/resume", a.requireAuth(a.handleTransition(WorkflowAuthoring.Resume)))
	mux.HandleFunc("POST /api/v1/workflows/{workflowID}/archive", a.requireAuth(a.handleTransition(WorkflowAuthoring.Archive)))

	// Orden: el request id existe antes de loguear, y el recover queda dentro
	// del access log para que un panic se registre con su status 500.
	return withRequestID(withAccessLog(logger, withRecover(logger, mux)))
}
