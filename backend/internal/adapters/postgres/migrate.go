package postgres

import (
	"embed"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// Las migraciones viajan dentro del binario: el binario y el esquema que
// espera siempre van juntos, sin depender de archivos en el host.
//
//go:embed migrations/*.sql
var migrationsFS embed.FS

// NewMigrator devuelve un provider de goose sobre las migraciones embebidas.
// Cada migración corre en su propia transacción y un advisory lock de sesión
// evita que dos procesos migren a la vez. El llamador debe cerrar el provider;
// eso no cierra el pool.
func NewMigrator(pool *pgxpool.Pool, logger *slog.Logger) (*goose.Provider, error) {
	migrations, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		return nil, fmt.Errorf("open embedded migrations: %w", err)
	}
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return nil, fmt.Errorf("create migration locker: %w", err)
	}
	provider, err := goose.NewProvider(
		goose.DialectPostgres,
		// database/sql sobre el mismo pool: goose necesita *sql.DB.
		stdlib.OpenDBFromPool(pool),
		migrations,
		goose.WithSessionLocker(locker),
		goose.WithSlog(logger),
	)
	if err != nil {
		return nil, fmt.Errorf("create migration provider: %w", err)
	}
	return provider, nil
}
