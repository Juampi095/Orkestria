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
	for _, rt := range a.routes() {
		mux.Handle(rt.pattern, rt.handler)
	}

	// Orden: el request id existe antes de loguear, y el recover queda dentro
	// del access log para que un panic se registre con su status 500.
	return withRequestID(withAccessLog(logger, withRecover(logger, mux)))
}

// route es una ruta del API. La lista vive en routes() y no directamente en el
// mux para que el test de OpenAPI pueda compararla con el contrato.
type route struct {
	pattern string // patrón de http.ServeMux: "MÉTODO /path"
	handler http.Handler
}

func (a *api) routes() []route {
	return []route{
		{"GET /healthz", http.HandlerFunc(handleHealthz)},
		{"GET /readyz", handleReadyz(a.logger, a.deps.DB)},

		{"POST /api/v1/auth/login", http.HandlerFunc(a.handleLogin)},
		{"POST /api/v1/auth/token/renew", a.requireAuth(a.handleRenew)},
		{"GET /api/v1/auth/me", a.requireAuth(a.handleMe)},

		{"POST /api/v1/workflows", a.requireAuth(a.handleCreateWorkflow)},
		{"GET /api/v1/workflows", a.requireAuth(a.handleListWorkflows)},
		{"GET /api/v1/workflows/{workflowID}", a.requireAuth(a.handleGetWorkflow)},
		{"POST /api/v1/workflows/{workflowID}/versions", a.requireAuth(a.handleSaveVersion)},
		{"POST /api/v1/workflows/{workflowID}/publish", a.requireAuth(a.handlePublish)},
		{"POST /api/v1/workflows/{workflowID}/pause", a.requireAuth(a.handleTransition(WorkflowAuthoring.Pause))},
		{"POST /api/v1/workflows/{workflowID}/resume", a.requireAuth(a.handleTransition(WorkflowAuthoring.Resume))},
		{"POST /api/v1/workflows/{workflowID}/archive", a.requireAuth(a.handleTransition(WorkflowAuthoring.Archive))},
	}
}
