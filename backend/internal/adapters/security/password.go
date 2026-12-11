// Package security implementa las primitivas criptográficas de la
// autenticación: hash de contraseñas (Argon2id) y tokens de acceso (JWT).
package security

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Parámetros de Argon2id: el mínimo recomendado por OWASP (19 MiB, 2
// pasadas, 1 hilo). Viajan dentro de cada hash, así que subirlos más adelante
// no invalida las contraseñas existentes.
const (
	argonMemoryKiB = 19 * 1024
	argonTime      = 2
	argonThreads   = 1
	argonSaltLen   = 16
	argonKeyLen    = 32
)

// Cotas al leer un hash guardado: evitan que un valor corrupto en la base
// dispare un cálculo desproporcionado.
const (
	maxArgonMemoryKiB = 256 * 1024
	maxArgonTime      = 10
)

var errMalformedHash = errors.New("malformed password hash")

var b64 = base64.RawStdEncoding

// Argon2idHasher hashea y verifica contraseñas. Formato PHC:
// $argon2id$v=19$m=19456,t=2,p=1$<sal>$<hash>
type Argon2idHasher struct{}

func (Argon2idHasher) Hash(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemoryKiB, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemoryKiB, argonTime, argonThreads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// Verify recalcula el hash con la sal y los parámetros guardados y lo compara
// en tiempo constante, para no filtrar por timing cuántos bytes coinciden.
func (Argon2idHasher) Verify(password, encoded string) (bool, error) {
	p, err := parseArgon2id(encoded)
	if err != nil {
		return false, err
	}
	key := argon2.IDKey([]byte(password), p.salt, p.time, p.memory, p.threads, uint32(len(p.key)))
	return subtle.ConstantTimeCompare(key, p.key) == 1, nil
}

type argonParams struct {
	memory, time uint32
	threads      uint8
	salt, key    []byte
}

func parseArgon2id(encoded string) (argonParams, error) {
	// "$argon2id$v=19$m=..,t=..,p=..$sal$hash" → ["", "argon2id", "v=19", "m=..", "sal", "hash"]
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return argonParams{}, errMalformedHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return argonParams{}, errMalformedHash
	}
	var p argonParams
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.memory, &p.time, &p.threads); err != nil {
		return argonParams{}, errMalformedHash
	}
	if p.memory == 0 || p.memory > maxArgonMemoryKiB || p.time == 0 || p.time > maxArgonTime || p.threads == 0 {
		return argonParams{}, errMalformedHash
	}
	var err error
	if p.salt, err = b64.DecodeString(parts[4]); err != nil || len(p.salt) < argonSaltLen {
		return argonParams{}, errMalformedHash
	}
	if p.key, err = b64.DecodeString(parts[5]); err != nil || len(p.key) < argonKeyLen {
		return argonParams{}, errMalformedHash
	}
	return p, nil
}
