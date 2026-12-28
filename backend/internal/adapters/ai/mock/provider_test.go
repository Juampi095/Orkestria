package mock

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

func TestClassify(t *testing.T) {
	tests := []struct {
		name, input    string
		categories     []string
		wantCategory   string
		wantConfidence float64
	}{
		{"mentioned category", "I need SUPPORT, please", []string{"sales", "support"}, "support", matchConfidence},
		{"several words", "a tech-support issue", []string{"sales", "tech support"}, "tech support", matchConfidence},
		{"part of a word does not count", "wholesales team", []string{"support", "sales"}, "support", fallbackConfidence},
		{"no category", "hola", []string{"sales", "support"}, "sales", fallbackConfidence},
		{"nothing to compare", "???", []string{"sales", "---"}, "sales", fallbackConfidence},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			task := workflow.ClassifyTask{Input: tt.input, Categories: tt.categories}
			raw, err := Provider{}.Classify(context.Background(), task)
			if err != nil {
				t.Fatal(err)
			}
			got, err := task.ParseResult(raw)
			if err != nil || got.Category != tt.wantCategory || got.Confidence != tt.wantConfidence {
				t.Errorf("result = %+v, %v; want %s with %v", got, err, tt.wantCategory, tt.wantConfidence)
			}
		})
	}
}

func TestExtract(t *testing.T) {
	fields := []workflow.ExtractField{
		{Name: "email", Type: "string", Required: true},
		{Name: "budget", Type: "number"},
		{Name: "urgent", Type: "boolean"},
	}
	tests := []struct {
		name, input string
		want        map[string]any
	}{
		{"labelled text", "Email: ana@example.com\nbudget = 1500; urgent: yes",
			map[string]any{"email": "ana@example.com", "budget": json.Number("1500"), "urgent": true}},
		{"JSON object", `{"email": "ana@example.com", "budget": 1500, "urgent": false}`,
			map[string]any{"email": "ana@example.com", "budget": json.Number("1500"), "urgent": false}},
		{"other types are not converted", `{"email": 5, "budget": "a lot", "urgent": "maybe"}`,
			map[string]any{"email": nil, "budget": nil, "urgent": nil}},
		{"label inside another word", "myemail: x", map[string]any{"email": nil, "budget": nil, "urgent": nil}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			task := workflow.ExtractTask{Input: tt.input, Fields: fields}
			raw, err := Provider{}.Extract(context.Background(), task)
			if err != nil {
				t.Fatal(err)
			}
			got, err := task.ParseResult(raw)
			if err != nil || !reflect.DeepEqual(got.Data, tt.want) {
				t.Errorf("data = %v, %v; want %v", got.Data, err, tt.want)
			}
		})
	}
}
