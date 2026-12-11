// Command api es el punto de entrada del API HTTP de Orkestria.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Juampi095/Orkestria/backend/internal/adapters/httpapi"
	"github.com/Juampi095/Orkestria/backend/internal/adapters/postgres"
	"github.com/Juampi095/Orkestria/backend/internal/adapters/security"
	"github.com/Juampi095/Orkestria/backend/internal/application/auth"
	"github.com/Juampi095/Orkestria/backend/internal/application/authoring"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
	"github.com/Juampi095/Orkestria/backend/internal/platform/config"
	"github.com/Juampi095/Orkestria/backend/internal/platform/ids"
)

// dbConnectTimeout acota la espera inicial a PostgreSQL para fallar rápido y con un error claro.
const dbConnectTimeout = 10 * time.Second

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

	connectCtx, cancel := context.WithTimeout(ctx, dbConnectTimeout)
	defer cancel()
	pool, err := postgres.Connect(connectCtx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect to postgres: %w", err)
	}
	// Se cierra después de que el servidor terminó de atender requests (defer corre al final de run).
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

	if err := httpapi.Serve(ctx, ln, router, cfg.ShutdownTimeout); err != nil {
		return err
	}
	logger.Info("shutdown complete")
	return nil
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
	workflows := authoring.NewService(authoring.Dependencies{
		Store:   postgres.NewWorkflowRepository(pool),
		Members: postgres.NewMembershipRepository(pool),
		Limits:  workflow.DefaultLimits(),
		NewID:   ids.NewUUID,
		Now:     authoring.SystemNow,
	})
	return httpapi.NewRouter(logger, httpapi.Dependencies{
		DB:        pool,
		Auth:      authService,
		Tokens:    tokens,
		Workflows: workflows,
		Now:       time.Now,
	}), nil
}
