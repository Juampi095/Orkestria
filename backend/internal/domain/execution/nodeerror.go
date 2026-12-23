package execution

import (
	"fmt"
	"time"
)

// ErrorKind clasifica el fallo de un nodo (spec §4.1). Solo los reintentables
// vuelven a la cola; el resto falla el nodo en el primer intento. La spec
// también nombra "validation" y "cancelled": se agregan cuando un nodo los
// produzca (la config ya se valida al publicar y la cancelación en curso llega
// en M3).
type ErrorKind string

const (
	ErrorPermanent ErrorKind = "permanent"
	ErrorRetryable ErrorKind = "retryable"
)

// NodeError es el error que devuelve la ejecución de un nodo. Code es estable
// (lo ve el usuario en el historial). Message no lleva secretos ni payloads
// enteros: a lo sumo cita un fragmento acotado del valor que falló (64 bytes),
// que solo ve el propio workspace.
type NodeError struct {
	Kind    ErrorKind `json:"kind"`
	Code    string    `json:"code"`
	Message string    `json:"message"`
	// Details son datos estructurados para depurar, por ejemplo el código de
	// estado y el comienzo del body de una respuesta HTTP fallida. Acotados:
	// quedan en el historial.
	Details map[string]any `json:"details,omitempty"`
}

func (e *NodeError) Error() string {
	return fmt.Sprintf("%s error %s: %s", e.Kind, e.Code, e.Message)
}

// PermanentError crea un error que no se reintenta.
func PermanentError(code, format string, args ...any) *NodeError {
	return &NodeError{Kind: ErrorPermanent, Code: code, Message: fmt.Sprintf(format, args...)}
}

// CodeLeaseExpired: el worker que procesaba el nodo dejó de responder (se cayó
// o se colgó) y su lease venció. Cuenta como un intento (decisión D3).
const CodeLeaseExpired = "lease_expired"

// LeaseExpiredError es el error que registra el reaper al recuperar un job.
func LeaseExpiredError() *NodeError {
	return RetryableError(CodeLeaseExpired, "the worker processing this node stopped responding")
}

// RetryableError crea un error transitorio que se reintenta si quedan intentos.
func RetryableError(code, format string, args ...any) *NodeError {
	return &NodeError{Kind: ErrorRetryable, Code: code, Message: fmt.Sprintf(format, args...)}
}

// Política de reintentos (spec §4.9). max_attempts cuenta el intento inicial.
const (
	DefaultMaxAttempts = 3
	initialRetryDelay  = time.Second
	maxRetryDelay      = 30 * time.Second
)

// ShouldRetry indica si, tras fallar el intento número attempt (desde 1), el
// nodo vuelve a la cola.
func ShouldRetry(err *NodeError, attempt, maxAttempts int) bool {
	return err.Kind == ErrorRetryable && attempt < maxAttempts
}

// RetryDelay es la espera antes del intento siguiente a attempt: backoff
// exponencial (1s, 2s, 4s… hasta 30s) con "equal jitter": la mitad fija y la
// otra mitad aleatoria. jitter es un valor en [0, 1), lo pasa el llamador para
// que la función sea determinista en los tests. El jitter evita que muchos
// jobs que fallaron juntos reintenten todos en el mismo instante.
func RetryDelay(attempt int, jitter float64) time.Duration {
	attempt = max(attempt, 1)
	base := maxRetryDelay
	if attempt <= 5 { // desde el intento 6, 1s << 5 = 32s ya supera el máximo
		base = min(initialRetryDelay<<(attempt-1), maxRetryDelay)
	}
	jitter = max(0, min(jitter, 1))
	half := base / 2
	return half + time.Duration(float64(half)*jitter)
}
