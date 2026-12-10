package security

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/Juampi095/Orkestria/backend/internal/application/auth"
)

// MinSigningKeyBytes es el largo mínimo de la clave HMAC: 256 bits, el
// tamaño de la salida de SHA-256 (RFC 7518 §3.2).
const MinSigningKeyBytes = 32

// issuer y audience atan el token a este API: un JWT firmado con la misma
// clave para otro propósito no sirve acá.
const (
	tokenIssuer   = "orkestria"
	tokenAudience = "orkestria-api"
)

type accessClaims struct {
	jwt.RegisteredClaims
	AuthTime *jwt.NumericDate `json:"auth_time"`
}

// TokenSigner emite y verifica tokens de acceso JWT firmados con HS256.
type TokenSigner struct {
	key []byte
	now func() time.Time
}

func NewTokenSigner(key []byte, now func() time.Time) (*TokenSigner, error) {
	if len(key) < MinSigningKeyBytes {
		return nil, fmt.Errorf("signing key must be at least %d bytes", MinSigningKeyBytes)
	}
	return &TokenSigner{key: key, now: now}, nil
}

func (s *TokenSigner) Issue(userID string, authTime, expiresAt time.Time) (string, error) {
	claims := accessClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    tokenIssuer,
			Audience:  jwt.ClaimStrings{tokenAudience},
			Subject:   userID,
			IssuedAt:  jwt.NewNumericDate(s.now()),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
		AuthTime: jwt.NewNumericDate(authTime),
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.key)
	if err != nil {
		return "", fmt.Errorf("sign token: %w", err)
	}
	return signed, nil
}

// Verify valida firma, algoritmo, emisor, audiencia y vencimiento. Fijar el
// algoritmo es lo que evita el ataque clásico de cambiar "alg" a "none".
func (s *TokenSigner) Verify(token string) (auth.Session, error) {
	var claims accessClaims
	_, err := jwt.ParseWithClaims(token, &claims,
		func(*jwt.Token) (any, error) { return s.key, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(tokenIssuer),
		jwt.WithAudience(tokenAudience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithTimeFunc(s.now),
	)
	if err != nil {
		return auth.Session{}, fmt.Errorf("%w: %w", auth.ErrInvalidToken, err)
	}
	if claims.Subject == "" || claims.AuthTime == nil {
		return auth.Session{}, fmt.Errorf("%w: %w", auth.ErrInvalidToken, errors.New("missing subject or auth_time"))
	}
	return auth.Session{
		UserID:    claims.Subject,
		AuthTime:  claims.AuthTime.Time,
		ExpiresAt: claims.ExpiresAt.Time,
	}, nil
}
