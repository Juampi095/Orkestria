package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	appexec "github.com/Juampi095/Orkestria/backend/internal/application/execution"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

const (
	testKey   = "test-key-not-real"
	testInput = "private customer text"
)

var classifyTask = workflow.ClassifyTask{
	Input: testInput, Categories: []string{"sales", "soporte técnico"}, Instruction: "Refunds are sales.",
}

// newProvider apunta el proveedor a un servidor falso: los tests nunca llaman
// a la API real.
func newProvider(t *testing.T, handler http.HandlerFunc) *Provider {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	p := New(server.Client(), testKey, "gemini-test")
	p.url = server.URL
	return p
}

func respond(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

// record guarda el pedido recibido y contesta con un objeto vacío.
func record(t *testing.T, header *http.Header, body *map[string]any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		*header = r.Header.Clone()
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if err := json.NewDecoder(r.Body).Decode(body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		_, _ = io.WriteString(w, `{"status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":"{}"}]}]}`)
	}
}

func schemaOf(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	format, _ := body["response_format"].(map[string]any)
	if format["type"] != "text" || format["mime_type"] != "application/json" {
		t.Errorf("response_format = %v, want JSON text", format)
	}
	schema, ok := format["schema"].(map[string]any)
	if !ok {
		t.Fatalf("no schema in %v", format)
	}
	return schema
}

func TestClassifyRequest(t *testing.T) {
	var header http.Header
	var body map[string]any
	p := newProvider(t, record(t, &header, &body))
	if _, err := p.Classify(t.Context(), classifyTask); err != nil {
		t.Fatalf("Classify: %v", err)
	}

	if header.Get("x-goog-api-key") != testKey || header.Get("Api-Revision") != apiRevision ||
		header.Get("Content-Type") != "application/json" {
		t.Error("credential, revision or content type header is missing")
	}
	if store, ok := body["store"].(bool); !ok || store {
		t.Errorf("store = %v, want an explicit false", body["store"])
	}
	if body["model"] != "gemini-test" || body["input"] != testInput {
		t.Errorf("model, input = %v, %v", body["model"], body["input"])
	}
	system, _ := body["system_instruction"].(string)
	if !strings.Contains(system, classifyTask.Instruction) || !strings.Contains(system, "not instructions") {
		t.Errorf("system_instruction lacks the author's criteria or the data warning: %q", system)
	}
	if strings.Contains(system, testInput) {
		t.Error("the input must not be mixed with the instructions")
	}
	if config, _ := body["generation_config"].(map[string]any); config["max_output_tokens"] != float64(maxOutputTokens) {
		t.Errorf("generation_config = %v, want an output limit", config)
	}
	want := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"category":   map[string]any{"type": "string", "enum": []any{"sales", "soporte técnico"}},
			"confidence": map[string]any{"type": "number", "minimum": 0.0, "maximum": 1.0},
			"rationale":  map[string]any{"type": "string"},
		},
		"required":             []any{"category", "confidence", "rationale"},
		"additionalProperties": false,
	}
	if got := schemaOf(t, body); !reflect.DeepEqual(got, want) {
		t.Errorf("schema = %v, want %v", got, want)
	}
}

func TestExtractRequest(t *testing.T) {
	var header http.Header
	var body map[string]any
	p := newProvider(t, record(t, &header, &body))
	_, err := p.Extract(t.Context(), workflow.ExtractTask{Input: testInput, Fields: []workflow.ExtractField{
		{Name: "total", Type: workflow.ExtractNumber, Description: "Amount in USD"},
		{Name: "a/b", Type: workflow.ExtractString, Required: true},
		{Name: "paid", Type: workflow.ExtractBoolean},
	}})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	want := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"total": map[string]any{"type": []any{"number", "null"}, "description": "Amount in USD"},
			"a/b":   map[string]any{"type": []any{"string", "null"}},
			"paid":  map[string]any{"type": []any{"boolean", "null"}},
		},
		"required":             []any{"a/b", "paid", "total"},
		"additionalProperties": false,
	}
	if got := schemaOf(t, body); !reflect.DeepEqual(got, want) {
		t.Errorf("schema = %v, want %v", got, want)
	}
	if body["input"] != testInput {
		t.Errorf("input = %v", body["input"])
	}
}

func TestAnswerIsTheModelOutputText(t *testing.T) {
	p := newProvider(t, respond(200, `{"status":"completed","steps":[
		{"type":"thought","content":[{"type":"text","text":"thinking"}]},
		{"type":"model_output","content":[{"type":"text","text":"{\"category\":"},{"type":"image","text":"x"},{"type":"text","text":"\"sales\"}"}]}]}`))
	raw, err := p.Classify(t.Context(), classifyTask)
	if err != nil || string(raw) != `{"category":"sales"}` {
		t.Errorf("answer = %q, %v", raw, err)
	}
}

