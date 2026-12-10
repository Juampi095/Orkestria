package httpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type decodeTarget struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func TestDecodeJSON(t *testing.T) {
	const limit = 64
	tests := []struct {
		name        string
		body        string
		wantStatus  int // 0 = sin error
		wantCode    string
		wantMessage string
	}{
		{name: "valid object", body: `{"name":"a","count":2}`},
		{name: "empty body", body: ``, wantStatus: 400, wantCode: codeInvalidJSON, wantMessage: "request body is required"},
		{name: "syntax error", body: `{"name":}`, wantStatus: 400, wantCode: codeInvalidJSON, wantMessage: "malformed JSON at byte 9"},
		{name: "truncated", body: `{"name":"a"`, wantStatus: 400, wantCode: codeInvalidJSON, wantMessage: "malformed JSON: unexpected end of body"},
		{name: "wrong field type", body: `{"count":"x"}`, wantStatus: 400, wantCode: codeInvalidJSON, wantMessage: `field "count" has the wrong type (got string)`},
		{name: "not an object", body: `[1,2]`, wantStatus: 400, wantCode: codeInvalidJSON, wantMessage: "request body must be a JSON object"},
		{name: "unknown field", body: `{"nme":"a"}`, wantStatus: 400, wantCode: codeInvalidJSON, wantMessage: `unknown field "nme"`},
		{name: "trailing value", body: `{"name":"a"}{}`, wantStatus: 400, wantCode: codeInvalidJSON, wantMessage: "request body must contain a single JSON object"},
		{name: "too large", body: `{"name":"` + strings.Repeat("a", limit) + `"}`, wantStatus: 413, wantCode: codeBodyTooLarge, wantMessage: "request body must not exceed 64 bytes"},
		{name: "too large after first value", body: `{}` + strings.Repeat(" ", limit), wantStatus: 413, wantCode: codeBodyTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tt.body))
			var dst decodeTarget
			err := decodeJSON(httptest.NewRecorder(), req, &dst, limit)

			if tt.wantStatus == 0 {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if dst.Name != "a" || dst.Count != 2 {
					t.Fatalf("decoded %+v", dst)
				}
				return
			}
			var reqErr *requestError
			if !errors.As(err, &reqErr) {
				t.Fatalf("error = %v, want *requestError", err)
			}
			if reqErr.status != tt.wantStatus || reqErr.code != tt.wantCode {
				t.Errorf("got %d %s, want %d %s", reqErr.status, reqErr.code, tt.wantStatus, tt.wantCode)
			}
			if tt.wantMessage != "" && reqErr.message != tt.wantMessage {
				t.Errorf("message = %q, want %q", reqErr.message, tt.wantMessage)
			}
		})
	}
}

// Los mensajes llegan al cliente: no deben revelar tipos ni paquetes de Go.
func TestDecodeJSONDoesNotLeakGoTypes(t *testing.T) {
	bodies := []string{`{"count":"x"}`, `[1]`, `{"count":1.5}`, `"text"`}
	for _, body := range bodies {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		err := decodeJSON(httptest.NewRecorder(), req, &decodeTarget{}, 1024)
		if err == nil {
			t.Fatalf("%s: expected error", body)
		}
		for _, leak := range []string{"httpapi", "decodeTarget", "int", "Go "} {
			if strings.Contains(err.Error(), leak) {
				t.Errorf("%s: message %q leaks %q", body, err.Error(), leak)
			}
		}
	}
}
