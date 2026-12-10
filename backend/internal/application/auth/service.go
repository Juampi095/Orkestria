// Package auth contiene los casos de uso de autenticación: login, renovación
// del token de acceso y consulta del usuario actual (spec §7, ADR-013).
// No conoce HTTP, JWT ni el algoritmo de hash: los recibe como puertos.
package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Juampi095/Orkestria/backend/internal/domain/identity"
)

var (
	// ErrInvalidCredentials no distingue "no existe el email" de "contraseña
	// incorrecta" ni de "cuenta deshabilitada": así no se puede averiguar qué
	// emails están registrados.
	ErrInvalidCredentials = errors.New("invalid email or password")
	// ErrInvalidToken cubre token mal formado, con firma inválida, vencido o
	// de un usuario que ya no está activo.
	ErrInvalidToken = errors.New("invalid or expired token")
)

// Session es la identidad que prueba un token de acceso válido. AuthTime es
// el momento del login original: se conserva al renovar y acota la sesión.
type Session struct {
	UserID    string
	AuthTime  time.Time
	ExpiresAt time.Time
}

// Token es un token de acceso emitido y su vencimiento.
type Token struct {
	Value     string
	ExpiresAt time.Time
}

// Profile es el usuario autenticado y los workspaces a los que pertenece.
type Profile struct {
	UserID     string
	Email      string
	Workspaces []identity.Membership
}

// UserStore es la persistencia de usuarios que necesitan estos casos de uso.
type UserStore interface {
	UserByEmail(ctx context.Context, email string) (identity.User, error)
	UserByID(ctx context.Context, id string) (identity.User, error)
	Memberships(ctx context.Context, userID string) ([]identity.Membership, error)
}

// PasswordHasher hashea y verifica contraseñas.
type PasswordHasher interface {
	Hash(password string) (string, error)
	Verify(password, encoded string) (bool, error)
}

// TokenIssuer firma tokens de acceso.
type TokenIssuer interface {
	Issue(userID string, authTime, expiresAt time.Time) (string, error)
}

// Dependencies agrupa lo que necesita el servicio. TokenTTL es la vida de
// cada token; MaxSession, el tope desde el login a partir del cual ya no se
// renueva y hay que volver a ingresar la contraseña.
type Dependencies struct {
	Users      UserStore
	Passwords  PasswordHasher
	Tokens     TokenIssuer
	TokenTTL   time.Duration
	MaxSession time.Duration
	Now        func() time.Time
}

// Service implementa los casos de uso de autenticación.
type Service struct {
	deps Dependencies
	// dummyHash se verifica cuando el email no existe, para que esa respuesta
	// tarde lo mismo que una contraseña incorrecta y no delate al email.
	dummyHash string
}

func NewService(deps Dependencies) (*Service, error) {
	if deps.TokenTTL <= 0 || deps.MaxSession < deps.TokenTTL {
		return nil, fmt.Errorf("invalid session durations: token ttl %s, max session %s", deps.TokenTTL, deps.MaxSession)
	}
	dummy, err := deps.Passwords.Hash("orkestria-timing-equalizer")
	if err != nil {
		return nil, fmt.Errorf("hash dummy password: %w", err)
	}
	return &Service{deps: deps, dummyHash: dummy}, nil
}

// Login verifica email y contraseña y emite un token de acceso.
func (s *Service) Login(ctx context.Context, email, password string) (Token, error) {
	user, err := s.deps.Users.UserByEmail(ctx, identity.NormalizeEmail(email))
	if errors.Is(err, identity.ErrUserNotFound) {
		// El resultado se descarta: solo importa gastar el mismo tiempo.
		_, _ = s.deps.Passwords.Verify(password, s.dummyHash)
		return Token{}, ErrInvalidCredentials
	}
	if err != nil {
		return Token{}, fmt.Errorf("find user: %w", err)
	}
	ok, err := s.deps.Passwords.Verify(password, user.PasswordHash)
	if err != nil {
		return Token{}, fmt.Errorf("verify password: %w", err)
	}
	// Disabled se chequea después de verificar, por la misma razón de timing.
	if !ok || user.Disabled {
		return Token{}, ErrInvalidCredentials
	}
	now := s.deps.Now()
	return s.issue(user.ID, now, now)
}

// Renew emite un token nuevo para una sesión vigente, sin pedir la
// contraseña, hasta el tope de MaxSession desde el login (ADR-013).
func (s *Service) Renew(ctx context.Context, session Session) (Token, error) {
	if _, err := s.activeUser(ctx, session.UserID); err != nil {
		return Token{}, err
	}
	return s.issue(session.UserID, session.AuthTime, s.deps.Now())
}

// Me devuelve el usuario autenticado con sus workspaces y roles.
func (s *Service) Me(ctx context.Context, userID string) (Profile, error) {
	user, err := s.activeUser(ctx, userID)
	if err != nil {
		return Profile{}, err
	}
	memberships, err := s.deps.Users.Memberships(ctx, user.ID)
	if err != nil {
		return Profile{}, fmt.Errorf("list memberships: %w", err)
	}
	return Profile{UserID: user.ID, Email: user.Email, Workspaces: memberships}, nil
}

// activeUser confirma que el usuario del token sigue existiendo y habilitado:
// deshabilitar una cuenta corta el acceso aunque su token no haya vencido.
func (s *Service) activeUser(ctx context.Context, userID string) (identity.User, error) {
	user, err := s.deps.Users.UserByID(ctx, userID)
	if errors.Is(err, identity.ErrUserNotFound) {
		return identity.User{}, ErrInvalidToken
	}
	if err != nil {
		return identity.User{}, fmt.Errorf("find user: %w", err)
	}
	if user.Disabled {
		return identity.User{}, ErrInvalidToken
	}
	return user, nil
}

// issue emite un token que vence a TokenTTL de now, sin pasar del tope de la
// sesión. Cerca del tope, renovar devuelve un token cada vez más corto.
func (s *Service) issue(userID string, authTime, now time.Time) (Token, error) {
	expiresAt := now.Add(s.deps.TokenTTL)
	if limit := authTime.Add(s.deps.MaxSession); expiresAt.After(limit) {
		expiresAt = limit
	}
	if !expiresAt.After(now) {
		return Token{}, ErrInvalidToken
	}
	value, err := s.deps.Tokens.Issue(userID, authTime, expiresAt)
	if err != nil {
		return Token{}, fmt.Errorf("issue token: %w", err)
	}
	return Token{Value: value, ExpiresAt: expiresAt}, nil
}
