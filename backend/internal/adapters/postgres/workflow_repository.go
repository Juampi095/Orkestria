package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Juampi095/Orkestria/backend/internal/application/authoring"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

// WorkflowRepository persiste workflows y sus versiones.
//
// Todas las lecturas y escrituras filtran por workspace_id: un workflow de
// otro workspace se trata igual que uno inexistente. Las operaciones que
// cambian estado siguen el patrón "update function": abren una transacción,
// bloquean la fila del workflow (SELECT ... FOR UPDATE), aplican la regla de
// dominio que recibe fn y guardan el resultado. El bloqueo serializa las
// escrituras concurrentes sobre el mismo workflow.
type WorkflowRepository struct {
	pool *pgxpool.Pool
}

func NewWorkflowRepository(pool *pgxpool.Pool) *WorkflowRepository {
	return &WorkflowRepository{pool: pool}
}

// rowQuerier lo cumplen el pool y una transacción: permite leer un workflow
// con o sin transacción usando la misma función.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Create guarda un workflow nuevo junto con su primera versión, de forma atómica.
func (r *WorkflowRepository) Create(ctx context.Context, w *workflow.Workflow, v *workflow.Version) error {
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO workflows (id, workspace_id, name, description, status, published_version_id, created_by, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			w.ID(), w.WorkspaceID(), w.Name(), w.Description(), w.Status(), nullIfEmpty(w.PublishedVersionID()),
			w.CreatedBy(), w.CreatedAt(), w.UpdatedAt(),
		); err != nil {
			return fmt.Errorf("insert workflow: %w", err)
		}
		return insertVersion(ctx, tx, v)
	})
	if err != nil {
		return fmt.Errorf("create workflow: %w", err)
	}
	return nil
}

// Get devuelve un workflow del workspace o workflow.ErrWorkflowNotFound.
func (r *WorkflowRepository) Get(ctx context.Context, workspaceID, workflowID string) (*workflow.Workflow, error) {
	return getWorkflow(ctx, r.pool, workspaceID, workflowID, false)
}

// List devuelve hasta limit workflows del workspace, los editados más
// recientemente primero, empezando después de after (paginación keyset).
//
// La comparación de filas (updated_at, id) < (...) usa el índice
// workflows_workspace_recent_idx y, a diferencia de OFFSET, cuesta lo mismo
// en la página 1 que en la 100. Son dos consultas y no una con un predicado
// opcional ($2 IS NULL OR ...): con un plan genérico ese OR impide usar la
// comparación como condición del índice. El id del cursor tiene que ser un
// UUID (lo valida la capa HTTP); si no, la consulta falla.
func (r *WorkflowRepository) List(ctx context.Context, workspaceID string, after *authoring.WorkflowCursor, limit int) ([]*workflow.Workflow, error) {
	const orderAndLimit = ` ORDER BY updated_at DESC, id DESC LIMIT `
	var (
		rows pgx.Rows
		err  error
	)
	if after == nil {
		rows, err = r.pool.Query(ctx, `
			SELECT `+workflowColumns+` FROM workflows
			WHERE workspace_id = $1`+orderAndLimit+`$2`,
			workspaceID, limit)
	} else {
		rows, err = r.pool.Query(ctx, `
			SELECT `+workflowColumns+` FROM workflows
			WHERE workspace_id = $1 AND (updated_at, id) < ($2, $3)`+orderAndLimit+`$4`,
			workspaceID, after.UpdatedAt, after.ID, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("list workflows: %w", err)
	}
	workflows, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*workflow.Workflow, error) {
		return scanWorkflow(row)
	})
	if err != nil {
		return nil, fmt.Errorf("list workflows: %w", err)
	}
	return workflows, nil
}

// GetVersion devuelve una versión de un workflow del workspace o workflow.ErrVersionNotFound.
func (r *WorkflowRepository) GetVersion(ctx context.Context, workspaceID, workflowID, versionID string) (*workflow.Version, error) {
	v, err := scanVersion(r.pool.QueryRow(ctx, `
		SELECT `+versionColumns+` FROM workflow_versions v
		JOIN workflows w ON w.id = v.workflow_id
		WHERE w.workspace_id = $1 AND v.workflow_id = $2 AND v.id = $3`,
		workspaceID, workflowID, versionID))
	return versionOrNotFound(v, err)
}

