// Command migrate aplica, revierte o lista las migraciones del esquema de
// PostgreSQL. Corre como paso separado, antes de arrancar el API: así un
// deploy migra una sola vez y el API nunca arranca con un esquema a medias.
//
// Uso: migrate up | down | status
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/pressly/goose/v3"

	"github.com/Juampi095/Orkestria/backend/internal/adapters/postgres"
	"github.com/Juampi095/Orkestria/backend/internal/platform/config"
)

const (
	dbConnectTimeout = 10 * time.Second
	usage            = "usage: migrate up|down|status"
)

type command func(ctx context.Context, migrator *goose.Provider, logger *slog.Logger) error

var commands = map[string]command{
	"up":     up,
	"down":   down,
	"status": status,
}

func main() {
	level := new(slog.LevelVar)
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, logger, level, os.Args[1:]); err != nil {
		logger.Error("migrate terminated with error", slog.Any("error", err))
		stop()
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger, level *slog.LevelVar, args []string) error {
	// Validamos el subcomando antes de conectarnos: un typo falla al instante.
	if len(args) != 1 {
		return errors.New(usage)
	}
	cmd, ok := commands[args[0]]
	if !ok {
		return fmt.Errorf("unknown command %q; %s", args[0], usage)
	}

	cfg, err := config.LoadBase(os.Getenv)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	level.Set(cfg.LogLevel)

	connectCtx, cancel := context.WithTimeout(ctx, dbConnectTimeout)
	defer cancel()
	pool, err := postgres.Connect(connectCtx, cfg.DatabaseURL, 0)
	if err != nil {
		return fmt.Errorf("connect to postgres: %w", err)
	}
	defer pool.Close()

	migrator, err := postgres.NewMigrator(pool, logger)
	if err != nil {
		return err
	}
	defer func() {
		if err := migrator.Close(); err != nil {
			logger.Warn("close migrator", slog.Any("error", err))
		}
	}()

	return cmd(ctx, migrator, logger)
}

func up(ctx context.Context, migrator *goose.Provider, logger *slog.Logger) error {
	results, err := migrator.Up(ctx)
	if err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	logger.Info("migrations applied", slog.Int("count", len(results)))
	return nil
}

// down revierte solo la última migración: revertir todo de una vez es
// demasiado destructivo para un comando de uso diario.
func down(ctx context.Context, migrator *goose.Provider, logger *slog.Logger) error {
	result, err := migrator.Down(ctx)
	if err != nil {
		return fmt.Errorf("roll back last migration: %w", err)
	}
	logger.Info("migration rolled back", slog.Int64("version", result.Source.Version))
	return nil
}

func status(ctx context.Context, migrator *goose.Provider, logger *slog.Logger) error {
	statuses, err := migrator.Status(ctx)
	if err != nil {
		return fmt.Errorf("read migration status: %w", err)
	}
	for _, s := range statuses {
		attrs := []any{
			slog.Int64("version", s.Source.Version),
			slog.String("file", s.Source.Path),
			slog.String("state", string(s.State)),
		}
		if !s.AppliedAt.IsZero() {
			attrs = append(attrs, slog.Time("applied_at", s.AppliedAt))
		}
		logger.Info("migration", attrs...)
	}
	return nil
}
