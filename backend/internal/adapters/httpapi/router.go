package httpapi

import (
	"log/slog"
	"net/http"
	"time"
)

// Dependencies son los puertos que usan los handlers. Now es el reloj de los
// limitadores por IP, inyectable para los tests.
type Dependencies struct {
	DB         Pinger
	Auth       Authenticator
	Tokens     TokenVerifier
	Workflows  WorkflowAuthoring
	Executions ExecutionService
	Webhooks   WebhookService
	Now        func() time.Time
}

// api agrupa las dependencias y el estado compartido de los handlers.
type api struct {
	logger         *slog.Logger
	deps           Dependencies
	loginLimiter   *ipRateLimiter
	loginGate      *concurrencyGate
	webhookLimiter *ipRateLimiter
}

// NewRouter registra las rutas del API.
func NewRouter(logger *slog.Logger, deps Dependencies) http.Handler {
	a := &api{
		logger:         logger,
		deps:           deps,
		loginLimiter:   newIPRateLimiter(loginBurst, loginRefill, deps.Now),
		loginGate:      newConcurrencyGate(maxConcurrentLogins, loginQueueWait),
		webhookLimiter: newIPRateLimiter(webhookBurst, webhookRefill, deps.Now),
	}

	mux := http.NewServeMux()
	for _, rt := range a.routes() {
		mux.Handle(rt.pattern, rt.handler)
	}

	// Orden: el request id existe antes de loguear, y el recover queda dentro
	// del access log para que un panic se registre con su status 500.
	return withRequestID(withAccessLog(logger, withRecover(logger, withUnmatchedAsEnvelope(mux))))
}

// withUnmatchedAsEnvelope responde con el envelope de error cuando ninguna
// ruta coincide. Sin esto, ServeMux contesta 404/405 en texto plano y un
// cliente que siempre lee error.code se rompe. No se usa un catch-all "/"
// porque se tragaría los 405: así se conserva el status y el header Allow
// que calcula el mux.
func withUnmatchedAsEnvelope(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, pattern := mux.Handler(r)
		if pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		// El handler del mux para "sin ruta" solo escribe status, Allow y un
		// texto: se lo ejecuta sobre un writer que captura y descarta el body.
		capture := &unmatchedCapture{header: http.Header{}}
		h.ServeHTTP(capture, r)
		if capture.status == http.StatusMethodNotAllowed {
			w.Header().Set("Allow", capture.header.Get("Allow"))
			writeError(w, r, http.StatusMethodNotAllowed, codeMethodNotAllowed, "method not allowed for this resource", nil)
			return
		}
		writeError(w, r, http.StatusNotFound, codeNotFound, "resource not found", nil)
	})
}

type unmatchedCapture struct {
	header http.Header
	status int
}

func (c *unmatchedCapture) Header() http.Header         { return c.header }
func (c *unmatchedCapture) WriteHeader(status int)      { c.status = status }
func (c *unmatchedCapture) Write(b []byte) (int, error) { return len(b), nil }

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

		{"POST /api/v1/workflows/{workflowID}/executions", a.requireAuth(a.handleStartExecution)},
		{"GET /api/v1/executions", a.requireAuth(a.handleListExecutions)},
		{"GET /api/v1/executions/{executionID}", a.requireAuth(a.handleGetExecution)},
		{"GET /api/v1/executions/{executionID}/nodes", a.requireAuth(a.handleListNodes)},
		{"GET /api/v1/executions/{executionID}/events", a.requireAuth(a.handleListEvents)},
		{"POST /api/v1/executions/{executionID}/cancel", a.requireAuth(a.handleCancelExecution)},

		{"POST /api/v1/workflows/{workflowID}/webhook", a.requireAuth(a.handleRotateWebhook)},
		{"GET /api/v1/workflows/{workflowID}/webhook", a.requireAuth(a.handleGetWebhook)},
		// Público: lo autentica el secreto del header, no un token (decisión D8).
		{"POST /api/v1/hooks/{publicID}", http.HandlerFunc(a.handleWebhook)},
	}
}
