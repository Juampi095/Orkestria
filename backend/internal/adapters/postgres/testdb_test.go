package postgres

import (
	"context"
	"crypto/rand"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const testDBTimeout = 30 * time.Second

// newTestDatabase crea una base vacía y exclusiva para el test, y la borra al
// terminar. Localmente ORKESTRIA_TEST_DATABASE_URL apunta a la base de
// desarrollo: migrar hacia abajo ahí borraría datos reales, por eso cada test
// trabaja sobre su propia base. Requiere permiso CREATEDB (el usuario de la
// imagen de Postgres lo tiene).
func newTestDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	baseURL := os.Getenv("ORKESTRIA_TEST_DATABASE_URL")
	if baseURL == "" {
		t.Skip("ORKESTRIA_TEST_DATABASE_URL not set; skipping PostgreSQL integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), testDBTimeout)
	defer cancel()

	admin, err := Connect(ctx, baseURL)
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
		ctx, cancel := context.WithTimeout(context.Background(), testDBTimeout)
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

// discardLogger evita ensuciar la salida de los tests con logs de goose.
func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
