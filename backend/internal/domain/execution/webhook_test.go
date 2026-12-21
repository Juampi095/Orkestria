package execution

import (
	"encoding/hex"
	"testing"
)

func TestHashWebhookSecret(t *testing.T) {
	// Vector conocido de SHA-256: el hash guardado tiene que poder verificarse
	// con cualquier implementación, no solo con esta.
	got := hex.EncodeToString(HashWebhookSecret("abc"))
	if want := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"; got != want {
		t.Errorf("HashWebhookSecret(abc) = %s, want %s", got, want)
	}
}

func TestVerifySecret(t *testing.T) {
	endpoint := WebhookEndpoint{SecretHash: HashWebhookSecret("s3cret")}
	tests := []struct {
		name   string
		secret string
		want   bool
	}{
		{"same secret", "s3cret", true},
		{"different secret", "s3cres", false},
		{"prefix of the secret", "s3cre", false},
		{"empty secret", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := endpoint.VerifySecret(tt.secret); got != tt.want {
				t.Errorf("VerifySecret(%q) = %v, want %v", tt.secret, got, tt.want)
			}
		})
	}
	if (WebhookEndpoint{}).VerifySecret("") {
		t.Error("an endpoint without a stored hash accepted the empty secret")
	}
	// Se comparan los 32 bytes, no un prefijo: un hash que difiere solo en
	// el último byte no verifica.
	almost := HashWebhookSecret("s3cret")
	almost[len(almost)-1] ^= 1
	if (WebhookEndpoint{SecretHash: almost}).VerifySecret("s3cret") {
		t.Error("a hash differing only in its last byte verified")
	}
}
