package ids

import (
	"crypto/rand"
	"encoding/base64"
)

// NewToken devuelve size bytes de crypto/rand en base64url sin relleno, apto
// para una URL o un header: 16 bytes dan 22 caracteres; 32 bytes, 43.
func NewToken(size int) string {
	b := make([]byte, size)
	_, _ = rand.Read(b) // crypto/rand.Read nunca devuelve error desde Go 1.24.
	return base64.RawURLEncoding.EncodeToString(b)
}
