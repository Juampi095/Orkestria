package httpapi

import (
	"net/http"
	"testing"
)

// TestUnmatchedRoutesUseTheEnvelope: sin ruta, el API responde con el mismo
// envelope JSON que cualquier otro error, y conserva el 405 con su Allow.
func TestUnmatchedRoutesUseTheEnvelope(t *testing.T) {
	router := newWorkflowRouter(&fakeWorkflows{})
	tests := []struct {
		name, method, path string
		status             int
		code, allow        string
	}{
		{"unknown path", http.MethodGet, "/api/v1/foo", http.StatusNotFound, codeNotFound, ""},
		{"empty path segment", http.MethodGet, "/api/v1/workflows/", http.StatusNotFound, codeNotFound, ""},
		{"wrong method", http.MethodGet, "/api/v1/workflows/" + testWorkflowID + "/publish", http.StatusMethodNotAllowed, codeMethodNotAllowed, "POST"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := serve(router, workflowRequest(tt.method, tt.path, ""))
			assertError(t, rec, tt.status, tt.code)
			if got := rec.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q", got)
			}
			if got := rec.Header().Get("Allow"); got != tt.allow {
				t.Errorf("Allow = %q, want %q", got, tt.allow)
			}
		})
	}
}
