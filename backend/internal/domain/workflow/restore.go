package workflow

import "time"

// WorkflowSnapshot es el estado persistido de un Workflow. Solo lo usan los
// adaptadores de persistencia para reconstruir el agregado.
type WorkflowSnapshot struct {
	ID                 string
	WorkspaceID        string
	Name               string
	Description        string
	Status             Status
	PublishedVersionID string
	CreatedBy          string
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// RestoreWorkflow reconstruye un Workflow guardado. No valida: el estado ya
// pasó por las reglas del dominio al guardarse y la base repite las
// invariantes de integridad. No usar para crear workflows nuevos (NewWorkflow).
func RestoreWorkflow(s WorkflowSnapshot) *Workflow {
	return &Workflow{
		id:                 s.ID,
		workspaceID:        s.WorkspaceID,
		name:               s.Name,
		description:        s.Description,
		status:             s.Status,
		publishedVersionID: s.PublishedVersionID,
		createdBy:          s.CreatedBy,
		createdAt:          s.CreatedAt,
		updatedAt:          s.UpdatedAt,
	}
}

// VersionSnapshot es el estado persistido de una Version. PublishedAt es cero
// si la versión nunca se publicó.
type VersionSnapshot struct {
	ID          string
	WorkflowID  string
	Number      int
	Definition  Definition
	CreatedBy   string
	CreatedAt   time.Time
	PublishedAt time.Time
}

// RestoreVersion reconstruye una Version guardada, con las mismas reglas que RestoreWorkflow.
func RestoreVersion(s VersionSnapshot) *Version {
	return &Version{
		id:          s.ID,
		workflowID:  s.WorkflowID,
		number:      s.Number,
		definition:  s.Definition.clone(),
		createdBy:   s.CreatedBy,
		createdAt:   s.CreatedAt,
		publishedAt: s.PublishedAt,
	}
}
