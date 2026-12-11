package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Juampi095/Orkestria/backend/internal/application/auth"
	"github.com/Juampi095/Orkestria/backend/internal/domain/identity"
)

var testNow = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

// fakeAuth registra con qué se lo llamó y devuelve lo configurado.
type fakeAuth struct {
	loginEmail, loginPassword string
	renewed                   auth.Session
	meUserID                  string
	token                     auth.Token
	profile                   auth.Profile
	err                       error
}

func (f *fakeAuth) Login(_ context.Context, email, password string) (auth.Token, error) {
	f.loginEmail, f.loginPassword = email, password
	return f.token, f.err
}

func (f *fakeAuth) Renew(_ context.Context, s auth.Session) (auth.Token, error) {
	f.renewed = s
	return f.token, f.err
}

func (f *fakeAuth) Me(_ context.Context, userID string) (auth.Profile, error) {
	f.meUserID = userID
	return f.profile, f.err
}

// fakeVerifier acepta solo "good-token".
type fakeVerifier struct{ session auth.Session }

func (v fakeVerifier) Verify(token string) (auth.Session, error) {
	if token != "good-token" {
		return auth.Session{}, auth.ErrInvalidToken
	}
	return v.session, nil
}

var testSession = auth.Session{UserID: "user-1", AuthTime: testNow.Add(-time.Hour)}

func newAuthRouter(a *fakeAuth) http.Handler {
	return NewRouter(discardLogger(), Dependencies{
		DB:     fakePinger{},
		Auth:   a,
		Tokens: fakeVerifier{session: testSession},
		Now:    func() time.Time { return testNow },
	})
}

func serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func loginRequestFrom(ip, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	req.RemoteAddr = ip
	return req
}

func authorized(method, path, token string) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", token)
	}
	return req
}

// decodeErrorBody devuelve el envelope de error y falla si no lo es.
func decodeErrorBody(t *testing.T, rec *httptest.ResponseRecorder) errorBody {
	t.Helper()
	var env errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Error.Code == "" {
		t.Fatalf("body %q is not an error envelope: %v", rec.Body.String(), err)
	}
	if env.Error.RequestID == "" || env.Error.RequestID != rec.Header().Get(requestIDHeader) {
		t.Errorf("request_id = %q, header = %q", env.Error.RequestID, rec.Header().Get(requestIDHeader))
	}
	return env.Error
}

func assertError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Errorf("status = %d, want %d (body %s)", rec.Code, status, rec.Body.String())
	}
	if got := decodeErrorBody(t, rec).Code; got != code {
		t.Errorf("code = %q, want %q", got, code)
	}
}

func TestLogin(t *testing.T) {
	const body = `{"email":"ana@example.com","password":"correct horse battery"}`

	t.Run("success returns a bearer token", func(t *testing.T) {
		fa := &fakeAuth{token: auth.Token{Value: "jwt", ExpiresAt: testNow.Add(30 * time.Minute)}}
		rec := serve(newAuthRouter(fa), loginRequestFrom("192.0.2.1:1234", body))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
		}
		var got tokenResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		want := tokenResponse{AccessToken: "jwt", TokenType: "Bearer", ExpiresAt: testNow.Add(30 * time.Minute)}
		if got != want {
			t.Errorf("response = %+v, want %+v", got, want)
		}
		if fa.loginEmail != "ana@example.com" || fa.loginPassword != "correct horse battery" {
			t.Errorf("Login called with %q, %q", fa.loginEmail, fa.loginPassword)
		}
	})

	t.Run("wrong credentials", func(t *testing.T) {
		rec := serve(newAuthRouter(&fakeAuth{err: auth.ErrInvalidCredentials}), loginRequestFrom("192.0.2.1:1234", body))
		assertError(t, rec, http.StatusUnauthorized, codeInvalidCredentials)
	})

	t.Run("malformed body", func(t *testing.T) {
		rec := serve(newAuthRouter(&fakeAuth{}), loginRequestFrom("192.0.2.1:1234", `{"email":`))
		assertError(t, rec, http.StatusBadRequest, codeInvalidJSON)
	})

	t.Run("oversized body", func(t *testing.T) {
		huge := `{"email":"a","password":"` + strings.Repeat("x", maxLoginBodyBytes) + `"}`
		rec := serve(newAuthRouter(&fakeAuth{}), loginRequestFrom("192.0.2.1:1234", huge))
		assertError(t, rec, http.StatusRequestEntityTooLarge, codeBodyTooLarge)
	})

	t.Run("unexpected failure is a 500 without details", func(t *testing.T) {
		fa := &fakeAuth{err: errors.New("pg: connection refused at 10.0.0.5")}
		rec := serve(newAuthRouter(fa), loginRequestFrom("192.0.2.1:1234", body))
		assertError(t, rec, http.StatusInternalServerError, codeInternal)
		if strings.Contains(rec.Body.String(), "10.0.0.5") {
			t.Errorf("response leaks internal error: %s", rec.Body.String())
		}
	})
}

