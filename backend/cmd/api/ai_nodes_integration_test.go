package main

// Nodos de IA de punta a punta con el worker real y el proveedor simulado:
// extraer, clasificar y elegir la rama según la categoría. Solo corre con
// ORKESTRIA_TEST_DATABASE_URL.

import (
	"context"
	"encoding/json"
	"testing"
)

const aiWorkflow = `{"schema_version": "1.0",
  "nodes": [
    {"id": "start", "type": "trigger.manual"},
    {"id": "extract", "type": "ai.extract", "config": {
      "input": {"kind": "reference", "node_id": "start", "path": "/payload/message"},
      "fields": [{"name": "email", "type": "string", "required": true}, {"name": "phone", "type": "string", "required": true}]}},
    {"id": "classify", "type": "ai.classify", "config": {
      "input": {"kind": "reference", "node_id": "start", "path": "/payload/message"},
      "categories": ["sales", "support"]}},
    {"id": "check", "type": "logic.condition", "config": {
      "left": {"kind": "reference", "node_id": "classify", "path": "/category"},
      "operator": "equals", "right": {"kind": "literal", "value": "support"}}},
    {"id": "ticket", "type": "data.transform", "config": {"fields": {
      "from": {"kind": "reference", "node_id": "extract", "path": "/data/email"}}}}
  ],
  "edges": [
    {"id": "e1", "source_node_id": "start", "source_port": "next", "target_node_id": "extract"},
    {"id": "e2", "source_node_id": "extract", "source_port": "next", "target_node_id": "classify"},
    {"id": "e3", "source_node_id": "classify", "source_port": "next", "target_node_id": "check"},
    {"id": "e4", "source_node_id": "check", "source_port": "true", "target_node_id": "ticket"}
  ]}`

func TestAINodesRouteAnExecution(t *testing.T) {
	e := newWorkerEnvWith(t, aiWorkflow)
	x, err := e.svc.StartManual(context.Background(), e.actor, e.workflowID,
		json.RawMessage(`{"message": "I need support. Email: ana@example.com"}`))
	if err != nil {
		t.Fatalf("start execution: %v", err)
	}
	e.runWorker(1)
	e.waitAllSucceeded(1)

	assertSameJSON(t, "extract output", e.node(x.ID, "extract").Output,
		`{"data": {"email": "ana@example.com", "phone": null}, "missing_fields": ["phone"]}`)
	classify := e.node(x.ID, "classify")
	assertSameJSON(t, "classify output", classify.Output,
		`{"category": "support", "confidence": 0.9, "rationale": "Simulated answer: the text mentions \"support\"."}`)
	assertSameJSON(t, "classify input", classify.Input,
		`{"provider": "mock", "model": "simulated", "input": "I need support. Email: ana@example.com"}`)
	assertSameJSON(t, "ticket output", e.node(x.ID, "ticket").Output, `{"from": "ana@example.com"}`)
}

// Una entrada vacía falla la ejecución en el nodo, sin reintentos.
func TestAINodeWithoutInputFails(t *testing.T) {
	e := newWorkerEnvWith(t, aiWorkflow)
	id := e.start("ana@example.com") // el payload no tiene message
	e.runWorker(1)
	if succeeded := e.waitFinished(); succeeded != 0 {
		t.Fatalf("%d executions succeeded, want the execution failed", succeeded)
	}
	extract := e.node(id, "extract")
	var nodeErr struct{ Kind, Code string }
	if err := json.Unmarshal(extract.Error, &nodeErr); err != nil ||
		nodeErr.Kind != "permanent" || nodeErr.Code != "empty_input" || extract.AttemptCount != 1 {
		t.Errorf("error = %+v after %d attempts, want permanent empty_input after 1", nodeErr, extract.AttemptCount)
	}
}
