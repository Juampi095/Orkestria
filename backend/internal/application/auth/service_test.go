package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Juampi095/Orkestria/backend/internal/domain/identity"
)

var (
	now      = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	errStore = errors.New("store down")
)

const (
	ttl        = 30 * time.Minute
	maxSession = 8 * time.Hour
)

// fakeHasher "hashea" anteponiendo un prefijo y registra qué hashes verificó.
type fakeHasher struct {
	verified  []string
	verifyErr error
	hashErr   error
}

func (h *fakeHasher) Hash(p string) (string, error) { return "hash:" + p, h.hashErr }

func (h *fakeHasher) Verify(p, encoded string) (bool, error) {
	h.verified = append(h.verified, encoded)
	return encoded == "hash:"+p, h.verifyErr
}

type issued struct {
	userID              string
	authTime, expiresAt time.Time
}

type fakeIssuer struct{ last issued }

func (i *fakeIssuer) Issue(userID string, authTime, expiresAt time.Time) (string, error) {
	i.last = issued{userID, authTime, expiresAt}
	return "token-for-" + userID, nil
}

type fakeUsers struct {
	users       map[string]identity.User // por email
	memberships []identity.Membership
	err         error
}

func (f *fakeUsers) UserByEmail(_ context.Context, email string) (identity.User, error) {
	if f.err != nil {
		return identity.User{}, f.err
	}
	if u, ok := f.users[email]; ok {
		return u, nil
	}
	return identity.User{}, identity.ErrUserNotFound
}

func (f *fakeUsers) UserByID(_ context.Context, id string) (identity.User, error) {
	if f.err != nil {
		return identity.User{}, f.err
	}
	for _, u := range f.users {
		if u.ID == id {
			return u, nil
		}
	}
	return identity.User{}, identity.ErrUserNotFound
}

func (f *fakeUsers) Memberships(context.Context, string) ([]identity.Membership, error) {
	return f.memberships, f.err
}

type fixture struct {
	svc    *Service
	users  *fakeUsers
	hasher *fakeHasher
	issuer *fakeIssuer
	clock  *time.Time
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	clock := now
	f := fixture{
		users: &fakeUsers{users: map[string]identity.User{
			"ana@example.com": {ID: "u-ana", Email: "ana@example.com", PasswordHash: "hash:secret-password"},
			"dan@example.com": {ID: "u-dan", Email: "dan@example.com", PasswordHash: "hash:secret-password", Disabled: true},
		}},
		hasher: &fakeHasher{},
		issuer: &fakeIssuer{},
		clock:  &clock,
	}
	svc, err := NewService(Dependencies{
		Users: f.users, Passwords: f.hasher, Tokens: f.issuer,
		TokenTTL: ttl, MaxSession: maxSession,
		Now: func() time.Time { return *f.clock },
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	f.svc = svc
	return f
}

func TestNewServiceRejectsInvalidDurations(t *testing.T) {
	for _, tt := range []struct{ ttl, max time.Duration }{{0, time.Hour}, {time.Hour, time.Minute}} {
		_, err := NewService(Dependencies{Passwords: &fakeHasher{}, TokenTTL: tt.ttl, MaxSession: tt.max})
		if err == nil {
			t.Errorf("ttl %s, max %s: expected error", tt.ttl, tt.max)
		}
	}
}

func TestLogin(t *testing.T) {
	f := newFixture(t)
	tok, err := f.svc.Login(context.Background(), "  ANA@example.com ", "secret-password")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if tok.Value != "token-for-u-ana" || !tok.ExpiresAt.Equal(now.Add(ttl)) {
		t.Errorf("token = %+v", tok)
	}
	if want := (issued{"u-ana", now, now.Add(ttl)}); f.issuer.last != want {
		t.Errorf("issued %+v, want %+v", f.issuer.last, want)
	}
}

func TestLoginRejectsInvalidCredentials(t *testing.T) {
	tests := []struct {
		name, email, password string
	}{
		{"wrong password", "ana@example.com", "nope"},
		{"unknown email", "who@example.com", "secret-password"},
		{"disabled user with right password", "dan@example.com", "secret-password"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			_, err := f.svc.Login(context.Background(), tt.email, tt.password)
			if !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("Login = %v, want ErrInvalidCredentials", err)
			}
			// Todos los caminos verifican exactamente una contraseña: el tiempo
			// de respuesta no delata cuál fue la causa.
			if len(f.hasher.verified) != 1 {
				t.Errorf("verified %d hashes, want 1", len(f.hasher.verified))
			}
			if f.issuer.last != (issued{}) {
				t.Error("no token must be issued")
			}
		})
	}
}

