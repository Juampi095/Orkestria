package identity

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// ErrUserNotFound indica que no existe un usuario con ese email o id.
var ErrUserNotFound = errors.New("user not found")

// User es una cuenta. PasswordHash es opaco para el dominio: el formato lo
// define el adaptador que hashea.
type User struct {
	ID           string
	Email        string
	PasswordHash string
	Disabled     bool
}

// Membership es la pertenencia de un usuario a un workspace.
type Membership struct {
	WorkspaceID   string
	WorkspaceName string
	Role          Role
}

// NormalizeEmail deja el email en la forma en que se guarda (minúsculas, sin
// espacios alrededor), la misma que exige el CHECK de la tabla users.
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// Límites de contraseña. El mínimo sigue la guía de NIST SP 800-63B para
// cuentas con privilegios; el máximo evita trabajo inútil con entradas absurdas.
const (
	MinPasswordLength = 12
	MaxPasswordLength = 128
)

// ValidatePassword aplica la política al crear una contraseña. No se usa en
// el login: ahí cualquier valor simplemente no coincide.
func ValidatePassword(password string) error {
	n := utf8.RuneCountInString(password)
	switch {
	case n < MinPasswordLength:
		return fmt.Errorf("password must be at least %d characters", MinPasswordLength)
	case n > MaxPasswordLength:
		return fmt.Errorf("password must be at most %d characters", MaxPasswordLength)
	}
	return nil
}
