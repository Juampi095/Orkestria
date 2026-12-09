package workflow

import "time"

// Version es un snapshot inmutable de la definición de un workflow (ADR-003).
// Una ejecución siempre referencia la versión exacta que usó, por eso la
// definición nunca cambia después de creada. Solo se crea vía Workflow.NewVersion.
type Version struct {
	id          string
	workflowID  string
	number      int
	definition  Definition
	createdBy   string
	createdAt   time.Time
	publishedAt time.Time // cero mientras nunca se publicó; guarda el primer publish
}

func (v *Version) ID() string           { return v.id }
func (v *Version) WorkflowID() string   { return v.workflowID }
func (v *Version) Number() int          { return v.number }
func (v *Version) CreatedBy() string    { return v.createdBy }
func (v *Version) CreatedAt() time.Time { return v.createdAt }

// Definition devuelve una copia: modificarla no altera la versión.
func (v *Version) Definition() Definition { return v.definition.clone() }

// PublishedAt devuelve el instante del primer publish y si ya ocurrió.
func (v *Version) PublishedAt() (time.Time, bool) {
	return v.publishedAt, !v.publishedAt.IsZero()
}
