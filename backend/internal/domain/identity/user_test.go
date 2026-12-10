package identity

import (
	"strings"
	"testing"
)

func TestNormalizeEmail(t *testing.T) {
	if got := NormalizeEmail("  Ana@Example.COM\t"); got != "ana@example.com" {
		t.Errorf("NormalizeEmail = %q", got)
	}
}

func TestValidatePassword(t *testing.T) {
	tests := []struct {
		name     string
		password string
		wantErr  bool
	}{
		{"too short", strings.Repeat("a", MinPasswordLength-1), true},
		{"minimum", strings.Repeat("a", MinPasswordLength), false},
		// Se cuentan caracteres, no bytes: 12 "ñ" son 24 bytes pero 12 caracteres.
		{"multibyte minimum", strings.Repeat("ñ", MinPasswordLength), false},
		{"maximum", strings.Repeat("a", MaxPasswordLength), false},
		{"too long", strings.Repeat("a", MaxPasswordLength+1), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidatePassword(tt.password); (err != nil) != tt.wantErr {
				t.Errorf("ValidatePassword error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestValidateEmail(t *testing.T) {
	// Parte local de 64 + "@" + dominio: llega justo a MaxEmailLength.
	longest := strings.Repeat("a", 64) + "@" + strings.Repeat("b", MaxEmailLength-65)
	tests := []struct {
		name    string
		email   string
		wantErr bool
	}{
		{"plain address", "ana@example.com", false},
		{"subaddress", "ana+ops@example.com", false},
		{"maximum length", longest, false},
		{"too long", longest + "c", true},
		{"empty", "", true},
		{"missing at", "ana.example.com", true},
		{"missing domain", "ana@", true},
		{"display name", "Ana <ana@example.com>", true},
		{"angle brackets", "<ana@example.com>", true},
		{"two addresses", "ana@example.com, bob@example.com", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateEmail(tt.email); (err != nil) != tt.wantErr {
				t.Errorf("ValidateEmail(%q) error = %v, wantErr %v", tt.email, err, tt.wantErr)
			}
		})
	}
}

func TestValidateWorkspaceName(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"empty", "", true},
		{"regular", "Acme", false},
		{"multibyte maximum", strings.Repeat("ñ", MaxWorkspaceNameLength), false},
		{"too long", strings.Repeat("a", MaxWorkspaceNameLength+1), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateWorkspaceName(tt.input); (err != nil) != tt.wantErr {
				t.Errorf("ValidateWorkspaceName error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