func TestLoginRateLimitPerClient(t *testing.T) {
	router := newAuthRouter(&fakeAuth{err: auth.ErrInvalidCredentials})
	const body = `{"email":"ana@example.com","password":"guess"}`

	for i := range loginBurst {
		if rec := serve(router, loginRequestFrom("192.0.2.1:1000", body)); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status = %d, want 401", i+1, rec.Code)
		}
	}
	rec := serve(router, loginRequestFrom("192.0.2.1:2000", body)) // otro puerto, misma IP
	assertError(t, rec, http.StatusTooManyRequests, codeRateLimited)
	if got := rec.Header().Get("Retry-After"); got != "12" {
		t.Errorf("Retry-After = %q, want 12", got)
	}

	if rec := serve(router, loginRequestFrom("198.51.100.7:1000", body)); rec.Code != http.StatusUnauthorized {
		t.Errorf("another client: status = %d, want 401", rec.Code)
	}
}

func TestRequireAuth(t *testing.T) {
	tests := []struct {
		name          string
		authorization string
		wantCode      string
	}{
		{"missing header", "", codeUnauthenticated},
		{"other scheme", "Basic Zm9vOmJhcg==", codeUnauthenticated},
		{"empty token", "Bearer ", codeUnauthenticated},
		{"invalid token", "Bearer forged", codeInvalidToken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fa := &fakeAuth{}
			rec := serve(newAuthRouter(fa), authorized(http.MethodGet, "/api/v1/auth/me", tt.authorization))
			assertError(t, rec, http.StatusUnauthorized, tt.wantCode)
			if !strings.HasPrefix(rec.Header().Get("WWW-Authenticate"), "Bearer") {
				t.Errorf("WWW-Authenticate = %q", rec.Header().Get("WWW-Authenticate"))
			}
			if fa.meUserID != "" {
				t.Error("handler ran without a valid token")
			}
		})
	}

	t.Run("scheme is case-insensitive", func(t *testing.T) {
		rec := serve(newAuthRouter(&fakeAuth{}), authorized(http.MethodGet, "/api/v1/auth/me", "bearer good-token"))
		if rec.Code != http.StatusOK {
			t.Errorf("status = %d, want 200", rec.Code)
		}
	})
}

