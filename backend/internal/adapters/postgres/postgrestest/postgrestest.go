// Package postgrestest ayuda a los tests de integración contra PostgreSQL.
// No importa el paquete postgres a propósito: así lo pueden usar tanto los
// tests internos de postgres como los de otros paquetes sin ciclos.
package postgrestest

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// URLEnv es la variable que activa los tests de integración.
const URLEnv = "ORKESTRIA_TEST_DATABASE_URL"

const timeout = 30 * time.Second

// NewDatabase crea una base vacía y exclusiva para el test, y la borra al
// terminar. Sin URLEnv el test se saltea. Localmente URLEnv apunta a la base
// de desarrollo: migrar hacia abajo ahí borraría datos reales, por eso cada
// test trabaja sobre su propia base. Requiere permiso CREATEDB (el usuario de
// la imagen de Postgres lo tiene).
func NewDatabase(t testing.TB) *pgxpool.Pool {
	t.Helper()
	baseURL := os.Getenv(URLEnv)
	if baseURL == "" {
		t.Skip(URLEnv + " not set; skipping PostgreSQL integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	admin, err := pgxpool.New(ctx, baseURL)
	if err != nil {
		t.Fatalf("connect admin: %v", err)
	}
	name := "orkestria_test_" + strings.ToLower(rand.Text()[:12])
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		admin.Close()
		t.Fatalf("create test database: %v", err)
	}
	// Se registra apenas existe la base, para borrarla aunque falle algo
	// después. Los cleanups corren en orden inverso: el pool de abajo se
	// cierra antes de este DROP.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP DATABASE "+ident+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database %s: %v", name, err)
		}
		admin.Close()
	})

	cfg, err := pgxpool.ParseConfig(baseURL)
	if err != nil {
		t.Fatalf("parse test database url: %v", err)
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}
