package execution

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"time"
)

// ErrWebhookNotFound cubre por igual un public_id desconocido, un endpoint
// deshabilitado y un secreto incorrecto (decisión D8): quien llama sin el
// secreto no puede saber si el endpoint existe.
var ErrWebhookNotFound = errors.New("webhook not found")

// WebhookEndpoint es el webhook de un workflow (uno por workflow, decisión
// D7). SecretHash solo viene cargado cuando hay que verificar un request: las
// consultas de metadata no lo leen.
type WebhookEndpoint struct {
	ID          string
	WorkspaceID string
	WorkflowID  string
	PublicID    string
	SecretHash  []byte
	Enabled     bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// WebhookRotation es lo que se guarda al crear o rotar un webhook. Si el
// workflow ya tiene uno, solo cambian el hash del secreto y updated_at, y el
// endpoint vuelve a quedar habilitado: ID y PublicID se usan solo al crearlo.
type WebhookRotation struct {
	ID          string
	WorkspaceID string
	WorkflowID  string
	PublicID    string
	SecretHash  []byte
	Now         time.Time
}

// HashWebhookSecret devuelve el SHA-256 del secreto. Alcanza un hash rápido
// (no Argon2id como en las contraseñas) porque el secreto son 256 bits
// aleatorios: no hay diccionario que probar.
func HashWebhookSecret(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// VerifySecret compara en tiempo constante: el tiempo de respuesta no revela
// cuántos bytes del hash coinciden.
func (e WebhookEndpoint) VerifySecret(secret string) bool {
	return subtle.ConstantTimeCompare(HashWebhookSecret(secret), e.SecretHash) == 1
}
