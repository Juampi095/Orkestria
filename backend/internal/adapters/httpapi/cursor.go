package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"time"

	"github.com/Juampi095/Orkestria/backend/internal/application/authoring"
)

// cursorPayload es el contenido del cursor de paginación. El cliente lo
// recibe como texto opaco (base64url de este JSON) y solo lo devuelve tal
// cual: así se puede cambiar su forma sin romper el contrato. No es secreto
// ni va firmado: alterarlo solo mueve el punto de partida dentro del mismo
// workspace, porque el filtro por workspace lo aplica el servidor.
type cursorPayload struct {
	UpdatedAt time.Time `json:"u"`
	ID        string    `json:"i"`
}

func encodeCursor(c authoring.WorkflowCursor) string {
	// Marshal de un struct con time y string no puede fallar.
	raw, _ := json.Marshal(cursorPayload{UpdatedAt: c.UpdatedAt.UTC(), ID: c.ID})
	return base64.RawURLEncoding.EncodeToString(raw)
}

// decodeCursor valida el cursor por completo antes de usarlo: un id que no
// sea UUID haría fallar la consulta con un 500 en lugar de un 400.
func decodeCursor(s string) (authoring.WorkflowCursor, error) {
	invalid := errorf(http.StatusBadRequest, codeInvalidCursor, "cursor is invalid; use the next_cursor value from a previous response")
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return authoring.WorkflowCursor{}, invalid
	}
	var p cursorPayload
	if err := json.Unmarshal(raw, &p); err != nil || p.UpdatedAt.IsZero() || !isUUID(p.ID) {
		return authoring.WorkflowCursor{}, invalid
	}
	return authoring.WorkflowCursor{UpdatedAt: p.UpdatedAt, ID: p.ID}, nil
}

// isUUID acepta la forma canónica 8-4-4-4-12 en hexadecimal, que es como
// PostgreSQL devuelve los uuid y como los genera ids.NewUUID.
func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !isHexDigit(c) {
				return false
			}
		}
	}
	return true
}

func isHexDigit(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}
