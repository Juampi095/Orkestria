// Package workflow modela la autoría de workflows: el agregado Workflow con su
// ciclo de vida, las versiones inmutables y las reglas de validación de su
// definición (grafo, configuración de nodos y expresiones). No depende de
// HTTP, PostgreSQL ni proveedores externos.
package workflow

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Status es el estado del ciclo de vida de un workflow (spec §2.2).
type Status string

const (
	StatusDraft    Status = "DRAFT"
	StatusActive   Status = "ACTIVE"
	StatusPaused   Status = "PAUSED"
	StatusArchived Status = "ARCHIVED"
)

// Límites de los metadatos editables por el usuario. La spec no los fija;
// son una inferencia razonable para acotar la entrada (ver docs/architecture).
const (
	maxNameLength        = 100
	maxDescriptionLength = 1000
)

// Workflow es el agregado raíz: el contenedor con nombre de una automatización.
// Los campos son privados para que el estado solo cambie a través de los
// métodos que aplican las transiciones permitidas.
type Workflow struct {
	id                 string
	workspaceID        string
	name               string
	description        string
	status             Status
	publishedVersionID string // vacío mientras nunca se publicó
	createdBy          string
	createdAt          time.Time
	updatedAt          time.Time
}

// NewWorkflowParams son los datos para crear un workflow. El ID y el instante
// los provee la capa de aplicación para que el dominio sea determinista.
type NewWorkflowParams struct {
	ID          string
	WorkspaceID string
	Name        string
	Description string
	CreatedBy   string
	Now         time.Time
}

// NewWorkflow crea un workflow en estado DRAFT.
func NewWorkflow(p NewWorkflowParams) (*Workflow, error) {
	name := strings.TrimSpace(p.Name)
	description := strings.TrimSpace(p.Description)

	var ps problems
	switch {
	case name == "":
		ps.add(CodeRequired, "/name", "name is required")
	case utf8.RuneCountInString(name) > maxNameLength:
		ps.add(CodeTooLong, "/name", "name must be at most %d characters", maxNameLength)
	case containsNUL(name):
		ps.add(CodeInvalidValue, "/name", "name must not contain NUL characters")
	}
	switch {
	case utf8.RuneCountInString(description) > maxDescriptionLength:
		ps.add(CodeTooLong, "/description", "description must be at most %d characters", maxDescriptionLength)
	case containsNUL(description):
		ps.add(CodeInvalidValue, "/description", "description must not contain NUL characters")
	}
	if err := ps.err(); err != nil {
		return nil, err
	}

	now := p.Now.UTC()
	return &Workflow{
		id:          p.ID,
		workspaceID: p.WorkspaceID,
		name:        name,
		description: description,
		status:      StatusDraft,
		createdBy:   p.CreatedBy,
		createdAt:   now,
		updatedAt:   now,
	}, nil
}

func (w *Workflow) ID() string                 { return w.id }
func (w *Workflow) WorkspaceID() string        { return w.workspaceID }
func (w *Workflow) Name() string               { return w.name }
func (w *Workflow) Description() string        { return w.description }
func (w *Workflow) Status() Status             { return w.status }
func (w *Workflow) PublishedVersionID() string { return w.publishedVersionID }
func (w *Workflow) CreatedBy() string          { return w.createdBy }
func (w *Workflow) CreatedAt() time.Time       { return w.createdAt }
func (w *Workflow) UpdatedAt() time.Time       { return w.updatedAt }

// NewVersionParams son los datos para guardar una versión. Number lo asigna la
// capa de aplicación (siguiente número del workflow); su unicidad la garantiza
// la base con UNIQUE (workflow_id, version_number).
type NewVersionParams struct {
	ID         string
	Number     int
	Definition Definition
	CreatedBy  string
	Now        time.Time
}

// NewVersion guarda una nueva versión inmutable. Solo valida estructura: un
// borrador a medio editar se puede guardar; las reglas completas se exigen al
// publicar. Un workflow archivado es de solo lectura.
func (w *Workflow) NewVersion(p NewVersionParams, l Limits) (*Version, error) {
	if w.status == StatusArchived {
		return nil, ErrWorkflowArchived
	}
	if p.Number < 1 {
		return nil, fmt.Errorf("version number must be positive, got %d", p.Number)
	}
	if ps := p.Definition.validateStructure(l); len(ps) > 0 {
		return nil, ps.err()
	}

	now := p.Now.UTC()
	// Guardar una versión cuenta como edición del workflow.
	w.updatedAt = now
	return &Version{
		id:         p.ID,
		workflowID: w.id,
		number:     p.Number,
		definition: p.Definition.clone(),
		createdBy:  p.CreatedBy,
		createdAt:  now,
	}, nil
}

// Publish apunta el workflow a la versión v. Cualquier versión del workflow
// puede publicarse (también una anterior, como rollback), siempre que pase la
// validación completa. DRAFT pasa a ACTIVE; ACTIVE y PAUSED conservan su
// estado: publicar un arreglo durante una pausa no reanuda las ejecuciones,
// eso requiere Resume explícito.
func (w *Workflow) Publish(v *Version, l Limits, now time.Time) error {
	if w.status == StatusArchived {
		return fmt.Errorf("%w: cannot publish an archived workflow", ErrInvalidTransition)
	}
	if v.workflowID != w.id {
		return ErrVersionNotInWorkflow
	}
	if ps := v.definition.validateForPublish(l); len(ps) > 0 {
		return ps.err()
	}

	now = now.UTC()
	if v.publishedAt.IsZero() {
		v.publishedAt = now
	}
	w.publishedVersionID = v.id
	if w.status == StatusDraft {
		w.status = StatusActive
	}
	w.updatedAt = now
	return nil
}

// Pause deja de aceptar ejecuciones nuevas; las que están en curso siguen.
func (w *Workflow) Pause(now time.Time) error {
	return w.transition("pause", StatusPaused, now, StatusActive)
}

// Resume vuelve a aceptar ejecuciones de la versión publicada.
func (w *Workflow) Resume(now time.Time) error {
	return w.transition("resume", StatusActive, now, StatusPaused)
}

// Archive deja el workflow en solo lectura. Es definitivo en el MVP.
func (w *Workflow) Archive(now time.Time) error {
	return w.transition("archive", StatusArchived, now, StatusDraft, StatusActive, StatusPaused)
}

func (w *Workflow) transition(op string, to Status, now time.Time, from ...Status) error {
	if !slices.Contains(from, w.status) {
		return fmt.Errorf("%w: cannot %s a workflow in status %s", ErrInvalidTransition, op, w.status)
	}
	w.status = to
	w.updatedAt = now.UTC()
	return nil
}
