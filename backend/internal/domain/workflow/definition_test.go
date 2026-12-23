package workflow

import (
	"strings"
	"testing"
)

func TestParseDefinition(t *testing.T) {
	t.Run("missing config and lists are normalized", func(t *testing.T) {
		d, err := ParseDefinition([]byte(`{"schema_version": "1.0", "nodes": [{"id": "t", "type": "trigger.manual"}]}`))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := string(d.Nodes[0].Config); got != "{}" {
			t.Errorf("config = %s, want {}", got)
		}
		if d.Edges == nil {
			t.Error("edges should be an empty slice, not nil")
		}
	})

	invalid := map[string]string{
		"malformed JSON":       `{"schema_version": `,
		"unknown field":        `{"schema_version": "1.0", "nodes": [], "edges": [], "extra": true}`,
		"unknown node field":   `{"schema_version": "1.0", "nodes": [{"id": "t", "type": "trigger.manual", "script": "x"}]}`,
		"trailing data":        `{"schema_version": "1.0"} {}`,
		"not an object":        `[]`,
		"wrong type for nodes": `{"schema_version": "1.0", "nodes": {}}`,
	}
	for name, raw := range invalid {
		t.Run(name, func(t *testing.T) {
			_, err := ParseDefinition([]byte(raw))
			assertKeys(t, validationProblems(t, err), []string{"invalid_json@"})
		})
	}
}

