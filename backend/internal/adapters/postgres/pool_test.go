package postgres

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Juampi095/Orkestria/backend/internal/adapters/postgres/postgrestest"
)

func TestConnectRejectsInvalidURLWithoutLeakingIt(t *testing.T) {
	const secret = "s3cr3t-password"
	_, err := Connect(context.Background(), "postgres://user:"+secret+"@localhost:5432/db?sslmode=bogus", 0)
	if err == nil {
		t.Fatal("expected error for invalid url, got nil")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("error leaks the password: %v", err)
	}
}

func TestConnectFailsWhenDatabaseIsUnreachable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	// Puerto 1 en loopback: nadie escucha, la conexión se rechaza de inmediato.
	_, err := Connect(ctx, "postgres://user:pass@127.0.0.1:1/db?sslmode=disable&connect_timeout=2", 0)
	if err == nil {
		t.Fatal("expected error for unreachable database, got nil")
	}
}

// Test de integración: corre solo si ORKESTRIA_TEST_DATABASE_URL apunta a un
// PostgreSQL real (docker compose localmente, service container en CI).
func TestConnectIntegration(t *testing.T) {
	url := os.Getenv(postgrestest.URLEnv)
	if url == "" {
		t.Skip(postgrestest.URLEnv + " not set; skipping PostgreSQL integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := Connect(ctx, url, 0)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()

	var one int
	if err := pool.QueryRow(ctx, "SELECT 1").Scan(&one); err != nil {
		t.Fatalf("query: %v", err)
	}
	if one != 1 {
		t.Fatalf("SELECT 1 returned %d", one)
	}
}

func TestConnectSizesThePool(t *testing.T) {
	url := os.Getenv(postgrestest.URLEnv)
	if url == "" {
		t.Skip(postgrestest.URLEnv + " not set; skipping PostgreSQL integration test")
	}
	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	tests := []struct {
		name     string
		url      string
		minConns int
		want     int32
	}{
		{"grows to the minimum", url, 40, 40},
		{"keeps a larger pool from the url", url + sep + "pool_max_conns=60", 40, 60},
		{"zero keeps the url setting", url + sep + "pool_max_conns=3", 0, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			pool, err := Connect(ctx, tt.url, tt.minConns)
			if err != nil {
				t.Fatalf("connect: %v", err)
			}
			defer pool.Close()
			if got := pool.Config().MaxConns; got != tt.want {
				t.Errorf("MaxConns = %d, want %d", got, tt.want)
			}
		})
	}
}
