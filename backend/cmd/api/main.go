// Command api es el punto de entrada del API HTTP de Orkestria.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Juampi095/Orkestria/backend/internal/adapters/ai/gemini"
	"github.com/Juampi095/Orkestria/backend/internal/adapters/ai/mock"
	"github.com/Juampi095/Orkestria/backend/internal/adapters/egress"
	"github.com/Juampi095/Orkestria/backend/internal/adapters/httpapi"
	"github.com/Juampi095/Orkestria/backend/internal/adapters/postgres"
	"github.com/Juampi095/Orkestria/backend/internal/adapters/security"
	"github.com/Juampi095/Orkestria/backend/internal/adapters/worker"
	"github.com/Juampi095/Orkestria/backend/internal/application/auth"
	"github.com/Juampi095/Orkestria/backend/internal/application/authoring"
	appexec "github.com/Juampi095/Orkestria/backend/internal/application/execution"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
	"github.com/Juampi095/Orkestria/backend/internal/platform/config"
	"github.com/Juampi095/Orkestria/backend/internal/platform/ids"
)

// dbConnectTimeout acota la espera inicial a PostgreSQL para fallar rápido y con un error claro.
const dbConnectTimeout = 10 * time.Second

// httpPoolConns son las conexiones que quedan para los requests HTTP además
// de las que usan los workers. Es un piso: el default de pgx puede ser mayor.
const httpPoolConns = 4

// poolSize es el mínimo de conexiones del pool del API: una por worker, una
// para el reaper y las reservadas para HTTP. Así un backlog en la cola, que
// mantiene ocupado a cada worker, no deja a los requests esperando conexión.
func poolSize(workers int) int {
	if workers == 0 {
		return 0 // sin workers alcanza el default de pgx
	}
	return workers + 1 + httpPoolConns
}

// Tiempos del worker. El polling es la decisión D2; el reaper corre bastante
// más seguido que el lease (60 s) para recuperar un job poco después de que vence.
const (
	workerPollInterval = time.Second
	workerReapInterval = 10 * time.Second
)

func main() {
	// El nivel arranca en info y se ajusta después de leer la configuración;
	// así los errores de configuración también salen como JSON estructurado.
	level := new(slog.LevelVar)
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))

	// SIGINT (Ctrl+C) y SIGTERM (docker stop) disparan el apagado ordenado.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, logger, level); err != nil {
		logger.Error("api terminated with error", slog.Any("error", err))
		stop()
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger, level *slog.LevelVar) error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	level.Set(cfg.LogLevel)

	connectCtx, cancelConnect := context.WithTimeout(ctx, dbConnectTimeout)
	defer cancelConnect()
	pool, err := postgres.Connect(connectCtx, cfg.DatabaseURL, poolSize(cfg.WorkerConcurrency))
	if err != nil {
		return fmt.Errorf("connect to postgres: %w", err)
	}
	// Se cierra después de que el servidor y el worker terminaron (defer corre al final de run).
	defer pool.Close()
	logger.Info("connected to postgres")

	router, err := newRouter(logger, cfg, pool)
	if err != nil {
		return err
	}

	ln, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}
	logger.Info("http server listening", slog.String("addr", ln.Addr().String()))

	// El worker y el servidor comparten la vida del proceso: si el servidor
	// termina por un error, cancel apaga también al worker. El pool se cierra
	// (defer de arriba) recién cuando los dos terminaron.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	if cfg.WorkerConcurrency > 0 {
		if allowed := cfg.HTTPEgressAllowedCIDRs; len(allowed) > 0 {
			// Una excepción pensada para desarrollo que llega a producción
			// abre la red interna a cualquier workflow: que se vea.
			logger.Warn("action.http may call these non-public ranges",
				slog.Any("http_egress_allowed_cidrs", allowed))
		}
		httpClient := egress.NewDoer(egress.NewClient(egress.NewPolicy(cfg.HTTPEgressAllowedCIDRs)))
		processors, reaper := newEngines(cfg.WorkerConcurrency, pool, httpClient, newAIProvider(cfg, logger), logger)
		wg.Go(func() {
			worker.Run(ctx, logger, processors, reaper, worker.Config{
				PollInterval:    workerPollInterval,
				ReapInterval:    workerReapInterval,
				ShutdownTimeout: cfg.ShutdownTimeout,
			})
		})
		logger.Info("execution worker started", slog.Int("concurrency", cfg.WorkerConcurrency))
	}

	serveErr := httpapi.Serve(ctx, ln, router, cfg.ShutdownTimeout)
	cancel()
	wg.Wait()
	if serveErr != nil {
		return serveErr
	}
	logger.Info("shutdown complete")
	return nil
}

