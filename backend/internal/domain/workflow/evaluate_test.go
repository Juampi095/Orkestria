package workflow

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// triggerOutput imita la salida de un trigger.webhook con campos de varios tipos.
const triggerOutput = `{
  "body": {
    "email": "  Ana@Example.COM ",
    "name": "Ana",
    "age": 42,
    "score": 7.5,
    "big_id": 12345678901234567890,
    "vip": true,
    "nothing": null,
    "tags": ["lead", "es", 3],
    "address": {"city": "Rosario"},
    "a/b": "slash",
    "m~n": "tilde",
    "count_text": " 12 "
  }
}`

func testOutputs(t *testing.T) Outputs {
	t.Helper()
	v, err := DecodeValue([]byte(triggerOutput))
	if err != nil {
		t.Fatalf("decode trigger output: %v", err)
	}
	return Outputs{"trigger_01": v}
}

func parseExpression(t *testing.T, raw string) Expression {
	t.Helper()
	var e Expression
	if err := json.Unmarshal([]byte(raw), &e); err != nil {
		t.Fatalf("parse expression %s: %v", raw, err)
	}
	return e
}

func ref(path string) string {
	return `{"kind": "reference", "node_id": "trigger_01", "path": "` + path + `"}`
}

func op(name string, args ...string) string {
	return `{"kind": "operation", "name": "` + name + `", "args": [` + strings.Join(args, ",") + `]}`
}

func lit(value string) string { return `{"kind": "literal", "value": ` + value + `}` }

func TestDecodeValue(t *testing.T) {
	v, err := DecodeValue([]byte(`{"id": 12345678901234567890}`))
	if err != nil {
		t.Fatalf("DecodeValue: %v", err)
	}
	if got := v.(map[string]any)["id"]; got != json.Number("12345678901234567890") {
		t.Errorf("big integer lost precision: %v", got)
	}
	for _, bad := range []string{``, `{`, `{} {}`, `1 2`} {
		if _, err := DecodeValue([]byte(bad)); err == nil {
			t.Errorf("DecodeValue(%q) accepted invalid input", bad)
		}
	}
}

func TestExpressionEvaluate(t *testing.T) {
	tests := []struct {
		name string
		expr string
		want any
	}{
		{"literal string", lit(`"hola"`), "hola"},
		{"literal object", lit(`{"a": [1, null]}`), map[string]any{"a": []any{json.Number("1"), nil}}},
		{"whole output", ref(""), nil}, // se compara aparte: ver abajo
		{"nested field", ref("/body/address/city"), "Rosario"},
		{"array index", ref("/body/tags/1"), "es"},
		{"escaped slash", ref("/body/a~1b"), "slash"},
		{"escaped tilde", ref("/body/m~0n"), "tilde"},
		{"missing field is null", ref("/body/phone"), nil},
		{"through a scalar is null", ref("/body/name/first"), nil},
		{"index out of range is null", ref("/body/tags/9"), nil},
		{"leading zero index is null", ref("/body/tags/01"), nil},
		{"non numeric index is null", ref("/body/tags/-"), nil},
		{"explicit null", ref("/body/nothing"), nil},
		{"trim", op("trim", ref("/body/email")), "Ana@Example.COM"},
		{"lowercase nested", op("lowercase", op("trim", ref("/body/email"))), "ana@example.com"},
		{"uppercase", op("uppercase", ref("/body/name")), "ANA"},
		{"string op on null", op("lowercase", ref("/body/phone")), nil},
		{"to_string number", op("to_string", ref("/body/score")), "7.5"},
		{"to_string big id keeps digits", op("to_string", ref("/body/big_id")), "12345678901234567890"},
		{"to_string bool", op("to_string", ref("/body/vip")), "true"},
		{"to_string null", op("to_string", ref("/body/phone")), nil},
		{"to_number trims", op("to_number", ref("/body/count_text")), json.Number("12")},
		{"to_number number", op("to_number", ref("/body/age")), json.Number("42")},
		{"to_number exponent", op("to_number", lit(`"-1.5e3"`)), json.Number("-1.5e3")},
		{"to_number null", op("to_number", ref("/body/phone")), nil},
		{"to_number zero with the largest exponent", op("to_number", lit(`"0e1100"`)), json.Number("0e1100")},
		{"to_number zero with the smallest exponent", op("to_number", lit(`"-0.0e-1100"`)), json.Number("-0.0e-1100")},
		{"to_number largest in range", op("to_number", lit(`"9.99e999"`)), json.Number("9.99e999")},
		{"to_number smallest in range", op("to_number", lit(`"-1e-1000"`)), json.Number("-1e-1000")},
		{"concat mixed scalars", op("concat", ref("/body/name"), lit(`" "`), ref("/body/age"), lit(`" "`), ref("/body/vip")), "Ana 42 true"},
		{"concat skips null", op("concat", ref("/body/name"), ref("/body/phone"), lit(`"!"`)), "Ana!"},
	}
	out := testOutputs(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseExpression(t, tt.expr).Evaluate("/x", out)
			if err != nil {
				t.Fatalf("Evaluate: %v", err)
			}
			want := tt.want
			if tt.name == "whole output" {
				want = out["trigger_01"]
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %#v, want %#v", got, want)
			}
		})
	}
}

