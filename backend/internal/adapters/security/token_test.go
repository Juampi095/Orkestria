package security

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/Juampi095/Orkestria/backend/internal/application/auth"
)

var _ auth.TokenIssuer = (*TokenSigner)(nil)

var (
	testKey  = []byte("0123456789abcdef0123456789abcdef")
	testNow  = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	testUser = "00000000-0000-0000-0000-0000000000a1"
)

func newTestSigner(t *testing.T, now time.Time) *TokenSigner {
	t.Helper()
	s, err := NewTokenSigner(testKey, func() time.Time { return now })
	if err != nil {
		t.Fatalf("NewTokenSigner: %v", err)
	}
	return s
}

func TestNewTokenSignerRejectsShortKey(t *testing.T) {
	if _, err := NewTokenSigner([]byte("too-short"), time.Now); err == nil {
		t.Fatal("expected error for a key shorter than 32 bytes")
	}
}

func TestTokenRoundTrip(t *testing.T) {
	s := newTestSigner(t, testNow)
	authTime := testNow.Add(-time.Hour)
	token, err := s.Issue(testUser, authTime, testNow.Add(30*time.Minute))
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	got, err := s.Verify(token)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	want := auth.Session{UserID: testUser, AuthTime: authTime, ExpiresAt: testNow.Add(30 * time.Minute)}
	if got.UserID != want.UserID || !got.AuthTime.Equal(want.AuthTime) || !got.ExpiresAt.Equal(want.ExpiresAt) {
		t.Errorf("Verify = %+v, want %+v", got, want)
	}
}

func TestTokenExpires(t *testing.T) {
	token, _ := newTestSigner(t, testNow).Issue(testUser, testNow, testNow.Add(30*time.Minute))
	later := newTestSigner(t, testNow.Add(31*time.Minute))
	if _, err := later.Verify(token); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("Verify expired = %v, want ErrInvalidToken", err)
	}
}

func TestTokenRejectsForgeries(t *testing.T) {
	s := newTestSigner(t, testNow)
	valid, _ := s.Issue(testUser, testNow, testNow.Add(30*time.Minute))
	parts := strings.Split(valid, ".")

	sign := func(method jwt.SigningMethod, key any, claims jwt.Claims) string {
		tok, err := jwt.NewWithClaims(method, claims).SignedString(key)
		if err != nil {
			t.Fatalf("sign: %v", err)
		}
		return tok
	}
	goodClaims := func() accessClaims {
		return accessClaims{
			RegisteredClaims: jwt.RegisteredClaims{
				Issuer: tokenIssuer, Audience: jwt.ClaimStrings{tokenAudience}, Subject: testUser,
				IssuedAt: jwt.NewNumericDate(testNow), ExpiresAt: jwt.NewNumericDate(testNow.Add(time.Minute)),
			},
			AuthTime: jwt.NewNumericDate(testNow),
		}
	}
	withClaims := func(edit func(*accessClaims)) string {
		c := goodClaims()
		edit(&c)
		return sign(jwt.SigningMethodHS256, testKey, c)
	}
	// Cambia el sub del payload sin volver a firmar.
	tampered := parts[0] + "." + base64.RawURLEncoding.EncodeToString(
		[]byte(`{"iss":"orkestria","aud":["orkestria-api"],"sub":"someone-else","exp":9999999999,"iat":1,"auth_time":1}`),
	) + "." + parts[2]

	cases := map[string]string{
		"garbage":         "not-a-jwt",
		"tampered":        tampered,
		"alg none":        sign(jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, goodClaims()),
		"other algorithm": sign(jwt.SigningMethodHS512, testKey, goodClaims()),
		"other key":       sign(jwt.SigningMethodHS256, []byte("another-key-another-key-another-k"), goodClaims()),
		"wrong issuer":    withClaims(func(c *accessClaims) { c.Issuer = "someone" }),
		"wrong audience":  withClaims(func(c *accessClaims) { c.Audience = jwt.ClaimStrings{"other-api"} }),
		"no expiration":   withClaims(func(c *accessClaims) { c.ExpiresAt = nil }),
		"issued later":    withClaims(func(c *accessClaims) { c.IssuedAt = jwt.NewNumericDate(testNow.Add(time.Hour)) }),
		"no subject":      withClaims(func(c *accessClaims) { c.Subject = "" }),
		"no auth_time":    withClaims(func(c *accessClaims) { c.AuthTime = nil }),
	}
	for name, token := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := s.Verify(token); !errors.Is(err, auth.ErrInvalidToken) {
				t.Errorf("Verify = %v, want ErrInvalidToken", err)
			}
		})
	}
}