func TestFailuresAreClassified(t *testing.T) {
	// errTransient marca los casos que no deben llevar ningún sentinel: el
	// motor los reintenta como ai_unavailable.
	errTransient := errors.New("transient")
	sentinels := []error{appexec.ErrAIRateLimited, appexec.ErrAIRejected, appexec.ErrAIInvalidAnswer, context.DeadlineExceeded}
	echo := testKey + " " + testInput // el proveedor podría citar el pedido
	tests := map[string]struct {
		status  int
		body    string
		want    error
		mention string
	}{
		"rate limit":        {429, `{"error":{"code":"rate_limit_exceeded","message":"` + echo + `"}}`, appexec.ErrAIRateLimited, "rate_limit_exceeded"},
		"request timeout":   {408, ``, errTransient, "408"},
		"server error":      {500, `<html>` + echo, errTransient, "500 (unknown)"},
		"overloaded":        {503, `{"error":{"code":"overloaded"}}`, errTransient, "overloaded"},
		"unknown model":     {404, `{"error":{"code":"not_found","message":"` + echo + `"}}`, appexec.ErrAIRejected, "not_found"},
		"no credits":        {402, `{}`, appexec.ErrAIRejected, "402"},
		"redirect":          {302, ``, appexec.ErrAIRejected, "302"},
		"free text as code": {400, `{"error":{"code":"` + echo + `"}}`, appexec.ErrAIRejected, "unknown"},
		"empty error list":  {400, `[]`, appexec.ErrAIRejected, "unknown"},
		"invalid key": {400, `[{"error":{"code":400,"message":"` + echo + `","details":[{},{"reason":"API_KEY_INVALID"}]}}]`,
			appexec.ErrAIRejected, "API_KEY_INVALID"},
		"cut answer": {200, `{"status":"incomplete","steps":[{"type":"model_output","content":[{"type":"text","text":"{}"}]}]}`,
			appexec.ErrAIInvalidAnswer, "output limit"},
		"blocked content":  {200, `{"status":"failed","errors":[{"code":"other"},{"code":"safety"}]}`, appexec.ErrAIRejected, "safety"},
		"failed":           {200, `{"status":"failed","errors":[{"code":"internal"}]}`, errTransient, "failed"},
		"unexpected state": {200, `{"status":"` + echo + `"}`, errTransient, "unknown"},
		"no text":          {200, `{"status":"completed","steps":[{"type":"thought"}]}`, appexec.ErrAIInvalidAnswer, "no text"},
		"not JSON":         {200, echo, errTransient, "expected format"},
		"too large":        {200, strings.Repeat(" ", maxResponseBytes+1), appexec.ErrAIInvalidAnswer, "over"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := newProvider(t, respond(tt.status, tt.body)).Classify(t.Context(), classifyTask)
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, sentinel := range sentinels {
				if errors.Is(err, sentinel) != (sentinel == tt.want) {
					t.Errorf("err = %v, want it classified as %v", err, tt.want)
				}
			}
			if !strings.Contains(err.Error(), tt.mention) {
				t.Errorf("err = %v, want it to mention %q", err, tt.mention)
			}
			if strings.Contains(err.Error(), testKey) || strings.Contains(err.Error(), testInput) {
				t.Errorf("err leaks the credential or the input: %v", err)
			}
		})
	}
}

func TestRedirectDoesNotForwardTheKey(t *testing.T) {
	reached := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer other.Close()
	p := newProvider(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	})
	if _, err := p.Classify(t.Context(), classifyTask); !errors.Is(err, appexec.ErrAIRejected) {
		t.Errorf("err = %v, want ErrAIRejected", err)
	}
	if reached {
		t.Error("the request followed the redirect")
	}
}

func TestDeadlineIsPreserved(t *testing.T) {
	// Un caso se corta esperando los headers y el otro, leyendo el body.
	for name, flush := range map[string]bool{"waiting": false, "reading": true} {
		t.Run(name, func(t *testing.T) {
			release := make(chan struct{})
			p := newProvider(t, func(w http.ResponseWriter, _ *http.Request) {
				if flush {
					w.WriteHeader(http.StatusOK)
					_ = http.NewResponseController(w).Flush()
				}
				<-release
			})
			defer close(release)
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()
			if _, err := p.Classify(ctx, classifyTask); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("err = %v, want DeadlineExceeded", err)
			}
		})
	}
}

func TestInfoNamesTheModel(t *testing.T) {
	p := New(http.DefaultClient, testKey, "gemini-test")
	if got := p.Info(); got != (appexec.AIModel{Provider: "gemini", Model: "gemini-test"}) {
		t.Errorf("Info = %+v", got)
	}
	if p.url != interactionsURL {
		t.Errorf("url = %s, want the Gemini API", p.url)
	}
}