func TestExpressionEvaluateErrors(t *testing.T) {
	tests := []struct {
		name     string
		expr     string
		wantCode string
		wantPath string
	}{
		{"node not on path", `{"kind": "reference", "node_id": "other", "path": "/x"}`, EvalCodeReferenceUnavailable, "/x/node_id"},
		{"string op on number", op("trim", ref("/body/age")), EvalCodeTypeMismatch, "/x/args/0"},
		{"string op on object", op("uppercase", ref("/body/address")), EvalCodeTypeMismatch, "/x/args/0"},
		{"to_string object", op("to_string", ref("/body/address")), EvalCodeTypeMismatch, "/x/args/0"},
		{"to_number text", op("to_number", ref("/body/name")), EvalCodeInvalidNumber, "/x/args/0"},
		{"to_number hex", op("to_number", lit(`"0x10"`)), EvalCodeInvalidNumber, "/x/args/0"},
		{"to_number NaN", op("to_number", lit(`"NaN"`)), EvalCodeInvalidNumber, "/x/args/0"},
		{"to_number Inf", op("to_number", lit(`"Inf"`)), EvalCodeInvalidNumber, "/x/args/0"},
		{"to_number bool", op("to_number", ref("/body/vip")), EvalCodeTypeMismatch, "/x/args/0"},
		// Válidos para JSON pero fuera de lo que PostgreSQL guarda en jsonb.
		{"to_number too large", op("to_number", lit(`"1e200000"`)), EvalCodeInvalidNumber, "/x/args/0"},
		{"to_number at the upper bound", op("to_number", lit(`"1e1000"`)), EvalCodeInvalidNumber, "/x/args/0"},
		{"to_number too small", op("to_number", lit(`"1e-1001"`)), EvalCodeInvalidNumber, "/x/args/0"},
		{"to_number exponent overflow", op("to_number", lit(`"1e99999999999999999999"`)), EvalCodeInvalidNumber, "/x/args/0"},
		// Un cero no tiene magnitud, pero numeric guarda la escala que
		// implica su exponente: 0e-16383 son 16385 caracteres al leerlo.
		{"to_number zero with a huge negative exponent", op("to_number", lit(`"0e-16383"`)), EvalCodeInvalidNumber, "/x/args/0"},
		{"to_number zero with an exponent Postgres cannot store", op("to_number", lit(`"0e-20000"`)), EvalCodeInvalidNumber, "/x/args/0"},
		{"to_number zero with a huge positive exponent", op("to_number", lit(`"0e9999999999"`)), EvalCodeInvalidNumber, "/x/args/0"},
		{"to_number zero just past the exponent bound", op("to_number", lit(`"0e1101"`)), EvalCodeInvalidNumber, "/x/args/0"},
		{"to_number too many digits", op("to_number", lit(`"`+strings.Repeat("1", 101)+`"`)), EvalCodeInvalidNumber, "/x/args/0"},
		{"concat array", op("concat", ref("/body/name"), ref("/body/tags")), EvalCodeTypeMismatch, "/x/args/1"},
		{"error in nested arg keeps path", op("lowercase", op("trim", ref("/body/age"))), EvalCodeTypeMismatch, "/x/args/0/args/0"},
		{"unknown operation", op("eval", lit(`"x"`)), EvalCodeInvalidConfig, "/x/name"},
		{"unknown kind", `{"kind": "script"}`, EvalCodeInvalidConfig, "/x/kind"},
	}
	out := testOutputs(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseExpression(t, tt.expr).Evaluate("/x", out)
			assertEvalError(t, err, tt.wantCode, tt.wantPath)
		})
	}
}

func assertEvalError(t *testing.T, err error, code, path string) {
	t.Helper()
	var ee *EvaluationError
	if !errors.As(err, &ee) {
		t.Fatalf("got error %v, want *EvaluationError", err)
	}
	if ee.Code != code || ee.Path != path {
		t.Errorf("got %s@%s (%s), want %s@%s", ee.Code, ee.Path, ee.Message, code, path)
	}
}

