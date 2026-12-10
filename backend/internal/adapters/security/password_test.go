package security

import (
	"errors"
	"strings"
	"testing"

	"github.com/Juampi095/Orkestria/backend/internal/application/auth"
)

var _ auth.PasswordHasher = Argon2idHasher{}

func TestArgon2idHashAndVerify(t *testing.T) {
	var h Argon2idHasher
	encoded, err := h.Hash("correct horse battery")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	if !strings.HasPrefix(encoded, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("unexpected format %q", encoded)
	}

	for _, tt := range []struct {
		password string
		want     bool
	}{
		{"correct horse battery", true},
		{"correct horse batterY", false},
		{"", false},
	} {
		got, err := h.Verify(tt.password, encoded)
		if err != nil || got != tt.want {
			t.Errorf("Verify(%q) = %v, %v; want %v", tt.password, got, err, tt.want)
		}
	}
}

func TestArgon2idUsesRandomSalt(t *testing.T) {
	var h Argon2idHasher
	a, _ := h.Hash("same password")
	b, _ := h.Hash("same password")
	if a == b {
		t.Fatal("two hashes of the same password must differ")
	}
}

// Un hash guardado con otros parámetros se sigue verificando: así se pueden
// subir los parámetros sin invalidar contraseñas existentes.
func TestArgon2idVerifiesHashWithOtherParameters(t *testing.T) {
	// Generado con argon2.IDKey (m=8192, t=1, p=1, sal "somesaltsomesalt")
	// para la contraseña "legacy password".
	const legacy = "$argon2id$v=19$m=8192,t=1,p=1$c29tZXNhbHRzb21lc2FsdA$KotIcMSM+uR8z6b4vJTp0geJEXuhc/m9B4DB5jrYFnw"
	ok, err := Argon2idHasher{}.Verify("legacy password", legacy)
	if err != nil || !ok {
		t.Fatalf("Verify legacy = %v, %v; want true", ok, err)
	}
}

func TestArgon2idRejectsMalformedHash(t *testing.T) {
	valid, _ := Argon2idHasher{}.Hash("x")
	parts := strings.Split(valid, "$")
	salt, key := parts[4], parts[5]
	cases := map[string]string{
		"empty":          "",
		"bcrypt":         "$2a$10$abcdefghijklmnopqrstuv",
		"argon2i":        "$argon2i$v=19$m=19456,t=2,p=1$" + salt + "$" + key,
		"wrong version":  "$argon2id$v=16$m=19456,t=2,p=1$" + salt + "$" + key,
		"bad params":     "$argon2id$v=19$m=x,t=2,p=1$" + salt + "$" + key,
		"huge memory":    "$argon2id$v=19$m=4194304,t=2,p=1$" + salt + "$" + key,
		"huge time":      "$argon2id$v=19$m=19456,t=99,p=1$" + salt + "$" + key,
		"zero threads":   "$argon2id$v=19$m=19456,t=2,p=0$" + salt + "$" + key,
		"short salt":     "$argon2id$v=19$m=19456,t=2,p=1$YWJj$" + key,
		"short key":      "$argon2id$v=19$m=19456,t=2,p=1$" + salt + "$YWJj",
		"bad base64":     "$argon2id$v=19$m=19456,t=2,p=1$" + salt + "$!!!",
		"missing a part": "$argon2id$v=19$m=19456,t=2,p=1$" + salt,
	}
	for name, encoded := range cases {
		t.Run(name, func(t *testing.T) {
			ok, err := Argon2idHasher{}.Verify("x", encoded)
			if ok || !errors.Is(err, errMalformedHash) {
				t.Errorf("Verify = %v, %v; want false, errMalformedHash", ok, err)
			}
		})
	}
}
