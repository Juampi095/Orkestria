// Package postgres contiene el adaptador de persistencia sobre PostgreSQL.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Connect crea un pool de conexiones y verifica que la base responda.
// minConns es el tamaño mínimo del pool (0 = el default de pgx, max(4, CPUs)):
// el API lo usa para que los workers no dejen sin conexiones a los requests
// HTTP. Un pool_max_conns mayor en la URL se respeta.
// pgxpool abre conexiones de forma perezosa, por eso hacemos Ping explícito:
// así un DATABASE_URL incorrecto o una base caída fallan al arrancar y no en
// el primer request. El ctx acota cuánto esperamos esa verificación.
func Connect(ctx context.Context, databaseURL string, minConns int) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		// No envolvemos err: puede repetir partes de la URL. Damos un mensaje genérico.
		return nil, errors.New("parse database url: invalid connection string")
	}

	if minConns > 0 && cfg.MaxConns < int32(minConns) {
		cfg.MaxConns = int32(minConns)
	}

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create connection pool: %w", err)
	}

	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}

	return pool, nil
}