func TestEvaluationErrorMessageIsBounded(t *testing.T) {
	long := strings.Repeat("ñ", 200)
	_, err := parseExpression(t, op("to_number", lit(`"`+long+`"`))).Evaluate("/x", Outputs{})
	if err == nil {
		t.Fatal("expected an error")
	}
	if len(err.Error()) > 200 {
		t.Errorf("message copies too much user data (%d bytes): %s", len(err.Error()), err)
	}
	if !strings.Contains(err.Error(), "…") || strings.ContainsRune(err.Error(), '�') {
		t.Errorf("value should be cut on a rune boundary with an ellipsis: %s", err)
	}
}

func TestEvaluateTransform(t *testing.T) {
	config := `{"fields": {
	  "email": ` + op("lowercase", op("trim", ref("/body/email"))) + `,
	  "phone": ` + ref("/body/phone") + `,
	  "city": ` + ref("/body/address/city") + `
	}}`
	got, err := EvaluateTransform(json.RawMessage(config), testOutputs(t))
	if err != nil {
		t.Fatalf("EvaluateTransform: %v", err)
	}
	want := map[string]any{"email": "ana@example.com", "phone": nil, "city": "Rosario"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
}

func TestEvaluateTransformErrors(t *testing.T) {
	_, err := EvaluateTransform(json.RawMessage(`{"fields": {"n": `+op("trim", ref("/body/age"))+`}}`), testOutputs(t))
	assertEvalError(t, err, EvalCodeTypeMismatch, "/fields/n/args/0")

	_, err = EvaluateTransform(json.RawMessage(`{"fields": {}, "extra": 1}`), testOutputs(t))
	var ee *EvaluationError
	if !errors.As(err, &ee) || ee.Code != EvalCodeInvalidConfig {
		t.Errorf("invalid config: got %v, want %s", err, EvalCodeInvalidConfig)
	}
}

// TestLeadScenarioTransform evalúa el nodo transform del escenario demo con la
// salida de su ancestro, como lo hará el motor.
func TestLeadScenarioTransform(t *testing.T) {
	d := leadDefinition(t)
	trigger, err := DecodeValue([]byte(`{"body": {"message": "need help"}}`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := EvaluateTransform(d.Nodes[4].Config, Outputs{"trigger_01": trigger})
	if err != nil {
		t.Fatalf("EvaluateTransform: %v", err)
	}
	if got["summary"] != "support: need help" {
		t.Errorf("summary = %#v", got["summary"])
	}
}

func condition(left, operator, right string) json.RawMessage {
	c := `{"left": ` + left + `, "operator": "` + operator + `"`
	if right != "" {
		c += `, "right": ` + right
	}
	return json.RawMessage(c + `}`)
}

func TestEvaluateCondition(t *testing.T) {
	tests := []struct {
		name   string
		config json.RawMessage
		want   bool
	}{
		{"equals string", condition(ref("/body/name"), "equals", lit(`"Ana"`)), true},
		{"equals is case sensitive", condition(ref("/body/name"), "equals", lit(`"ana"`)), false},
		{"equals number by value", condition(ref("/body/age"), "equals", lit(`42.0`)), true},
		{"equals big ids differ by one", condition(ref("/body/big_id"), "equals", lit(`12345678901234567891`)), false},
		{"equals big ids same", condition(ref("/body/big_id"), "equals", lit(`12345678901234567890`)), true},
		// 100 caracteres es el máximo: la comparación sigue siendo exacta.
		{"equals 100-digit numbers differ in the last digit", condition(lit(`1`+strings.Repeat("0", 98)+`1`), "equals", lit(`1`+strings.Repeat("0", 98)+`2`)), false},
		{"equals 100-digit numbers same", condition(lit(`1`+strings.Repeat("0", 98)+`1`), "equals", lit(`1`+strings.Repeat("0", 98)+`1`)), true},
		{"equals does not coerce", condition(ref("/body/age"), "equals", lit(`"42"`)), false},
		{"equals null", condition(ref("/body/phone"), "equals", lit(`null`)), true},
		{"equals object deep", condition(ref("/body/address"), "equals", lit(`{"city": "Rosario"}`)), true},
		{"equals array order matters", condition(ref("/body/tags"), "equals", lit(`["es", "lead", 3]`)), false},
		{"not_equals", condition(ref("/body/name"), "not_equals", lit(`"Bob"`)), true},
		{"not_equals other type", condition(ref("/body/vip"), "not_equals", lit(`"true"`)), true},
		{"contains substring", condition(ref("/body/email"), "contains", lit(`"Example"`)), true},
		{"contains substring missing", condition(ref("/body/email"), "contains", lit(`"gmail"`)), false},
		{"contains array element", condition(ref("/body/tags"), "contains", lit(`"lead"`)), true},
		{"contains array number", condition(ref("/body/tags"), "contains", lit(`3.0`)), true},
		{"contains array missing", condition(ref("/body/tags"), "contains", lit(`"en"`)), false},
		{"greater_than", condition(ref("/body/age"), "greater_than", lit(`18`)), true},
		{"greater_than equal", condition(ref("/body/age"), "greater_than", lit(`42`)), false},
		{"greater_or_equal", condition(ref("/body/age"), "greater_or_equal", lit(`42`)), true},
		{"less_than decimal", condition(ref("/body/score"), "less_than", lit(`7.6`)), true},
		{"less_or_equal", condition(ref("/body/score"), "less_or_equal", lit(`7.5`)), true},
		{"less_or_equal false", condition(ref("/body/score"), "less_or_equal", lit(`-1e3`)), false},
		{"greater_than big ids", condition(ref("/body/big_id"), "greater_than", lit(`12345678901234567889`)), true},
		{"greater_than 100-digit numbers", condition(lit(`9`+strings.Repeat("0", 98)+`2`), "greater_than", lit(`9`+strings.Repeat("0", 98)+`1`)), true},
		{"to_number then compare", condition(op("to_number", ref("/body/count_text")), "greater_than", lit(`10`)), true},
		{"exists value", condition(ref("/body/name"), "exists", ""), true},
		{"exists false for missing", condition(ref("/body/phone"), "exists", ""), false},
		{"exists false for null", condition(ref("/body/nothing"), "exists", ""), false},
		{"exists empty string", condition(lit(`""`), "exists", ""), true},
		{"not_exists missing", condition(ref("/body/phone"), "not_exists", ""), true},
		{"not_exists value", condition(ref("/body/vip"), "not_exists", ""), false},
	}
	out := testOutputs(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := EvaluateCondition(tt.config, out)
			if err != nil {
				t.Fatalf("EvaluateCondition: %v", err)
			}
			if got.Matched != tt.want {
				t.Errorf("got %v, want %v", got.Matched, tt.want)
			}
		})
	}
}

func TestEvaluateConditionOperands(t *testing.T) {
	out := testOutputs(t)
	tests := []struct {
		name   string
		config json.RawMessage
		want   map[string]any
	}{
		{"binary keeps both resolved", condition(op("trim", lit(`" Ana "`)), "equals", ref("/body/name")),
			map[string]any{"left": "Ana", "right": "Ana"}},
		{"unary keeps only left", condition(ref("/body/phone"), "exists", ""), map[string]any{"left": nil}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := EvaluateCondition(tt.config, out)
			if err != nil {
				t.Fatalf("EvaluateCondition: %v", err)
			}
			if !reflect.DeepEqual(got.Operands, tt.want) {
				t.Errorf("operands = %#v, want %#v", got.Operands, tt.want)
			}
		})
	}
}