// LatestVersion devuelve la versión con mayor número de un workflow del
// workspace o workflow.ErrVersionNotFound.
func (r *WorkflowRepository) LatestVersion(ctx context.Context, workspaceID, workflowID string) (*workflow.Version, error) {
	v, err := scanVersion(r.pool.QueryRow(ctx, `
		SELECT `+versionColumns+` FROM workflow_versions v
		JOIN workflows w ON w.id = v.workflow_id
		WHERE w.workspace_id = $1 AND v.workflow_id = $2
		ORDER BY v.version_number DESC
		LIMIT 1`,
		workspaceID, workflowID))
	return versionOrNotFound(v, err)
}

// Update bloquea el workflow, le aplica fn y guarda su nuevo estado. Si fn
// devuelve error no se guarda nada y ese error se propaga.
func (r *WorkflowRepository) Update(ctx context.Context, workspaceID, workflowID string, fn func(w *workflow.Workflow) error) (*workflow.Workflow, error) {
	var updated *workflow.Workflow
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		w, err := getWorkflow(ctx, tx, workspaceID, workflowID, true)
		if err != nil {
			return err
		}
		if err := fn(w); err != nil {
			return err
		}
		updated = w
		return updateWorkflow(ctx, tx, w)
	})
	if err != nil {
		return nil, fmt.Errorf("update workflow: %w", err)
	}
	return updated, nil
}

// AddVersion bloquea el workflow, calcula el siguiente número de versión y
// llama a fn para crearla (normalmente con Workflow.NewVersion). Guarda la
// versión y el workflow en la misma transacción. Como el workflow está
// bloqueado, dos guardados concurrentes nunca obtienen el mismo número.
func (r *WorkflowRepository) AddVersion(ctx context.Context, workspaceID, workflowID string, fn func(w *workflow.Workflow, number int) (*workflow.Version, error)) (*workflow.Version, error) {
	var added *workflow.Version
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		w, err := getWorkflow(ctx, tx, workspaceID, workflowID, true)
		if err != nil {
			return err
		}
		var next int
		if err := tx.QueryRow(ctx,
			`SELECT COALESCE(MAX(version_number), 0) + 1 FROM workflow_versions WHERE workflow_id = $1`,
			w.ID(),
		).Scan(&next); err != nil {
			return fmt.Errorf("next version number: %w", err)
		}
		v, err := fn(w, next)
		if err != nil {
			return err
		}
		if v == nil {
			return errors.New("update function returned no version")
		}
		if err := insertVersion(ctx, tx, v); err != nil {
			return err
		}
		added = v
		return updateWorkflow(ctx, tx, w)
	})
	if err != nil {
		return nil, fmt.Errorf("add workflow version: %w", err)
	}
	return added, nil
}

// UpdateWithVersion bloquea el workflow, carga una de sus versiones y le aplica
// fn a ambos (normalmente Workflow.Publish). Guarda el workflow y la fecha de
// publicación de la versión, que es lo único mutable de una versión.
func (r *WorkflowRepository) UpdateWithVersion(ctx context.Context, workspaceID, workflowID, versionID string, fn func(w *workflow.Workflow, v *workflow.Version) error) (*workflow.Workflow, error) {
	var updated *workflow.Workflow
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		w, err := getWorkflow(ctx, tx, workspaceID, workflowID, true)
		if err != nil {
			return err
		}
		v, err := versionOrNotFound(scanVersion(tx.QueryRow(ctx,
			`SELECT `+versionColumns+` FROM workflow_versions v WHERE v.workflow_id = $1 AND v.id = $2`,
			w.ID(), versionID)))
		if err != nil {
			return err
		}
		if err := fn(w, v); err != nil {
			return err
		}
		publishedAt, _ := v.PublishedAt()
		if _, err := tx.Exec(ctx,
			`UPDATE workflow_versions SET published_at = $2 WHERE id = $1`,
			v.ID(), nullIfZero(publishedAt),
		); err != nil {
			return fmt.Errorf("update version: %w", err)
		}
		updated = w
		return updateWorkflow(ctx, tx, w)
	})
	if err != nil {
		return nil, fmt.Errorf("update workflow with version: %w", err)
	}
	return updated, nil
}

const workflowColumns = `id, workspace_id, name, description, status, published_version_id, created_by, created_at, updated_at`

func getWorkflow(ctx context.Context, db rowQuerier, workspaceID, workflowID string, forUpdate bool) (*workflow.Workflow, error) {
	query := `SELECT ` + workflowColumns + ` FROM workflows WHERE workspace_id = $1 AND id = $2`
	if forUpdate {
		query += ` FOR UPDATE`
	}
	w, err := scanWorkflow(db.QueryRow(ctx, query, workspaceID, workflowID))
	if isNotFound(err) {
		return nil, workflow.ErrWorkflowNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get workflow: %w", err)
	}
	return w, nil
}

