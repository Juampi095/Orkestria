package ids

import (
	"encoding/base64"
	"testing"
)

func TestNewTokenLengthAndUniqueness(t *testing.T) {
	for _, tt := range []struct{ size, wantLen int }{{16, 22}, {32, 43}} {
		const n = 1000
		seen := make(map[string]bool, n)
		for range n {
			token := NewToken(tt.size)
			if len(token) != tt.wantLen {
				t.Fatalf("NewToken(%d) = %q, want %d characters", tt.size, token, tt.wantLen)
			}
			raw, err := base64.RawURLEncoding.DecodeString(token)
			if err != nil || len(raw) != tt.size {
				t.Fatalf("NewToken(%d) = %q is not %d bytes of base64url (err %v)", tt.size, token, tt.size, err)
			}
			if seen[token] {
				t.Fatalf("duplicate token %q", token)
			}
			seen[token] = true
		}
	}
}
