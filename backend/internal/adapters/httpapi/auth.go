package httpapi

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Juampi095/Orkestria/backend/internal/application/auth"
)

// maxLoginBodyBytes alcanza de sobra para email (254) + contraseña (128
// caracteres de hasta 4 bytes) con el JSON alrededor.
const maxLoginBodyBytes = 4 << 10

// Authenticator son los casos de uso de autenticación que expone el API.
type Authenticator interface {
	Login(ctx context.Context, email, password string) (auth.Token, error)
	Renew(ctx context.Context, session auth.Session) (auth.Token, error)
	Me(ctx context.Context, userID string) (auth.Profile, error)
}

// TokenVerifier valida un token de acceso y devuelve la sesión que prueba.
type TokenVerifier interface {
	Verify(token string) (auth.Session, error)
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type tokenResponse struct {
	AccessToken string    `json:"access_token"`
	TokenType   string    `json:"token_type"`
	ExpiresAt   time.Time `json:"expires_at"`
}

func newTokenResponse(t auth.Token) tokenResponse {
	return tokenResponse{AccessToken: t.Value, TokenType: "Bearer", ExpiresAt: t.ExpiresAt.UTC()}
}

type meResponse struct {
	User       userResponse         `json:"user"`
	Workspaces []membershipResponse `json:"workspaces"`
}

type userResponse struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

type membershipResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role string `json:"role"`
}

// handleLogin aplica primero el límite por IP (barato) y después el tope de
// hashes simultáneos, antes de llegar a Argon2id.
func (a *api) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip, ok := remoteIP(r)
	if !ok {
		a.fail(w, r, errorf(http.StatusBadRequest, codeBadRequest, "cannot determine client address"))
		return
	}
	if allowed, wait := a.loginLimiter.allow(ip); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
		a.fail(w, r, errorf(http.StatusTooManyRequests, codeRateLimited, "too many login attempts; try again later"))
		return
	}
	var req loginRequest
	if err := decodeJSON(w, r, &req, maxLoginBodyBytes); err != nil {
		a.fail(w, r, err)
		return
	}
	if !a.loginGate.acquire(r.Context()) {
		w.Header().Set("Retry-After", "1")
		a.fail(w, r, errorf(http.StatusServiceUnavailable, codeServerBusy, "server is busy; try again shortly"))
		return
	}
	token, err := a.loginWithSlot(r.Context(), req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newTokenResponse(token))
}

// loginWithSlot libera el lugar con defer: si Login hiciera panic, el lugar
// se perdería para siempre y bastarían unos pocos para bloquear el login.
func (a *api) loginWithSlot(ctx context.Context, req loginRequest) (auth.Token, error) {
	defer a.loginGate.release()
	return a.deps.Auth.Login(ctx, req.Email, req.Password)
}

func (a *api) handleRenew(w http.ResponseWriter, r *http.Request) {
	token, err := a.deps.Auth.Renew(r.Context(), sessionFrom(r.Context()))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newTokenResponse(token))
}

func (a *api) handleMe(w http.ResponseWriter, r *http.Request) {
	profile, err := a.deps.Auth.Me(r.Context(), sessionFrom(r.Context()).UserID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	resp := meResponse{
		User:       userResponse{ID: profile.UserID, Email: profile.Email},
		Workspaces: make([]membershipResponse, len(profile.Workspaces)),
	}
	for i, m := range profile.Workspaces {
		resp.Workspaces[i] = membershipResponse{ID: m.WorkspaceID, Name: m.WorkspaceName, Role: string(m.Role)}
	}
	writeJSON(w, http.StatusOK, resp)
}

type sessionKey struct{}

// requireAuth exige un token Bearer válido y deja la sesión en el contexto.
// Solo verifica el token (sin ir a la base): que el usuario siga habilitado
// y sea miembro del workspace lo chequea cada caso de uso.
func (a *api) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := bearerToken(r)
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer`)
			a.fail(w, r, errorf(http.StatusUnauthorized, codeUnauthenticated, "missing bearer token"))
			return
		}
		session, err := a.deps.Tokens.Verify(token)
		if err != nil {
			w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			a.fail(w, r, err)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, session)))
	}
}

// sessionFrom solo se usa en handlers envueltos por requireAuth.
func sessionFrom(ctx context.Context) auth.Session {
	session, _ := ctx.Value(sessionKey{}).(auth.Session)
	return session
}

// bearerToken extrae el token de "Authorization: Bearer <token>". El esquema
// no distingue mayúsculas (RFC 9110 §11.1).
func bearerToken(r *http.Request) (string, bool) {
	scheme, token, found := strings.Cut(r.Header.Get("Authorization"), " ")
	token = strings.TrimSpace(token)
	if !found || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return "", false
	}
	return token, true
}