func scanWorkflow(row pgx.Row) (*workflow.Workflow, error) {
	var s workflow.WorkflowSnapshot
	var publishedVersionID *string
	if err := row.Scan(&s.ID, &s.WorkspaceID, &s.Name, &s.Description, &s.Status, &publishedVersionID,
		&s.CreatedBy, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return nil, err
	}
	if publishedVersionID != nil {
		s.PublishedVersionID = *publishedVersionID
	}
	s.CreatedAt, s.UpdatedAt = s.CreatedAt.UTC(), s.UpdatedAt.UTC()
	return workflow.RestoreWorkflow(s), nil
}

// updateWorkflow guarda el estado completo del agregado: es más simple y
// seguro que rastrear qué campos cambió cada operación.
func updateWorkflow(ctx context.Context, tx pgx.Tx, w *workflow.Workflow) error {
	if _, err := tx.Exec(ctx, `
		UPDATE workflows
		SET name = $2, description = $3, status = $4, published_version_id = $5, updated_at = $6
		WHERE id = $1`,
		w.ID(), w.Name(), w.Description(), w.Status(), nullIfEmpty(w.PublishedVersionID()), w.UpdatedAt(),
	); err != nil {
		return fmt.Errorf("save workflow: %w", err)
	}
	return nil
}

const versionColumns = `v.id, v.workflow_id, v.version_number, v.definition, v.created_by, v.created_at, v.published_at`

func insertVersion(ctx context.Context, tx pgx.Tx, v *workflow.Version) error {
	def := v.Definition()
	definition, err := json.Marshal(def)
	if err != nil {
		return fmt.Errorf("encode definition: %w", err)
	}
	publishedAt, _ := v.PublishedAt()
	if _, err := tx.Exec(ctx, `
		INSERT INTO workflow_versions (id, workflow_id, version_number, schema_version, definition, created_by, created_at, published_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		v.ID(), v.WorkflowID(), v.Number(), def.SchemaVersion, definition, v.CreatedBy(), v.CreatedAt(), nullIfZero(publishedAt),
	); err != nil {
		return fmt.Errorf("insert version: %w", err)
	}
	return nil
}

func scanVersion(row pgx.Row) (*workflow.Version, error) {
	var s workflow.VersionSnapshot
	var definition []byte
	var publishedAt *time.Time
	if err := row.Scan(&s.ID, &s.WorkflowID, &s.Number, &definition, &s.CreatedBy, &s.CreatedAt, &publishedAt); err != nil {
		return nil, err
	}
	// Decodificación tolerante a propósito: la definición ya se validó al
	// guardarse, y una versión vieja tiene que poder leerse aunque el parser
	// estricto cambie en el futuro.
	if err := json.Unmarshal(definition, &s.Definition); err != nil {
		return nil, fmt.Errorf("decode definition of version %s: %w", s.ID, err)
	}
	s.CreatedAt = s.CreatedAt.UTC()
	if publishedAt != nil {
		s.PublishedAt = publishedAt.UTC()
	}
	return workflow.RestoreVersion(s), nil
}

func versionOrNotFound(v *workflow.Version, err error) (*workflow.Version, error) {
	if isNotFound(err) {
		return nil, workflow.ErrVersionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get version: %w", err)
	}
	return v, nil
}

// Códigos SQLSTATE de PostgreSQL que traduce este paquete.
const (
	// Al convertir un texto mal formado, por ejemplo un ID que no es UUID.
	sqlStateInvalidTextRepresentation = "22P02"
	sqlStateUniqueViolation           = "23505"
)

// isUniqueViolation indica si err viola la restricción única constraint.
func isUniqueViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == sqlStateUniqueViolation && pgErr.ConstraintName == constraint
}

// isNotFound trata igual "no hay fila" y "el ID ni siquiera es un UUID": un ID
// mal formado no puede existir, y no debe terminar como error interno. En
// estas consultas los únicos parámetros convertidos desde texto son IDs.
func isNotFound(err error) bool {
	var pgErr *pgconn.PgError
	return errors.Is(err, pgx.ErrNoRows) ||
		(errors.As(err, &pgErr) && pgErr.Code == sqlStateInvalidTextRepresentation)
}

// nullIfEmpty y nullIfZero traducen los "sin valor" del dominio a NULL.
func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nullIfZero(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
