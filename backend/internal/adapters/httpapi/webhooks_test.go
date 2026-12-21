package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	appexec "github.com/Juampi095/Orkestria/backend/internal/application/execution"
	domain "github.com/Juampi095/Orkestria/backend/internal/domain/execution"
)

const testPublicID = "AbCdEfGhIjKlMnOpQrStUv"

func sampleEndpoint() domain.WebhookEndpoint {
	return domain.WebhookEndpoint{
		ID: "endpoint-1", WorkspaceID: testWorkspaceID, WorkflowID: testWorkflowID, PublicID: testPublicID,
		SecretHash: []byte("must never be serialized"), Enabled: true, CreatedAt: testNow, UpdatedAt: testNow.Add(time.Hour),
	}
}

const wantWebhookJSON = `"workflow_id":"` + testWorkflowID + `","public_id":"` + testPublicID +
	`","path":"/api/v1/hooks/` + testPublicID + `","enabled":true,"created_at":"2026-12-10T12:00:00Z","updated_at":"2026-12-10T13:00:00Z"`

func TestRotateWebhookEndpoint(t *testing.T) {
	f := &fakeExecutions{creds: appexec.WebhookCredentials{Endpoint: sampleEndpoint(), Secret: "s3cret"}}
	rec := serve(newExecutionRouter(f, nil), workflowRequest(http.MethodPost, "/api/v1/workflows/"+testWorkflowID+"/webhook", ""))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (body %s)", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{`+wantWebhookJSON+`,"secret":"s3cret"}` {
		t.Errorf("body = %s", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if f.call != "RotateWebhook" || f.actor != testActor || f.targetID != testWorkflowID {
		t.Errorf("called %s(%+v, %s)", f.call, f.actor, f.targetID)
	}
}

func TestGetWebhookEndpoint(t *testing.T) {
	f := &fakeExecutions{endpoint: sampleEndpoint()}
	rec := serve(newExecutionRouter(f, nil), workflowRequest(http.MethodGet, "/api/v1/workflows/"+testWorkflowID+"/webhook", ""))

	// Sin secreto ni hash: solo la metadata.
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != `{`+wantWebhookJSON+`}` {
		t.Errorf("status = %d, body = %s", rec.Code, got)
	}
	if f.call != "GetWebhook" || f.actor != testActor || f.targetID != testWorkflowID {
		t.Errorf("called %s(%+v, %s)", f.call, f.actor, f.targetID)
	}
}

// hookRequest arma un request al endpoint público desde una IP fija.
func hookRequest(query, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/hooks/"+testPublicID+query, strings.NewReader(body))
	req.RemoteAddr = "203.0.113.7:4000"
	req.Header.Set(webhookSecretHeader, "s3cret")
	return req
}

func TestWebhookTrigger(t *testing.T) {
	t.Run("starts an execution with the filtered request, without a token", func(t *testing.T) {
		f := &fakeExecutions{start: appexec.WebhookStart{Execution: domain.Execution{ID: testExecutionID}}}
		req := hookRequest("?order=42&order=43&source=shop", `{"total": 10}`)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "shop/1.0")
		req.Header.Set("Authorization", "Bearer must-not-be-stored")
		req.Header.Set("Cookie", "session=must-not-be-stored")
		req.Header.Set(idempotencyKeyHeader, "order-42")
		rec := serve(newExecutionRouter(f, nil), req)

		if rec.Code != http.StatusAccepted || strings.TrimSpace(rec.Body.String()) != `{"execution_id":"`+testExecutionID+`"}` {
			t.Fatalf("status = %d, body = %s; want 202 with the execution id", rec.Code, rec.Body.String())
		}
		if f.publicID != testPublicID || f.secret != "s3cret" {
			t.Errorf("called with public id %q, secret %q", f.publicID, f.secret)
		}
		got := f.hookReq
		if string(got.Body) != `{"total": 10}` || got.IdempotencyKey != "order-42" {
			t.Errorf("body = %s, key = %q", got.Body, got.IdempotencyKey)
		}
		// Primer valor de cada clave de la query; solo los headers permitidos.
		if fmt.Sprint(got.Query) != "map[order:42 source:shop]" {
			t.Errorf("query = %v", got.Query)
		}
		if fmt.Sprint(got.Headers) != "map[content-type:application/json user-agent:shop/1.0]" {
			t.Errorf("headers = %v", got.Headers)
		}
	})

	t.Run("a replayed Idempotency-Key answers 200 with the original", func(t *testing.T) {
		f := &fakeExecutions{start: appexec.WebhookStart{Execution: domain.Execution{ID: testExecutionID}, Replayed: true}}
		rec := serve(newExecutionRouter(f, nil), hookRequest("", `[]`))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), testExecutionID) {
			t.Errorf("status = %d, body = %s; want 200 with the original", rec.Code, rec.Body.String())
		}
	})

	t.Run("a missing secret goes to the use case as empty", func(t *testing.T) {
		f := &fakeExecutions{err: domain.ErrWebhookNotFound}
		req := hookRequest("", `{}`)
		req.Header.Del(webhookSecretHeader)
		assertError(t, serve(newExecutionRouter(f, nil), req), http.StatusNotFound, codeWebhookNotFound)
		if f.call != "StartFromWebhook" || f.secret != "" {
			t.Errorf("called %q with secret %q", f.call, f.secret)
		}
	})

	t.Run("empty query and no allowlisted headers are empty maps", func(t *testing.T) {
		f := &fakeExecutions{}
		serve(newExecutionRouter(f, nil), hookRequest("", `"just text"`))
		if f.hookReq.Query == nil || len(f.hookReq.Query) != 0 || f.hookReq.Headers == nil || len(f.hookReq.Headers) != 0 {
			t.Errorf("query = %#v, headers = %#v", f.hookReq.Query, f.hookReq.Headers)
		}
	})
}

