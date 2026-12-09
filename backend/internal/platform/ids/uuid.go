// Package ids genera identificadores únicos.
package ids

import (
	"crypto/rand"
	"fmt"
)

// NewUUID devuelve un UUID versión 4 (RFC 9562): 122 bits aleatorios de
// crypto/rand. Usamos v4 y no v7 porque v7 expone el instante de creación
// en cada ID que aparece en una URL, y la ventaja de v7 (inserciones
// ordenadas en el índice) no pesa a la escala del MVP.
func NewUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])  // crypto/rand.Read nunca devuelve error desde Go 1.24.
	b[6] = b[6]&0x0f | 0x40 // versión 4
	b[8] = b[8]&0x3f | 0x80 // variante RFC 9562
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