// TestDecodeErrorsDoNotLeakGoTypes: los mensajes de decodificación llegan al
// cliente del API, así que no pueden nombrar tipos internos de Go.
func TestDecodeErrorsDoNotLeakGoTypes(t *testing.T) {
	tests := []struct {
		name, raw, want string
	}{
		{"wrong type at a field", `{"nodes": "x"}`, `field "nodes" has the wrong type (got string)`},
		// Desde Go 1.27, encoding/json incluye los índices de los arrays en el campo.
		{"wrong type deep inside", `{"nodes": [{"id": "a", "position": {"x": "1"}}]}`, `field "nodes.0.position.x" has the wrong type (got string)`},
		// Un número válido que no entra en el campo: el tipo JSON es el correcto.
		{"number out of range", `{"nodes": [{"id": "a", "position": {"x": 1e1000000}}]}`,
			`field "nodes.0.position.x" has a number out of range or not allowed here (got number 1e1000000)`},
		{"not an object", `[]`, "expected a JSON object, got array"},
		{"unknown field", `{"schema_version": "1.0", "nope": 1}`, `unknown field "nope"`},
		{"truncated", `{"nodes": [`, "unexpected end of JSON"},
		{"syntax error", `{"nodes": ]}`, "malformed JSON at byte 11"},
		{"trailing data", `{} {}`, "unexpected data after JSON value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseDefinition([]byte(tt.raw))
			msg := assertSingleProblem(t, err, CodeInvalidJSON)
			if want := "invalid definition: " + tt.want; msg != want {
				t.Errorf("message = %q, want %q", msg, want)
			}
		})
	}

	t.Run("node config", func(t *testing.T) {
		def, err := ParseDefinition([]byte(`{"schema_version": "1.0",
		  "nodes": [{"id": "t", "type": "trigger.manual"},
		    {"id": "h", "type": "action.http", "config": {"method": "GET", "url": "https://example.com", "timeout_ms": "5"}}],
		  "edges": [{"id": "e", "source_node_id": "t", "source_port": "next", "target_node_id": "h"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		msg := assertSingleProblem(t, def.validateForPublish(DefaultLimits()).err(), CodeInvalidConfig)
		if want := `invalid config: field "timeout_ms" has the wrong type (got string)`; msg != want {
			t.Errorf("message = %q, want %q", msg, want)
		}
	})
}

// assertSingleProblem exige un ValidationError con un único problema del código dado y devuelve su mensaje.
func assertSingleProblem(t *testing.T, err error, code string) string {
	t.Helper()
	verr, ok := err.(*ValidationError)
	if !ok || len(verr.Problems) != 1 || verr.Problems[0].Code != code {
		t.Fatalf("err = %v, want a single %s problem", err, code)
	}
	return verr.Problems[0].Message
}

func TestValidateStructure(t *testing.T) {
	tests := []struct {
		name   string
		limits Limits
		mutate func(d *Definition)
		want   []string
	}{
		{
			name:   "valid",
			mutate: func(*Definition) {},
		},
		{
			name: "draft without trigger or edges is structurally valid",
			mutate: func(d *Definition) {
				d.Nodes = []Node{newNode("a", NodeDataTransform, `{}`)}
				d.Edges = nil
			},
		},
		{
			name:   "unsupported schema version",
			mutate: func(d *Definition) { d.SchemaVersion = "2.0" },
			want:   []string{"unsupported_schema_version@/schema_version"},
		},
		{
			name:   "too many nodes stops further checks",
			limits: Limits{MaxNodes: 2, MaxEdges: 30},
			mutate: func(d *Definition) { d.Nodes[0].ID = "bad id" },
			want:   []string{"too_many_nodes@/nodes"},
		},
		{
			name:   "too many edges",
			limits: Limits{MaxNodes: 25, MaxEdges: 3},
			mutate: func(*Definition) {},
			want:   []string{"too_many_edges@/edges"},
		},
		{
			name:   "node id with invalid characters",
			mutate: func(d *Definition) { d.Nodes[4].ID = "bad id" },
			// El edge e4 sigue apuntando al id viejo.
			want: []string{"invalid_id@/nodes/4/id", "unknown_node@/edges/3/target_node_id"},
		},
		{
			name: "node id too long",
			mutate: func(d *Definition) {
				d.Nodes = append(d.Nodes, newNode(strings.Repeat("a", maxElementIDLength+1), NodeDataTransform, `{}`))
			},
			want: []string{"invalid_id@/nodes/5/id"},
		},
		{
			name:   "duplicate node id",
			mutate: func(d *Definition) { d.Nodes[4].ID = "http_01" },
			want:   []string{"duplicate_id@/nodes/4/id", "unknown_node@/edges/3/target_node_id"},
		},
		{
			name:   "duplicate edge id",
			mutate: func(d *Definition) { d.Edges[3].ID = "e1" },
			want:   []string{"duplicate_id@/edges/3/id"},
		},
		{
			name:   "empty edge id",
			mutate: func(d *Definition) { d.Edges[0].ID = "" },
			want:   []string{"invalid_id@/edges/0/id"},
		},
		{
			name:   "unknown node type",
			mutate: func(d *Definition) { d.Nodes[4].Type = "code.python" },
			want:   []string{"unknown_node_type@/nodes/4/type"},
		},
		{
			name:   "config must be an object",
			mutate: func(d *Definition) { d.Nodes[0].Config = []byte(`[]`) },
			want:   []string{"invalid_config@/nodes/0/config"},
		},
		{
			name: "NUL inside a node config value",
			mutate: func(d *Definition) {
				d.Nodes[4].Config = []byte(`{"fields": {"x": {"kind": "literal", "value": "a\u0000b"}}}`)
			},
			want: []string{"invalid_value@/nodes/4/config/fields/x/value"},
		},
		{
			name: "NUL inside a config key",
			mutate: func(d *Definition) {
				d.Nodes[4].Config = []byte(`{"fields": {"a\u0000": {"kind": "literal", "value": 1}}}`)
			},
			want: []string{"invalid_value@/nodes/4/config/fields/a\x00"},
		},
		{
			name: "number outside the supported range in a config value",
			mutate: func(d *Definition) {
				d.Nodes[4].Config = []byte(`{"fields": {"x": {"kind": "literal", "value": [1, 0e-20000]}}}`)
			},
			want: []string{"invalid_value@/nodes/4/config/fields/x/value/1"},
		},
		{
			// encoding/json lo reemplazaría por U+FFFD; jsonb lo rechaza.
			name: "unpaired surrogate escape in a config",
			mutate: func(d *Definition) {
				d.Nodes[4].Config = []byte(`{"fields": {"x": {"kind": "literal", "value": "\udc00"}}}`)
			},
			want: []string{"invalid_value@/nodes/4/config"},
		},
		{
			name: "invalid UTF-8 in a config",
			mutate: func(d *Definition) {
				d.Nodes[4].Config = []byte("{\"fields\": {\"x\": {\"kind\": \"literal\", \"value\": \"\xc3\"}}}")
			},
			want: []string{"invalid_value@/nodes/4/config"},
		},
		{
			name:   "NUL in an edge port",
			mutate: func(d *Definition) { d.Edges[0].SourcePort = "next\x00" },
			want:   []string{"invalid_value@/edges/0/source_port"},
		},
		{
			name: "edge endpoints must exist",
			mutate: func(d *Definition) {
				d.Edges = append(d.Edges, newEdge("e5", "ghost", PortNext, "phantom"))
			},
			want: []string{"unknown_node@/edges/4/source_node_id", "unknown_node@/edges/4/target_node_id"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			limits := tt.limits
			if limits == (Limits{}) {
				limits = DefaultLimits()
			}
			d := leadDefinition(t)
			tt.mutate(&d)
			assertKeys(t, d.validateStructure(limits), tt.want)
		})
	}
}

func TestDefinitionCloneIsDeep(t *testing.T) {
	original := leadDefinition(t)
	c := original.clone()

	c.Nodes[0].ID = "changed"
	c.Nodes[1].Config[0] = '['
	c.Edges[0].ID = "changed"

	if original.Nodes[0].ID == "changed" || original.Nodes[1].Config[0] != '{' || original.Edges[0].ID == "changed" {
		t.Fatal("mutating the clone changed the original definition")
	}
}

func TestValidationErrorMessage(t *testing.T) {
	err := &ValidationError{Problems: []Problem{
		{Code: CodeMissingTrigger, Path: "", Message: "exactly one trigger node is required"},
		{Code: CodeInvalidValue, Path: "/nodes/0/config/url", Message: "url must be an absolute http or https URL"},
	}}
	want := "validation failed: exactly one trigger node is required; /nodes/0/config/url: url must be an absolute http or https URL"
	if got := err.Error(); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestDefinitionNavigation(t *testing.T) {
	d := leadDefinition(t)

	trigger, ok := d.Trigger()
	if !ok || trigger.ID != "trigger_01" {
		t.Errorf("Trigger() = %q, %v; want trigger_01", trigger.ID, ok)
	}
	if n, ok := d.Node("cond_01"); !ok || n.Type != NodeLogicCondition {
		t.Errorf("Node(cond_01) = %+v, %v", n, ok)
	}
	if _, ok := d.Node("missing"); ok {
		t.Error("Node(missing) found a node")
	}

	successors := []struct {
		source string
		port   Port
		want   string // vacío: sin edge
	}{
		{"trigger_01", PortNext, "classify_01"},
		{"cond_01", PortTrue, "http_01"},
		{"cond_01", PortFalse, "transform_01"},
		{"cond_01", PortNext, ""},
		{"transform_01", PortNext, ""},
	}
	for _, s := range successors {
		got := ""
		if n, ok := d.Successor(s.source, s.port); ok {
			got = n.ID
		}
		if got != s.want {
			t.Errorf("Successor(%s, %s) = %q, want %q", s.source, s.port, got, s.want)
		}
	}

	if _, ok := (Definition{Nodes: []Node{newNode("t", NodeDataTransform, literalTransformConfig)}}).Trigger(); ok {
		t.Error("a draft without trigger reported one")
	}
}
