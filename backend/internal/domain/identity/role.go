// Package identity modela quién actúa sobre un workspace y qué puede hacer
// (spec §2.1 y §7). La autenticación (login, tokens) vive en otra capa.
package identity

import "errors"

// Role es el rol de un usuario dentro de un workspace.
type Role string

const (
	RoleOwner  Role = "owner"
	RoleEditor Role = "editor"
	RoleViewer Role = "viewer"
)

// ErrNotMember indica que el usuario no pertenece al workspace (o está deshabilitado).
var ErrNotMember = errors.New("user is not a member of the workspace")

// CanReadWorkflows: cualquier miembro puede ver workflows.
func (r Role) CanReadWorkflows() bool {
	return r == RoleOwner || r == RoleEditor || r == RoleViewer
}

// CanEditWorkflows: owner y editor crean, editan, publican, pausan y reanudan.
// Pausar es el freno de emergencia: lo tiene que tener a mano quien edita.
func (r Role) CanEditWorkflows() bool {
	return r == RoleOwner || r == RoleEditor
}

// CanRunWorkflows: owner y editor ejecutan workflows a mano y cancelan
// ejecuciones; el viewer solo las consulta (spec §7).
func (r Role) CanRunWorkflows() bool {
	return r == RoleOwner || r == RoleEditor
}

// CanArchiveWorkflows: solo el owner archiva, porque archivar es irreversible.
func (r Role) CanArchiveWorkflows() bool {
	return r == RoleOwner
}
