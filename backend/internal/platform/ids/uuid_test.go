package ids

import (
	"regexp"
	"testing"
)

// Formato canónico de un UUID v4: el 13.º dígito es 4 y el 17.º es 8, 9, a o b.
var uuidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestNewUUIDFormatAndUniqueness(t *testing.T) {
	const n = 1000
	seen := make(map[string]bool, n)
	for range n {
		id := NewUUID()
		if !uuidV4.MatchString(id) {
			t.Fatalf("%q is not a canonical UUID v4", id)
		}
		if seen[id] {
			t.Fatalf("duplicate id %q", id)
		}
		seen[id] = true
	}
}
