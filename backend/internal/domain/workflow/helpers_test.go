package workflow

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
)

// leadDefinitionJSON es el escenario demo de la spec (§0): un lead entra por
// webhook, se clasifica con IA y una condición lo enruta.
//
//	nodes: 0 trigger_01, 1 classify_01, 2 cond_01, 3 http_01, 4 transform_01
//	edges: 0 trigger->classify, 1 classify->cond, 2 cond-true->http, 3 cond-false->transform
const leadDefinitionJSON = `{
  "schema_version": "1.0",
  "nodes": [
    {"id": "trigger_01", "type": "trigger.webhook", "config": {}, "position": {"x": 0, "y": 0}},
    {"id": "classify_01", "type": "ai.classify", "config": {
      "input": {"kind": "reference", "node_id": "trigger_01", "path": "/body/message"},
      "categories": ["sales", "support"]
    }},
    {"id": "cond_01", "type": "logic.condition", "config": {
      "left": {"kind": "reference", "node_id": "classify_01", "path": "/category"},
      "operator": "equals",
      "right": {"kind": "literal", "value": "sales"}
    }},
    {"id": "http_01", "type": "action.http", "config": {
      "method": "POST",
      "url": "https://crm.example.com/leads",
      "body": {"kind": "reference", "node_id": "trigger_01", "path": "/body"}
    }},
    {"id": "transform_01", "type": "data.transform", "config": {
      "fields": {"summary": {"kind": "operation", "name": "concat", "args": [
        {"kind": "literal", "value": "support: "},
        {"kind": "reference", "node_id": "trigger_01", "path": "/body/message"}
      ]}}
    }}
  ],
  "edges": [
    {"id": "e1", "source_node_id": "trigger_01", "source_port": "next", "target_node_id": "classify_01"},
    {"id": "e2", "source_node_id": "classify_01", "source_port": "next", "target_node_id": "cond_01"},
    {"id": "e3", "source_node_id": "cond_01", "source_port": "true", "target_node_id": "http_01"},
    {"id": "e4", "source_node_id": "cond_01", "source_port": "false", "target_node_id": "transform_01"}
  ]
}`

// literalTransformConfig es una config válida sin referencias, para nodos de relleno.
const literalTransformConfig = `{"fields": {"x": {"kind": "literal", "value": 1}}}`

func leadDefinition(t *testing.T) Definition {
	t.Helper()
	d, err := ParseDefinition([]byte(leadDefinitionJSON))
	if err != nil {
		t.Fatalf("parse lead definition: %v", err)
	}
	return d
}

func newNode(id string, typ NodeType, config string) Node {
	return Node{ID: id, Type: typ, Config: json.RawMessage(config)}
}

func newEdge(id, source string, port Port, target string) Edge {
	return Edge{ID: id, SourceNodeID: source, SourcePort: port, TargetNodeID: target}
}

// keys resume problemas como "code@path" para comparar sin depender del texto
// de los mensajes, que puede cambiar sin romper el contrato.
func keys(ps []Problem) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.Code+"@"+p.Path)
	}
	return out
}

func assertKeys(t *testing.T, got []Problem, want []string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	if g := keys(got); !slices.Equal(g, want) {
		t.Errorf("problems mismatch\n got: %q\nwant: %q", g, want)
	}
}

// validationProblems extrae los problemas de un *ValidationError o falla el test.
func validationProblems(t *testing.T, err error) []Problem {
	t.Helper()
	var verr *ValidationError
	if !errors.As(err, &verr) {
		t.Fatalf("expected *ValidationError, got %v", err)
	}
	return verr.Problems
}
