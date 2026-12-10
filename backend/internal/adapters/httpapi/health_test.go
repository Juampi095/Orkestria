package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// fakePinger simula la base de datos para testear readiness sin PostgreSQL.
type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestHealthEndpoints(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		path       string
		db         Pinger
		wantStatus int
		wantBody   string
	}{
		{"healthz is ok without database", http.MethodGet, "/healthz", fakePinger{err: errors.New("down")}, http.StatusOK, "ok"},
		{"readyz is ready when database responds", http.MethodGet, "/readyz", fakePinger{}, http.StatusOK, "ready"},
		{"readyz is not ready when database fails", http.MethodGet, "/readyz", fakePinger{err: errors.New("down")}, http.StatusServiceUnavailable, "not_ready"},
		{"healthz rejects other methods", http.MethodPost, "/healthz", fakePinger{}, http.StatusMethodNotAllowed, ""},
		{"unknown route is not found", http.MethodGet, "/nope", fakePinger{}, http.StatusNotFound, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			NewRouter(discardLogger(), Dependencies{DB: tt.db, Now: time.Now}).ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if tt.wantBody == "" {
				return
			}
			if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", ct)
			}
			var body map[string]string
			if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			if body["status"] != tt.wantBody {
				t.Errorf("status field = %q, want %q", body["status"], tt.wantBody)
			}
		})
	}
}

func TestReadyzDoesNotLeakErrorDetails(t *testing.T) {
	rec := httptest.NewRecorder()
	db := fakePinger{err: errors.New("dial tcp 10.0.0.5:5432: connection refused")}
	NewRouter(discardLogger(), Dependencies{DB: db, Now: time.Now}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if got := rec.Body.String(); got != "{\"status\":\"not_ready\"}\n" {
		t.Fatalf("unexpected body %q", got)
	}
}
