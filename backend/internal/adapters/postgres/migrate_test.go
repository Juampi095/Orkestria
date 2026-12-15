package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3"

	"github.com/Juampi095/Orkestria/backend/internal/adapters/postgres/postgrestest"
)

var schemaTables = []string{
	"users", "workspaces", "workspace_members", "workflows", "workflow_versions",
	"workflow_webhook_endpoints", "workflow_executions", "node_executions", "execution_jobs", "execution_events",
}

// migratedTestDatabase devuelve una base temporal con todas las migraciones aplicadas.
func migratedTestDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := postgrestest.NewDatabase(t)
	migrator, err := NewMigrator(pool, discardLogger())
	if err != nil {
		t.Fatalf("new migrator: %v", err)
	}
	t.Cleanup(func() { closeMigrator(t, migrator) })
	if _, err := migrator.Up(context.Background()); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	return pool
}

func closeMigrator(t *testing.T, migrator *goose.Provider) {
	t.Helper()
	if err := migrator.Close(); err != nil {
		t.Errorf("close migrator: %v", err)
	}
}

func tableExists(t *testing.T, pool *pgxpool.Pool, table string) bool {
	t.Helper()
	var exists bool
	if err := pool.QueryRow(context.Background(), "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists); err != nil {
		t.Fatalf("check table %s: %v", table, err)
	}
	return exists
}

// TestMigrationsUpDownUp verifica que cada migración aplica y se revierte
// limpio, y que se puede volver a aplicar después de revertir.
func TestMigrationsUpDownUp(t *testing.T) {
	pool := postgrestest.NewDatabase(t)
	ctx := context.Background()
	migrator, err := NewMigrator(pool, discardLogger())
	if err != nil {
		t.Fatalf("new migrator: %v", err)
	}
	t.Cleanup(func() { closeMigrator(t, migrator) })
	total := len(migrator.ListSources())

	assertSchema := func(step string, wantTables bool) {
		t.Helper()
		for _, table := range schemaTables {
			if got := tableExists(t, pool, table); got != wantTables {
				t.Errorf("%s: table %s exists = %v, want %v", step, table, got, wantTables)
			}
		}
	}

	results, err := migrator.Up(ctx)
	if err != nil {
		t.Fatalf("first up: %v", err)
	}
	if len(results) != total {
		t.Fatalf("first up applied %d migrations, want %d", len(results), total)
	}
	assertSchema("after up", true)

	if _, err := migrator.DownTo(ctx, 0); err != nil {
		t.Fatalf("down to 0: %v", err)
	}
	assertSchema("after down", false)

	if _, err := migrator.Up(ctx); err != nil {
		t.Fatalf("second up: %v", err)
	}
	assertSchema("after second up", true)
	if pending, err := migrator.HasPending(ctx); err != nil || pending {
		t.Fatalf("pending after up = %v, err %v", pending, err)
	}
}

// Fixtures con IDs fijos para que los statements de los tests sean legibles.
const (
	userID      = "00000000-0000-0000-0000-0000000000a1"
	workspaceID = "00000000-0000-0000-0000-0000000000b1"
	workflowA   = "00000000-0000-0000-0000-0000000000c1"
	workflowB   = "00000000-0000-0000-0000-0000000000c2"
	versionA1   = "00000000-0000-0000-0000-0000000000d1"
	versionB1   = "00000000-0000-0000-0000-0000000000d2"
)

const definitionJSON = `'{"schema_version": "1.0", "nodes": [], "edges": []}'`

// Códigos SQLSTATE de PostgreSQL que esperan los tests (además de los de
// producción, como sqlStateUniqueViolation).
const (
	sqlStateCheckViolation      = "23514"
	sqlStateForeignKeyViolation = "23503"
	sqlStateRestrictViolation   = "23001" // ON DELETE RESTRICT
)

