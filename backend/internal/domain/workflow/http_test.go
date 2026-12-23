package workflow

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestEvaluateHTTPRequest(t *testing.T) {
	trigger, err := DecodeValue([]byte(`{"payload": {"email": "ana@example.com", "id": 12345678901234567890,
		"vip": true, "tags": ["a"], "note": "line\nbreak", "missing": null}}`))
	if err != nil {
		t.Fatal(err)
	}
	out := Outputs{"trigger_01": trigger}
	ref := func(path string) string {
		return `{"kind": "reference", "node_id": "trigger_01", "path": "` + path + `"}`
	}

	t.Run("resolves headers and body", func(t *testing.T) {
		req, err := EvaluateHTTPRequest(json.RawMessage(`{"method": "POST", "url": "https://api.example.com/leads",
			"headers": {"X-Email": `+ref("/payload/email")+`, "X-Id": `+ref("/payload/id")+`,
				"X-Vip": `+ref("/payload/vip")+`, "X-Optional": `+ref("/payload/missing")+`},
			"body": `+ref("/payload")+`, "timeout_ms": 2500}`), out)
		if err != nil {
			t.Fatal(err)
		}
		// El id grande conserva todos sus dígitos y el null no produce header.
		wantHeaders := map[string]string{"X-Email": "ana@example.com", "X-Id": "12345678901234567890", "X-Vip": "true"}
		if req.Method != "POST" || req.URL != "https://api.example.com/leads" || !reflect.DeepEqual(req.Headers, wantHeaders) {
			t.Errorf("request = %+v", req)
		}
		if !req.HasBody || !reflect.DeepEqual(req.Body, trigger.(map[string]any)["payload"]) {
			t.Errorf("body = %v (has %v)", req.Body, req.HasBody)
		}
		if req.Timeout != 2500*time.Millisecond {
			t.Errorf("timeout = %s", req.Timeout)
		}
	})

	t.Run("defaults", func(t *testing.T) {
		req, err := EvaluateHTTPRequest(json.RawMessage(`{"method": "GET", "url": "https://x.io"}`), out)
		if err != nil {
			t.Fatal(err)
		}
		if req.HasBody || req.Timeout != DefaultHTTPTimeout || len(req.Headers) != 0 {
			t.Errorf("request = %+v", req)
		}
	})

	t.Run("a body that resolves to null is still sent", func(t *testing.T) {
		req, err := EvaluateHTTPRequest(json.RawMessage(`{"method": "POST", "url": "https://x.io", "body": `+ref("/payload/missing")+`}`), out)
		if err != nil || !req.HasBody || req.Body != nil {
			t.Errorf("request = %+v, err %v", req, err)
		}
	})

	for name, tt := range map[string]struct{ header, code, path string }{
		"object header":      {ref("/payload/tags"), EvalCodeTypeMismatch, "/headers/X-Bad"},
		"header line break":  {ref("/payload/note"), EvalCodeInvalidHeaderValue, "/headers/X-Bad"},
		"literal line break": {`{"kind": "literal", "value": "a\r\nInjected: yes"}`, EvalCodeInvalidHeaderValue, "/headers/X-Bad"},
		"unavailable node":   {`{"kind": "reference", "node_id": "later", "path": ""}`, EvalCodeReferenceUnavailable, "/headers/X-Bad/node_id"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := EvaluateHTTPRequest(json.RawMessage(`{"method": "GET", "url": "https://x.io", "headers": {"X-Bad": `+tt.header+`}}`), out)
			var evalErr *EvaluationError
			if !errors.As(err, &evalErr) || evalErr.Code != tt.code || evalErr.Path != tt.path {
				t.Errorf("err = %v, want %s at %s", err, tt.code, tt.path)
			}
		})
	}
}

func TestValidHeaderValue(t *testing.T) {
	for value, want := range map[string]bool{
		"plain": true, "with\ttab": true, "ñandú": true, "": true,
		"a\nb": false, "a\rb": false, "nul\x00": false, "del\x7f": false,
	} {
		if got := validHeaderValue(value); got != want {
			t.Errorf("validHeaderValue(%q) = %v, want %v", value, got, want)
		}
	}
}

func TestNodeMaxAttemptsOverride(t *testing.T) {
	for name, tt := range map[string]struct {
		node   Node
		want   int
		wantOK bool
	}{
		"http with retry policy":    {newNode("h", NodeActionHTTP, `{"method": "GET", "url": "https://x.io", "retry_policy": {"max_attempts": 1}}`), 1, true},
		"http without retry policy": {newNode("h", NodeActionHTTP, `{"method": "GET", "url": "https://x.io"}`), 0, false},
		"other node type":           {newNode("t", NodeDataTransform, `{"fields": {}}`), 0, false},
		"unreadable config":         {newNode("h", NodeActionHTTP, `{"retry_policy": "x"}`), 0, false},
	} {
		got, ok := tt.node.MaxAttemptsOverride()
		if got != tt.want || ok != tt.wantOK {
			t.Errorf("%s: MaxAttemptsOverride() = %d, %v; want %d, %v", name, got, ok, tt.want, tt.wantOK)
		}
	}
}
