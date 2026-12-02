// Command api es el punto de entrada del API HTTP de Orkestria.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Juampi095/Orkestria/backend/internal/adapters/httpapi"
	"github.com/Juampi095/Orkestria/backend/internal/adapters/postgres"
	"github.com/Juampi095/Orkestria/backend/internal/platform/config"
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

	ln, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}
	logger.Info("http server listening", slog.String("addr", ln.Addr().String()))

	if err := httpapi.Serve(ctx, ln, httpapi.NewRouter(logger, pool), cfg.ShutdownTimeout); err != nil {
		return err
	}
	logger.Info("shutdown complete")
	return nil
}