func TestSchemaConstraints(t *testing.T) {
	pool := migratedTestDatabase(t)
	ctx := context.Background()

	fixtures := []string{
		`INSERT INTO users (id, email, password_hash) VALUES ('` + userID + `', 'ana@example.com', 'x')`,
		`INSERT INTO workspaces (id, name) VALUES ('` + workspaceID + `', 'Acme')`,
		`INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ('` + workspaceID + `', '` + userID + `', 'owner')`,
		`INSERT INTO workflows (id, workspace_id, name, status, created_by) VALUES
			('` + workflowA + `', '` + workspaceID + `', 'A', 'DRAFT', '` + userID + `'),
			('` + workflowB + `', '` + workspaceID + `', 'B', 'DRAFT', '` + userID + `')`,
		`INSERT INTO workflow_versions (id, workflow_id, version_number, schema_version, definition, created_by) VALUES
			('` + versionA1 + `', '` + workflowA + `', 1, '1.0', ` + definitionJSON + `, '` + userID + `'),
			('` + versionB1 + `', '` + workflowB + `', 1, '1.0', ` + definitionJSON + `, '` + userID + `')`,
	}
	for _, stmt := range fixtures {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("fixture failed: %v\n%s", err, stmt)
		}
	}

	assertStatements(t, pool, []constraintCase{
		{
			name:         "email must be normalized",
			stmt:         `INSERT INTO users (email, password_hash) VALUES ('Bob@Example.com ', 'x')`,
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "email is unique",
			stmt:         `INSERT INTO users (email, password_hash) VALUES ('ana@example.com', 'x')`,
			wantSQLState: sqlStateUniqueViolation,
		},
		{
			name:         "member role is restricted",
			stmt:         `UPDATE workspace_members SET role = 'admin'`,
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "unknown workflow status",
			stmt:         `UPDATE workflows SET status = 'RUNNING' WHERE id = '` + workflowA + `'`,
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "active workflow needs a published version",
			stmt:         `UPDATE workflows SET status = 'ACTIVE' WHERE id = '` + workflowA + `'`,
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name: "draft workflow cannot have a published version",
			stmt: `UPDATE workflows SET published_version_id = '` + versionA1 + `' WHERE id = '` + workflowA + `'`,
			// El estado sigue en DRAFT.
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "published version must belong to the same workflow",
			stmt:         `UPDATE workflows SET status = 'ACTIVE', published_version_id = '` + versionB1 + `' WHERE id = '` + workflowA + `'`,
			wantSQLState: sqlStateForeignKeyViolation,
		},
		{
			name:         "version number is unique per workflow",
			stmt:         `INSERT INTO workflow_versions (workflow_id, version_number, schema_version, definition, created_by) VALUES ('` + workflowA + `', 1, '1.0', ` + definitionJSON + `, '` + userID + `')`,
			wantSQLState: sqlStateUniqueViolation,
		},
		{
			name:         "version number must be positive",
			stmt:         `INSERT INTO workflow_versions (workflow_id, version_number, schema_version, definition, created_by) VALUES ('` + workflowA + `', 0, '1.0', ` + definitionJSON + `, '` + userID + `')`,
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "definition must be a JSON object",
			stmt:         `INSERT INTO workflow_versions (workflow_id, version_number, schema_version, definition, created_by) VALUES ('` + workflowA + `', 2, '1.0', '[]', '` + userID + `')`,
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "schema_version must match the definition",
			stmt:         `INSERT INTO workflow_versions (workflow_id, version_number, schema_version, definition, created_by) VALUES ('` + workflowA + `', 2, '2.0', ` + definitionJSON + `, '` + userID + `')`,
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "workflow with versions cannot be deleted",
			stmt:         `DELETE FROM workflows WHERE id = '` + workflowB + `'`,
			wantSQLState: sqlStateRestrictViolation,
		},
		{
			name: "publishing a version of the same workflow works",
			stmt: `UPDATE workflows SET status = 'ACTIVE', published_version_id = '` + versionA1 + `' WHERE id = '` + workflowA + `'`,
		},
		{
			name: "an archived draft has no published version",
			stmt: `UPDATE workflows SET status = 'ARCHIVED' WHERE id = '` + workflowB + `'`,
		},
	})
}

// constraintCase es un statement y el SQLSTATE que debe producir.
type constraintCase struct {
	name         string
	stmt         string
	wantSQLState string // vacío: el statement debe funcionar
}

// assertStatements ejecuta los casos en orden: los que deben funcionar pueden
// preparar el estado de los siguientes.
func assertStatements(t *testing.T, pool *pgxpool.Pool, tests []constraintCase) {
	t.Helper()
	ctx := context.Background()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := pool.Exec(ctx, tt.stmt)
			if tt.wantSQLState == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != tt.wantSQLState {
				t.Fatalf("err = %v, want SQLSTATE %s", err, tt.wantSQLState)
			}
		})
	}
}
