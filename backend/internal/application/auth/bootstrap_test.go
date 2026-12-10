package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Juampi095/Orkestria/backend/internal/domain/identity"
)

type fakeOwnerStore struct {
	calls     int
	user      identity.User
	workspace identity.Workspace
	err       error
}

func (s *fakeOwnerStore) CreateOwner(_ context.Context, u identity.User, w identity.Workspace) error {
	s.calls++
	s.user, s.workspace = u, w
	return s.err
}

// sequentialIDs devuelve id-1, id-2, ... para poder afirmar qué ID recibió cada entidad.
func sequentialIDs() func() string {
	n := 0
	return func() string {
		n++
		return fmt.Sprintf("id-%d", n)
	}
}

func TestBootstrapOwner(t *testing.T) {
	valid := BootstrapInput{Email: "  Ana@Example.com ", Password: "correct horse battery", WorkspaceName: "  Acme  "}

	t.Run("creates user and workspace with normalized input", func(t *testing.T) {
		store := &fakeOwnerStore{}
		got, err := BootstrapOwner(context.Background(), store, &fakeHasher{}, sequentialIDs(), valid)
		if err != nil {
			t.Fatalf("BootstrapOwner: %v", err)
		}
		wantUser := identity.User{ID: "id-1", Email: "ana@example.com", PasswordHash: "hash:correct horse battery"}
		if store.user != wantUser {
			t.Errorf("user = %+v, want %+v", store.user, wantUser)
		}
		if want := (identity.Workspace{ID: "id-2", Name: "Acme"}); store.workspace != want {
			t.Errorf("workspace = %+v, want %+v", store.workspace, want)
		}
		if want := (BootstrapResult{UserID: "id-1", WorkspaceID: "id-2"}); got != want {
			t.Errorf("result = %+v, want %+v", got, want)
		}
	})

	t.Run("reports every invalid field and stores nothing", func(t *testing.T) {
		store := &fakeOwnerStore{}
		_, err := BootstrapOwner(context.Background(), store, &fakeHasher{}, sequentialIDs(),
			BootstrapInput{Email: "not-an-email", Password: "short", WorkspaceName: "   "})
		if err == nil {
			t.Fatal("want validation error")
		}
		for _, field := range []string{"email", "password", "workspace name"} {
			if !strings.Contains(err.Error(), field) {
				t.Errorf("error %q does not mention %s", err, field)
			}
		}
		if store.calls != 0 {
			t.Errorf("store called %d times, want 0", store.calls)
		}
	})

	t.Run("email taken passes through", func(t *testing.T) {
		store := &fakeOwnerStore{err: identity.ErrEmailTaken}
		_, err := BootstrapOwner(context.Background(), store, &fakeHasher{}, sequentialIDs(), valid)
		if !errors.Is(err, identity.ErrEmailTaken) {
			t.Errorf("error = %v, want ErrEmailTaken", err)
		}
	})

	t.Run("hash failure stores nothing", func(t *testing.T) {
		store := &fakeOwnerStore{}
		errHash := errors.New("no entropy")
		_, err := BootstrapOwner(context.Background(), store, &fakeHasher{hashErr: errHash}, sequentialIDs(), valid)
		if !errors.Is(err, errHash) {
			t.Errorf("error = %v, want %v", err, errHash)
		}
		if store.calls != 0 {
			t.Errorf("store called %d times, want 0", store.calls)
		}
	})

	t.Run("store failure passes through", func(t *testing.T) {
		_, err := BootstrapOwner(context.Background(), &fakeOwnerStore{err: errStore}, &fakeHasher{}, sequentialIDs(), valid)
		if !errors.Is(err, errStore) {
			t.Errorf("error = %v, want %v", err, errStore)
		}
	})
}