// newAIProvider elige el proveedor de IA configurado. El cliente de Gemini es
// el de egress sin excepciones: sin proxy ni redirects y con TLS 1.2 o más.
func newAIProvider(cfg config.Config, logger *slog.Logger) appexec.AIProvider {
	if cfg.AIProvider != config.AIProviderGemini {
		return mock.Provider{}
	}
	// Es solo para desarrollo con datos de prueba: que se vea si está activo.
	logger.Warn("AI nodes send their input to the Gemini API; use fictional data only",
		slog.String("model", cfg.GeminiModel))
	return gemini.New(egress.NewClient(egress.NewPolicy(nil)), cfg.GeminiAPIKey, cfg.GeminiModel)
}

// newEngines arma un motor por worker, cada uno con su WorkerID, y uno más
// para el reaper. Comparten los repositorios: no guardan estado propio.
func newEngines(concurrency int, pool *pgxpool.Pool, http appexec.HTTPClient, ai appexec.AIProvider, logger *slog.Logger) ([]worker.Processor, worker.Reaper) {
	queue := postgres.NewExecutionRepository(pool)
	versions := postgres.NewWorkflowRepository(pool)
	prefix := workerIDPrefix()
	newEngine := func(suffix string) *appexec.Engine {
		return appexec.NewEngine(appexec.EngineDependencies{
			Queue:    queue,
			Versions: versions,
			HTTP:     http,
			AI:       ai,
			WorkerID: prefix + "-" + suffix,
			Now:      authoring.SystemNow,
			Jitter:   rand.Float64,
			Logger:   logger,
		})
	}
	processors := make([]worker.Processor, concurrency)
	for i := range processors {
		processors[i] = newEngine(strconv.Itoa(i))
	}
	return processors, newEngine("reaper")
}

// workerIDPrefix identifica a este proceso en los leases (locked_by): el host
// para diagnosticar y una parte aleatoria para que un contenedor reiniciado
// con el mismo hostname no se confunda con su versión anterior.
func workerIDPrefix() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "orkestria"
	}
	return host + "-" + ids.NewUUID()[:8]
}

// newRouter arma los casos de uso con sus adaptadores y los expone por HTTP.
func newRouter(logger *slog.Logger, cfg config.Config, pool *pgxpool.Pool) (http.Handler, error) {
	tokens, err := security.NewTokenSigner(cfg.JWTSigningKey, time.Now)
	if err != nil {
		return nil, fmt.Errorf("JWT_SIGNING_KEY: %w", err)
	}
	authService, err := auth.NewService(auth.Dependencies{
		Users:      postgres.NewUserRepository(pool),
		Passwords:  security.Argon2idHasher{},
		Tokens:     tokens,
		TokenTTL:   cfg.TokenTTL,
		MaxSession: cfg.MaxSession,
		Now:        time.Now,
	})
	if err != nil {
		return nil, fmt.Errorf("auth service: %w", err)
	}
	workflowRepo := postgres.NewWorkflowRepository(pool)
	members := postgres.NewMembershipRepository(pool)
	workflows := authoring.NewService(authoring.Dependencies{
		Store:   workflowRepo,
		Members: members,
		Limits:  workflow.DefaultLimits(),
		NewID:   ids.NewUUID,
		Now:     authoring.SystemNow,
	})
	executions := appexec.NewService(appexec.Dependencies{
		Executions: postgres.NewExecutionRepository(pool),
		Webhooks:   postgres.NewWebhookRepository(pool),
		Workflows:  workflowRepo,
		Members:    members,
		NewID:      ids.NewUUID,
		NewToken:   ids.NewToken,
		Now:        authoring.SystemNow,
	})
	return httpapi.NewRouter(logger, httpapi.Dependencies{
		DB:         pool,
		Auth:       authService,
		Tokens:     tokens,
		Workflows:  workflows,
		Executions: executions,
		Webhooks:   executions,
		Now:        time.Now,
	}), nil
}