func TestLoginPropagatesInfrastructureErrors(t *testing.T) {
	f := newFixture(t)
	f.users.err = errStore
	if _, err := f.svc.Login(context.Background(), "ana@example.com", "secret-password"); !errors.Is(err, errStore) {
		t.Errorf("Login = %v, want store error", err)
	}

	f = newFixture(t)
	f.hasher.verifyErr = errors.New("malformed hash")
	if _, err := f.svc.Login(context.Background(), "ana@example.com", "secret-password"); err == nil || errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("Login = %v, want an internal error", err)
	}
}

func TestRenewKeepsAuthTimeAndCapsSession(t *testing.T) {
	loginAt := now
	tests := []struct {
		name          string
		elapsed       time.Duration
		wantExpiresAt time.Time
		wantErr       error
	}{
		{"early renewal gets a full ttl", 10 * time.Minute, loginAt.Add(10*time.Minute + ttl), nil},
		{"near the cap gets a shorter token", maxSession - 5*time.Minute, loginAt.Add(maxSession), nil},
		{"at the cap cannot renew", maxSession, time.Time{}, ErrInvalidToken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			*f.clock = loginAt.Add(tt.elapsed)
			tok, err := f.svc.Renew(context.Background(), Session{UserID: "u-ana", AuthTime: loginAt})
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Renew error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				return
			}
			if !tok.ExpiresAt.Equal(tt.wantExpiresAt) || !f.issuer.last.authTime.Equal(loginAt) {
				t.Errorf("expires %s (want %s), auth_time %s (want %s)", tok.ExpiresAt, tt.wantExpiresAt, f.issuer.last.authTime, loginAt)
			}
		})
	}
}

func TestRenewAndMeRejectInactiveUsers(t *testing.T) {
	for _, userID := range []string{"u-dan", "u-deleted"} {
		f := newFixture(t)
		if _, err := f.svc.Renew(context.Background(), Session{UserID: userID, AuthTime: now}); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("Renew(%s) = %v, want ErrInvalidToken", userID, err)
		}
		if _, err := f.svc.Me(context.Background(), userID); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("Me(%s) = %v, want ErrInvalidToken", userID, err)
		}
	}
}

func TestMe(t *testing.T) {
	f := newFixture(t)
	f.users.memberships = []identity.Membership{
		{WorkspaceID: "w1", WorkspaceName: "Acme", Role: identity.RoleOwner},
		{WorkspaceID: "w2", WorkspaceName: "Globex", Role: identity.RoleViewer},
	}
	p, err := f.svc.Me(context.Background(), "u-ana")
	if err != nil {
		t.Fatalf("Me: %v", err)
	}
	if p.UserID != "u-ana" || p.Email != "ana@example.com" || len(p.Workspaces) != 2 {
		t.Errorf("profile = %+v", p)
	}
}

func TestMePropagatesStoreErrors(t *testing.T) {
	f := newFixture(t)
	f.users.err = errStore
	if _, err := f.svc.Me(context.Background(), "u-ana"); !errors.Is(err, errStore) {
		t.Errorf("Me = %v, want store error", err)
	}
}
