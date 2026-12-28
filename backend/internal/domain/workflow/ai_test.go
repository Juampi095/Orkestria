package workflow

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestEvaluateAIInput(t *testing.T) {
	const ref = `{"input": {"kind": "reference", "node_id": "t", "path": "/v"}, "categories": ["a", "b"], "instruction": "be brief"}`
	tests := []struct {
		name, value, want, wantCode string
	}{
		{"text is sent as it is", `" hola <b> "`, " hola <b> ", ""},
		{"other values are sent as JSON", `{"m": "a<b", "n": 12345678901234567890}`, `{"m":"a<b","n":12345678901234567890}`, ""},
		{"false and zero are content", `0`, "0", ""},
		{"null", `null`, "", EvalCodeEmptyInput},
		{"blank text", `" \n\t"`, "", EvalCodeEmptyInput},
		{"at the limit", `"` + strings.Repeat("a", MaxAIInputBytes) + `"`, strings.Repeat("a", MaxAIInputBytes), ""},
		{"over the limit", `"` + strings.Repeat("a", MaxAIInputBytes+1) + `"`, "", EvalCodeInputTooLarge},
		{"the limit is in bytes", `"` + strings.Repeat("ñ", MaxAIInputBytes/2+1) + `"`, "", EvalCodeInputTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, err := DecodeValue([]byte(`{"v": ` + tt.value + `}`))
			if err != nil {
				t.Fatal(err)
			}
			got, err := EvaluateClassify(json.RawMessage(ref), Outputs{"t": v})
			var evalErr *EvaluationError
			if tt.wantCode != "" {
				if !errors.As(err, &evalErr) || evalErr.Code != tt.wantCode || evalErr.Path != "/input" {
					t.Errorf("err = %v, want %s at /input", err, tt.wantCode)
				}
				return
			}
			want := ClassifyTask{Input: tt.want, Categories: []string{"a", "b"}, Instruction: "be brief"}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("task = %+v, %v; want %+v", got, err, want)
			}
		})
	}
}

func TestEvaluateAIBadConfig(t *testing.T) {
	for _, config := range []string{`{`, `{}`, `{"input": {"kind": "reference", "node_id": "ghost", "path": ""}}`} {
		if _, err := EvaluateClassify(json.RawMessage(config), Outputs{}); err == nil {
			t.Errorf("EvaluateClassify(%s) succeeded", config)
		}
		if _, err := EvaluateExtract(json.RawMessage(config), Outputs{}); err == nil {
			t.Errorf("EvaluateExtract(%s) succeeded", config)
		}
	}
}

func TestClassifyParseResult(t *testing.T) {
	task := ClassifyTask{Categories: []string{"sales", "support"}}
	long := strings.Repeat("ñ", maxRationaleLength+5)
	tests := []struct {
		name, raw string
		want      Classification
		wantErr   string
	}{
		{"valid", `{"category": "sales", "confidence": 0.5, "rationale": "r"}`, Classification{"sales", 0.5, "r"}, ""},
		{"bounds are included", `{"category": "support", "confidence": 1, "rationale": ""}`, Classification{"support", 1, ""}, ""},
		{"extra keys are dropped", `{"category": "sales", "confidence": 0, "rationale": "r", "publish": true}`, Classification{"sales", 0, "r"}, ""},
		{"long rationale is cut", `{"category": "sales", "confidence": 0, "rationale": "` + long + `"}`, Classification{"sales", 0, long[:2*maxRationaleLength]}, ""},
		{"empty", ``, Classification{}, "not valid JSON"},
		{"text around the JSON", "```json\n{}\n```", Classification{}, "not valid JSON"},
		{"two values", `{} {}`, Classification{}, "not valid JSON"},
		{"not an object", `null`, Classification{}, "JSON object"},
		{"unknown category", `{"category": "billing", "confidence": 1, "rationale": "r"}`, Classification{}, "configured categories"},
		{"category in another case", `{"category": "Sales", "confidence": 1, "rationale": "r"}`, Classification{}, "configured categories"},
		{"key in another case", `{"Category": "sales", "confidence": 1, "rationale": "r"}`, Classification{}, "category must be"},
		{"confidence above 1", `{"category": "sales", "confidence": 1.01, "rationale": "r"}`, Classification{}, "between 0 and 1"},
		{"negative confidence", `{"category": "sales", "confidence": -0.1, "rationale": "r"}`, Classification{}, "between 0 and 1"},
		{"confidence as text", `{"category": "sales", "confidence": "0.9", "rationale": "r"}`, Classification{}, "confidence must be"},
		{"no confidence", `{"category": "sales", "rationale": "r"}`, Classification{}, "confidence must be"},
		{"no rationale", `{"category": "sales", "confidence": 1}`, Classification{}, "rationale must be"},
		{"NUL", `{"category": "sales", "confidence": 1, "rationale": "\u0000"}`, Classification{}, "NUL"},
		{"lone surrogate", `{"category": "sales", "confidence": 1, "rationale": "\ud800"}`, Classification{}, "surrogate"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := task.ParseResult([]byte(tt.raw))
			checkParse(t, got, err, tt.want, tt.wantErr)
		})
	}
}

func TestExtractParseResult(t *testing.T) {
	task := ExtractTask{Fields: []ExtractField{
		{Name: "email", Type: "string", Required: true},
		{Name: "budget", Type: "number"},
		{Name: "urgent", Type: "boolean", Required: true},
	}}
	tests := []struct {
		name, raw string
		want      Extraction
		wantErr   string
	}{
		{"complete", `{"email": "a@b.c", "budget": 10.50, "urgent": false}`,
			Extraction{map[string]any{"email": "a@b.c", "budget": json.Number("10.50"), "urgent": false}, []string{}}, ""},
		{"absent, null and blank are missing", `{"email": " ", "budget": null}`,
			Extraction{map[string]any{"email": nil, "budget": nil, "urgent": nil}, []string{"email", "urgent"}}, ""},
		{"extra keys are dropped", `{"email": "a", "urgent": true, "role": "owner"}`,
			Extraction{map[string]any{"email": "a", "budget": nil, "urgent": true}, []string{}}, ""},
		{"number as text", `{"email": "a", "budget": "10", "urgent": true}`, Extraction{}, `"budget" must be a number`},
		{"text as object", `{"email": {}, "urgent": true}`, Extraction{}, `"email" must be a string`},
		{"boolean as number", `{"email": "a", "urgent": 1}`, Extraction{}, `"urgent" must be a boolean`},
		{"unstorable number", `{"budget": 1e999999}`, Extraction{}, "supported range"},
		{"not an object", `[]`, Extraction{}, "JSON object"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := task.ParseResult([]byte(tt.raw))
			checkParse(t, got, err, tt.want, tt.wantErr)
		})
	}
}

func checkParse(t *testing.T, got any, err error, want any, wantErr string) {
	t.Helper()
	if wantErr != "" {
		if err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("err = %v, want one containing %q", err, wantErr)
		}
		return
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("result = %+v, %v; want %+v", got, err, want)
	}
}
