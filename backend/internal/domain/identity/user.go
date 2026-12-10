package identity

import (
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"unicode/utf8"
)

var (
	// ErrUserNotFound indica que no existe un usuario con ese email o id.
	ErrUserNotFound = errors.New("user not found")
	// ErrEmailTaken indica que ya hay una cuenta con ese email.
	ErrEmailTaken = errors.New("email already registered")
)

// User es una cuenta. PasswordHash es opaco para el dominio: el formato lo
// define el adaptador que hashea.
type User struct {
	ID           string
	Email        string
	PasswordHash string
	Disabled     bool
}

// Workspace es el espacio de trabajo que aísla los datos de cada cliente.
type Workspace struct {
	ID   string
	Name string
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

// MaxEmailLength es el largo máximo de una dirección según RFC 5321.
const MaxEmailLength = 254

// ValidateEmail exige una dirección simple (nombre@dominio), sin nombre visible
// ni otros adornos que net/mail acepta. Espera el email ya normalizado.
func ValidateEmail(email string) error {
	if len(email) > MaxEmailLength {
		return fmt.Errorf("email must be at most %d characters", MaxEmailLength)
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		return errors.New("email must be a plain address like name@example.com")
	}
	return nil
}

// MaxWorkspaceNameLength sigue el mismo criterio que el nombre de un workflow:
// la spec no lo fija y 100 caracteres alcanzan para un nombre legible.
const MaxWorkspaceNameLength = 100

// ValidateWorkspaceName espera el nombre sin espacios alrededor.
func ValidateWorkspaceName(name string) error {
	switch n := utf8.RuneCountInString(name); {
	case n == 0:
		return errors.New("workspace name is required")
	case n > MaxWorkspaceNameLength:
		return fmt.Errorf("workspace name must be at most %d characters", MaxWorkspaceNameLength)
	}
	return nil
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
