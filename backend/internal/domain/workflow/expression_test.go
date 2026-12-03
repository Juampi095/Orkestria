package workflow

import (
	"slices"
	"strings"
	"testing"
)

// nestedTrim envuelve un literal en n operaciones trim: profundidad total n+1.
func nestedTrim(n int) string {
	return strings.Repeat(`{"kind": "operation", "name": "trim", "args": [`, n) +
		`{"kind": "literal", "value": " x "}` + strings.Repeat(`]}`, n)
}

func TestExpressionValidate(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{name: "string literal", raw: `{"kind": "literal", "value": "hello"}`},
		{name: "null literal", raw: `{"kind": "literal", "value": null}`},
		{name: "object literal", raw: `{"kind": "literal", "value": {"a": [1, 2]}}`},
		{name: "literal without value", raw: `{"kind": "literal"}`, want: []string{"required@/value"}},
		{
			name: "literal with reference fields",
			raw:  `{"kind": "literal", "value": 1, "node_id": "trigger_01"}`,
			want: []string{"not_allowed@"},
		},
		{name: "reference", raw: `{"kind": "reference", "node_id": "trigger_01", "path": "/body/email"}`},
		{name: "reference to whole output", raw: `{"kind": "reference", "node_id": "trigger_01"}`},
		{name: "reference with escaped pointer", raw: `{"kind": "reference", "node_id": "t", "path": "/a~0b/c~1d"}`},
		{name: "reference without node", raw: `{"kind": "reference", "path": "/body"}`, want: []string{"required@/node_id"}},
		{
			name: "reference path without leading slash",
			raw:  `{"kind": "reference", "node_id": "t", "path": "body.email"}`,
			want: []string{"invalid_value@/path"},
		},
		{
			name: "reference path with invalid escape",
			raw:  `{"kind": "reference", "node_id": "t", "path": "/a~2"}`,
			want: []string{"invalid_value@/path"},
		},
		{
			name: "reference path ending in tilde",
			raw:  `{"kind": "reference", "node_id": "t", "path": "/a~"}`,
			want: []string{"invalid_value@/path"},
		},
		{
			name: "reference with args",
			raw:  `{"kind": "reference", "node_id": "t", "args": []}`,
			want: []string{"not_allowed@"},
		},
		{
			name: "lowercase operation",
			raw:  `{"kind": "operation", "name": "lowercase", "args": [{"kind": "reference", "node_id": "t", "path": "/email"}]}`,
		},
		{
			name: "concat with three args",
			raw: `{"kind": "operation", "name": "concat", "args": [
				{"kind": "literal", "value": "a"}, {"kind": "literal", "value": "b"}, {"kind": "literal", "value": "c"}]}`,
		},
		{
			name: "unsupported operation",
			raw:  `{"kind": "operation", "name": "eval", "args": [{"kind": "literal", "value": "1+1"}]}`,
			want: []string{"unsupported_operation@/name"},
		},
		{
			name: "trim with two args",
			raw:  `{"kind": "operation", "name": "trim", "args": [{"kind": "literal", "value": "a"}, {"kind": "literal", "value": "b"}]}`,
			want: []string{"invalid_value@/args"},
		},
		{
			name: "concat with one arg",
			raw:  `{"kind": "operation", "name": "concat", "args": [{"kind": "literal", "value": "a"}]}`,
			want: []string{"invalid_value@/args"},
		},
		{
			name: "operation with a value",
			raw:  `{"kind": "operation", "name": "trim", "value": "x", "args": [{"kind": "literal", "value": "a"}]}`,
			want: []string{"not_allowed@"},
		},
		{
			name: "invalid nested argument",
			raw:  `{"kind": "operation", "name": "trim", "args": [{"kind": "literal"}]}`,
			want: []string{"required@/args/0/value"},
		},
		{name: "unknown kind", raw: `{"kind": "script", "value": "x"}`, want: []string{"invalid_value@/kind"}},
		{name: "depth at the limit", raw: nestedTrim(4)},
		{
			name: "depth over the limit",
			raw:  nestedTrim(5),
			want: []string{"expression_too_deep@/args/0/args/0/args/0/args/0/args/0"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var e Expression
			if err := decodeStrict([]byte(tt.raw), &e); err != nil {
				t.Fatalf("decode: %v", err)
			}
			var ps problems
			e.validate("", 1, DefaultLimits().MaxExpressionDepth, &ps)
			assertKeys(t, ps, tt.want)
		})
	}
}

func TestCollectReferences(t *testing.T) {
	raw := `{"kind": "operation", "name": "concat", "args": [
		{"kind": "literal", "value": "x"},
		{"kind": "reference", "node_id": "a", "path": ""},
		{"kind": "operation", "name": "lowercase", "args": [{"kind": "reference", "node_id": "b", "path": "/email"}]}
	]}`
	var e Expression
	if err := decodeStrict([]byte(raw), &e); err != nil {
		t.Fatalf("decode: %v", err)
	}

	var found []locatedExpression
	e.collectReferences("/root", &found)

	var got []string
	for _, r := range found {
		got = append(got, r.path+"->"+r.expr.NodeID)
	}
	want := []string{"/root/args/1->a", "/root/args/2/args/0->b"}
	if !slices.Equal(got, want) {
		t.Errorf("references = %q, want %q", got, want)
	}
}