func TestMe(t *testing.T) {
	t.Run("returns the user and every workspace", func(t *testing.T) {
		fa := &fakeAuth{profile: auth.Profile{UserID: "user-1", Email: "ana@example.com", Workspaces: []identity.Membership{
			{WorkspaceID: "ws-1", WorkspaceName: "Acme", Role: identity.RoleOwner},
			{WorkspaceID: "ws-2", WorkspaceName: "Globex", Role: identity.RoleViewer},
		}}}
		rec := serve(newAuthRouter(fa), authorized(http.MethodGet, "/api/v1/auth/me", "Bearer good-token"))
		const want = `{"user":{"id":"user-1","email":"ana@example.com"},"workspaces":[` +
			`{"id":"ws-1","name":"Acme","role":"owner"},{"id":"ws-2","name":"Globex","role":"viewer"}]}`
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != want {
			t.Errorf("got %d %s; want 200 %s", rec.Code, got, want)
		}
		if fa.meUserID != testSession.UserID {
			t.Errorf("Me called for %q, want %q", fa.meUserID, testSession.UserID)
		}
	})

	t.Run("no workspaces is an empty list, not null", func(t *testing.T) {
		fa := &fakeAuth{profile: auth.Profile{UserID: "user-1", Email: "ana@example.com"}}
		rec := serve(newAuthRouter(fa), authorized(http.MethodGet, "/api/v1/auth/me", "Bearer good-token"))
		if !strings.Contains(rec.Body.String(), `"workspaces":[]`) {
			t.Errorf("body = %s", rec.Body.String())
		}
	})

	t.Run("disabled user", func(t *testing.T) {
		rec := serve(newAuthRouter(&fakeAuth{err: auth.ErrInvalidToken}), authorized(http.MethodGet, "/api/v1/auth/me", "Bearer good-token"))
		assertError(t, rec, http.StatusUnauthorized, codeInvalidToken)
	})
}

func TestRenew(t *testing.T) {
	t.Run("renews the verified session", func(t *testing.T) {
		fa := &fakeAuth{token: auth.Token{Value: "new-jwt", ExpiresAt: testNow.Add(30 * time.Minute)}}
		rec := serve(newAuthRouter(fa), authorized(http.MethodPost, "/api/v1/auth/token/renew", "Bearer good-token"))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"access_token":"new-jwt"`) {
			t.Errorf("got %d %s", rec.Code, rec.Body.String())
		}
		if fa.renewed != testSession {
			t.Errorf("Renew got %+v, want %+v", fa.renewed, testSession)
		}
	})

	t.Run("session past its limit", func(t *testing.T) {
		rec := serve(newAuthRouter(&fakeAuth{err: auth.ErrInvalidToken}), authorized(http.MethodPost, "/api/v1/auth/token/renew", "Bearer good-token"))
		assertError(t, rec, http.StatusUnauthorized, codeInvalidToken)
		// El token pasó la verificación, pero el caso de uso lo rechaza: el
		// desafío Bearer tiene que venir igual (RFC 6750 §3).
		if got := rec.Header().Get("WWW-Authenticate"); got != `Bearer error="invalid_token"` {
			t.Errorf("WWW-Authenticate = %q", got)
		}
	})

	t.Run("requires a token", func(t *testing.T) {
		rec := serve(newAuthRouter(&fakeAuth{}), authorized(http.MethodPost, "/api/v1/auth/token/renew", ""))
		assertError(t, rec, http.StatusUnauthorized, codeUnauthenticated)
	})
}

// panickingAuth simula un bug en el caso de uso.
type panickingAuth struct{ fakeAuth }

func (panickingAuth) Login(context.Context, string, string) (auth.Token, error) { panic("bug") }

func TestLoginReleasesSlotOnPanic(t *testing.T) {
	router := NewRouter(discardLogger(), Dependencies{
		DB: fakePinger{}, Auth: &panickingAuth{}, Tokens: fakeVerifier{}, Now: time.Now,
	})
	const body = `{"email":"ana@example.com","password":"x"}`
	// Más panics que lugares: si alguno no se liberara, los siguientes
	// esperarían loginQueueWait y responderían 503 en lugar de 500.
	for i := range maxConcurrentLogins + 1 {
		rec := serve(router, loginRequestFrom("192.0.2.1:1", body))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("attempt %d: status = %d, want 500", i+1, rec.Code)
		}
	}
}