func TestWebhookTriggerRejectsInvalidRequests(t *testing.T) {
	manyKeys := make([]string, maxWebhookQueryKeys+1)
	for i := range manyKeys {
		manyKeys[i] = fmt.Sprintf("k%d=v", i)
	}
	// Largo en caracteres, no en bytes: "é" ocupa dos.
	long := url.QueryEscape(strings.Repeat("é", maxWebhookTextLength+1))
	tests := []struct {
		name, query, body string
		header            [2]string
		status            int
		code              string
	}{
		{"empty body", "", "  ", [2]string{}, http.StatusBadRequest, codeInvalidJSON},
		{"invalid JSON", "", `{"a":`, [2]string{}, http.StatusBadRequest, codeInvalidJSON},
		{"two JSON values", "", `{} {}`, [2]string{}, http.StatusBadRequest, codeInvalidJSON},
		{"NUL in the body", "", `{"a": "\u0000"}`, [2]string{}, http.StatusBadRequest, codeInvalidJSON},
		{"invalid UTF-8 in the body", "", "\"\xff\"", [2]string{}, http.StatusBadRequest, codeInvalidJSON},
		{"number Postgres cannot store", "", `{"x": 1e1000000}`, [2]string{}, http.StatusBadRequest, codeInvalidJSON},
		{"unpaired surrogate escape", "", `["\udfff"]`, [2]string{}, http.StatusBadRequest, codeInvalidJSON},
		{"body too large", "", `"` + strings.Repeat("x", maxWebhookBodyBytes) + `"`, [2]string{}, http.StatusRequestEntityTooLarge, codeBodyTooLarge},
		{"too many query parameters", "?" + strings.Join(manyKeys, "&"), `{}`, [2]string{}, http.StatusBadRequest, codeBadRequest},
		{"long query key", "?" + long + "=v", `{}`, [2]string{}, http.StatusBadRequest, codeBadRequest},
		{"long query value", "?k=" + long, `{}`, [2]string{}, http.StatusBadRequest, codeBadRequest},
		{"NUL in the query", "?k=a%00b", `{}`, [2]string{}, http.StatusBadRequest, codeBadRequest},
		{"malformed query", "?k=%zz", `{}`, [2]string{}, http.StatusBadRequest, codeBadRequest},
		{"long allowlisted header", "", `{}`, [2]string{"User-Agent", strings.Repeat("a", maxWebhookTextLength+1)}, http.StatusBadRequest, codeBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeExecutions{}
			req := hookRequest(tt.query, tt.body)
			if tt.header[0] != "" {
				req.Header.Set(tt.header[0], tt.header[1])
			}
			assertError(t, serve(newExecutionRouter(f, nil), req), tt.status, tt.code)
			if f.call != "" {
				t.Errorf("use case called with an invalid request")
			}
		})
	}

	t.Run("exactly at the limits is accepted", func(t *testing.T) {
		atLimit := url.QueryEscape(strings.Repeat("é", maxWebhookTextLength))
		keys := []string{atLimit + "=" + atLimit}
		for i := 1; i < maxWebhookQueryKeys; i++ {
			keys = append(keys, fmt.Sprintf("k%d=v", i))
		}
		f := &fakeExecutions{}
		req := hookRequest("?"+strings.Join(keys, "&"), `{}`)
		req.Header.Set("User-Agent", strings.Repeat("a", maxWebhookTextLength))
		serve(newExecutionRouter(f, nil), req)
		if f.call != "StartFromWebhook" || len(f.hookReq.Query) != maxWebhookQueryKeys {
			t.Errorf("call = %q, %d query keys; want the use case with %d", f.call, len(f.hookReq.Query), maxWebhookQueryKeys)
		}
	})
}

func TestWebhookTriggerRateLimitPerClient(t *testing.T) {
	clock := &fakeClock{t: testNow}
	f := &fakeExecutions{}
	router := newExecutionRouter(f, clock.now)

	for i := range webhookBurst {
		if rec := serve(router, hookRequest("", `{}`)); rec.Code == http.StatusTooManyRequests {
			t.Fatalf("request %d was rate limited", i+1)
		}
	}
	f.call = ""
	rec := serve(router, hookRequest("", `{}`))
	assertError(t, rec, http.StatusTooManyRequests, codeRateLimited)
	if got := rec.Header().Get("Retry-After"); got != "1" {
		t.Errorf("Retry-After = %q, want 1", got)
	}
	if f.call != "" {
		t.Error("a rate-limited request reached the use case")
	}

	other := hookRequest("", `{}`)
	other.RemoteAddr = "198.51.100.9:4000"
	if rec := serve(router, other); rec.Code == http.StatusTooManyRequests {
		t.Error("another client was rate limited")
	}

	clock.advance(webhookRefill)
	if rec := serve(router, hookRequest("", `{}`)); rec.Code == http.StatusTooManyRequests {
		t.Error("still rate limited after a refill")
	}
}
