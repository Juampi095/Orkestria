package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Juampi095/Orkestria/backend/internal/domain/identity"
)

// OwnerStore crea una cuenta owner: usuario, workspace y membresía, todo o
// nada. Devuelve identity.ErrEmailTaken si el email ya está registrado.
type OwnerStore interface {
	CreateOwner(ctx context.Context, user identity.User, workspace identity.Workspace) error
}

// BootstrapInput son los datos de la cuenta inicial.
type BootstrapInput struct {
	Email         string
	Password      string
	WorkspaceName string
}

// BootstrapResult identifica lo creado.
type BootstrapResult struct {
	UserID      string
	WorkspaceID string
}

// BootstrapOwner crea un usuario con su propio workspace, del que queda como
// owner. Es la única forma de crear cuentas en el MVP (spec §7): no hay
// registro público. No modifica cuentas existentes: si el email ya existe
// falla, porque pisar la contraseña sería un reset sin control.
func BootstrapOwner(ctx context.Context, store OwnerStore, hasher PasswordHasher, newID func() string, in BootstrapInput) (BootstrapResult, error) {
	email := identity.NormalizeEmail(in.Email)
	workspaceName := strings.TrimSpace(in.WorkspaceName)
	// Se juntan todos los errores para corregir la entrada en un solo intento.
	if err := errors.Join(
		identity.ValidateEmail(email),
		identity.ValidatePassword(in.Password),
		identity.ValidateWorkspaceName(workspaceName),
	); err != nil {
		return BootstrapResult{}, err
	}

	hash, err := hasher.Hash(in.Password)
	if err != nil {
		return BootstrapResult{}, fmt.Errorf("hash password: %w", err)
	}
	user := identity.User{ID: newID(), Email: email, PasswordHash: hash}
	workspace := identity.Workspace{ID: newID(), Name: workspaceName}
	// El store ya agrega el contexto ("create owner: ..."); no se repite.
	if err := store.CreateOwner(ctx, user, workspace); err != nil {
		return BootstrapResult{}, err
	}
	return BootstrapResult{UserID: user.ID, WorkspaceID: workspace.ID}, nil
}
