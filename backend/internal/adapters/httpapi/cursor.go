package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// pagePosition es el contenido del cursor de paginación: la clave de orden
// del último ítem de la página (un instante y un id, ADR-013). El cliente lo
// recibe como texto opaco (base64url de este JSON) y solo lo devuelve tal
// cual: así se puede cambiar su forma sin romper el contrato. No es secreto
// ni va firmado: alterarlo solo mueve el punto de partida dentro del mismo
// workspace, porque el filtro por workspace lo aplica el servidor.
type pagePosition struct {
	// "u" viene del primer uso (updated_at de los workflows); en las
	// ejecuciones es created_at. El cliente no lo interpreta.
	At time.Time `json:"u"`
	ID string    `json:"i"`
}

func encodeCursor(at time.Time, id string) string {
	// Marshal de un struct con time y string no puede fallar.
	raw, _ := json.Marshal(pagePosition{At: at.UTC(), ID: id})
	return base64.RawURLEncoding.EncodeToString(raw)
}

// decodeCursor valida el cursor por completo antes de usarlo: un id que no
// sea UUID haría fallar la consulta con un 500 en lugar de un 400.
func decodeCursor(s string) (pagePosition, error) {
	invalid := errorf(http.StatusBadRequest, codeInvalidCursor, "cursor is invalid; use the next_cursor value from a previous response")
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return pagePosition{}, invalid
	}
	var p pagePosition
	if err := json.Unmarshal(raw, &p); err != nil || p.At.IsZero() || !isUUID(p.ID) {
		return pagePosition{}, invalid
	}
	return p, nil
}

// pageQuery son ?limit= y ?cursor= ya validados. Limit 0 deja que el caso de
// uso aplique su tamaño por defecto; After nil pide la primera página.
type pageQuery struct {
	Limit int
	After *pagePosition
}

// parsePageQuery lee la paginación de un listado. Un limit fuera de rango es
// un error del cliente y no se corrige en silencio.
func parsePageQuery(q url.Values, maxLimit int) (pageQuery, error) {
	var page pageQuery
	if raw := q.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > maxLimit {
			return page, errorf(http.StatusBadRequest, codeBadRequest,
				"limit must be an integer between 1 and "+strconv.Itoa(maxLimit))
		}
		page.Limit = limit
	}
	if raw := q.Get("cursor"); raw != "" {
		position, err := decodeCursor(raw)
		if err != nil {
			return page, err
		}
		page.After = &position
	}
	return page, nil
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
