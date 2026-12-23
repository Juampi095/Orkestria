package workflow

import "testing"

// TestCheckStorableJSON: los bordes se verificaron contra PostgreSQL
// (select '...'::jsonb): jsonb rechaza UTF-8 inválido, surrogates sin pareja,
// NUL y números fuera del rango de numeric.
func TestCheckStorableJSON(t *testing.T) {
	tests := []struct {
		name, raw string
		want      *UnstorableJSON
	}{
		{"plain object", `{"a": [1, "x", null, true, 1.5e10]}`, nil},
		{"surrogate pair", `"\ud83d\ude00"`, nil},
		{"escaped backslash before u", `"\\ud800"`, nil}, // texto "\ud800", no un escape
		{"zero", `0`, nil},
		{"invalid UTF-8", "\"\xff\"", &UnstorableJSON{Reason: reasonInvalidUTF8}},
		{"lone high surrogate", `"\ud800"`, &UnstorableJSON{Reason: reasonSurrogate}},
		{"lone low surrogate", `"a\udc00"`, &UnstorableJSON{Reason: reasonSurrogate}},
		{"high followed by non-low", `"\ud800\u0041"`, &UnstorableJSON{Reason: reasonSurrogate}},
		{"NUL in a value", `{"a": {"b": "x\u0000"}}`, &UnstorableJSON{Path: "/a/b", Reason: reasonNUL}},
		{"NUL in a key", `{"a\u0000": 1}`, &UnstorableJSON{Path: "/a\x00", Reason: reasonNUL}},
		{"number too large", `[1, 1e1000]`, &UnstorableJSON{Path: "/1", Reason: reasonNumber}},
		{"zero with a huge exponent", `{"z": 0e-20000}`, &UnstorableJSON{Path: "/z", Reason: reasonNumber}},
		{"first problem in key order", `{"b": 1e1000, "a": "\u0000"}`, &UnstorableJSON{Path: "/a", Reason: reasonNUL}},
		{"pointer escaping", `{"a/b~": 1e1000}`, &UnstorableJSON{Path: "/a~1b~0", Reason: reasonNumber}},
		{"not JSON", `{`, &UnstorableJSON{Reason: reasonInvalidJSON}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CheckStorableJSON([]byte(tt.raw))
			switch {
			case got == nil && tt.want == nil:
			case got == nil || tt.want == nil || *got != *tt.want:
				t.Errorf("CheckStorableJSON(%s) = %+v, want %+v", tt.raw, got, tt.want)
			}
		})
	}
}
