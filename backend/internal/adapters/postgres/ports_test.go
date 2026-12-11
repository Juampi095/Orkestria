package postgres

import (
	"github.com/Juampi095/Orkestria/backend/internal/application/auth"
	"github.com/Juampi095/Orkestria/backend/internal/application/authoring"
)

// Verificación en compilación: los repositorios cumplen los puertos que
// define la capa de aplicación. Vive en un test para que el código de
// producción del adaptador no dependa de la aplicación.
var (
	_ authoring.WorkflowStore    = (*WorkflowRepository)(nil)
	_ authoring.MembershipReader = (*MembershipRepository)(nil)
	_ auth.UserStore             = (*UserRepository)(nil)
	_ auth.OwnerStore            = (*UserRepository)(nil)
)