func TestEvaluateConditionErrors(t *testing.T) {
	tests := []struct {
		name     string
		config   json.RawMessage
		wantCode string
		wantPath string
	}{
		{"order on strings", condition(ref("/body/name"), "greater_than", lit(`"A"`)), EvalCodeTypeMismatch, "/left"},
		{"order with text right", condition(ref("/body/age"), "less_than", lit(`"50"`)), EvalCodeTypeMismatch, "/right"},
		{"order on null", condition(ref("/body/phone"), "greater_than", lit(`1`)), EvalCodeTypeMismatch, "/left"},
		{"order out of range", condition(lit(`1e3000000000`), "greater_than", lit(`1`)), EvalCodeInvalidNumber, "/left"},
		{"contains on number", condition(ref("/body/age"), "contains", lit(`4`)), EvalCodeTypeMismatch, "/left"},
		{"contains on null", condition(ref("/body/phone"), "contains", lit(`"x"`)), EvalCodeTypeMismatch, "/left"},
		{"contains string with number", condition(ref("/body/name"), "contains", lit(`1`)), EvalCodeTypeMismatch, "/right"},
		{"error inside left", condition(op("trim", ref("/body/age")), "exists", ""), EvalCodeTypeMismatch, "/left/args/0"},
		{"error inside right", condition(ref("/body/name"), "equals", op("to_number", ref("/body/name"))), EvalCodeInvalidNumber, "/right/args/0"},
		{"missing right", condition(ref("/body/name"), "equals", ""), EvalCodeInvalidConfig, "/right"},
		{"missing left", json.RawMessage(`{"operator": "exists"}`), EvalCodeInvalidConfig, "/left"},
		{"unknown operator", condition(ref("/body/name"), "matches", lit(`"A"`)), EvalCodeInvalidConfig, "/operator"},
	}
	out := testOutputs(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := EvaluateCondition(tt.config, out)
			assertEvalError(t, err, tt.wantCode, tt.wantPath)
		})
	}
}
