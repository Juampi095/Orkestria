package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Outputs son las salidas, ya decodificadas con DecodeValue, de los nodos que
// terminaron bien en el camino actual de una ejecución, indexadas por id.
type Outputs map[string]any

// Códigos estables de los errores de evaluación. Quedan en el historial de la
// ejecución para que el usuario sepa qué corregir.
const (
	EvalCodeReferenceUnavailable = "reference_unavailable"
	EvalCodeTypeMismatch         = "type_mismatch"
	EvalCodeInvalidNumber        = "invalid_number"
	EvalCodeInvalidConfig        = "invalid_config"
)

// EvaluationError describe por qué no se pudo evaluar la config de un nodo.
// Path es un JSON Pointer dentro de la config. Es siempre un error permanente:
// la misma config con las mismas entradas vuelve a fallar igual.
type EvaluationError struct {
	Code    string
	Path    string
	Message string
}

func (e *EvaluationError) Error() string {
	if e.Path == "" {
		return e.Message
	}
	return e.Path + ": " + e.Message
}

func evalError(code, path, format string, args ...any) *EvaluationError {
	return &EvaluationError{Code: code, Path: path, Message: fmt.Sprintf(format, args...)}
}

// DecodeValue decodifica un valor JSON conservando los números como
// json.Number: así un id numérico grande no pierde precisión al pasar por float64.
func DecodeValue(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("decode value: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("decode value: unexpected data after the JSON value")
	}
	return v, nil
}

// Evaluate resuelve la expresión contra las salidas disponibles. path es su
// ubicación dentro de la config, para los mensajes de error. Una referencia a
// un path que no existe vale null (los campos opcionales no rompen la
// ejecución); una referencia a un nodo sin salida en este camino es un error.
func (e Expression) Evaluate(path string, out Outputs) (any, error) {
	switch e.Kind {
	case ExpressionLiteral:
		v, err := DecodeValue(e.Value)
		if err != nil {
			return nil, evalError(EvalCodeInvalidConfig, path+"/value", "literal value is not valid JSON")
		}
		return v, nil
	case ExpressionReference:
		doc, ok := out[e.NodeID]
		if !ok {
			return nil, evalError(EvalCodeReferenceUnavailable, path+"/node_id",
				"node %q has no output on this execution path", e.NodeID)
		}
		return resolvePointer(doc, e.Path), nil
	case ExpressionOperation:
		args := make([]any, len(e.Args))
		for i, arg := range e.Args {
			v, err := arg.Evaluate(fmt.Sprintf("%s/args/%d", path, i), out)
			if err != nil {
				return nil, err
			}
			args[i] = v
		}
		return applyOperation(path, e.Name, args)
	default:
		return nil, evalError(EvalCodeInvalidConfig, path+"/kind", "unknown expression kind %q", e.Kind)
	}
}

// resolvePointer sigue un JSON Pointer (RFC 6901) ya validado. Devuelve nil si
// algún segmento no existe, igual que si el valor fuera null.
func resolvePointer(doc any, pointer string) any {
	if pointer == "" {
		return doc
	}
	cur := doc
	for _, token := range strings.Split(pointer[1:], "/") {
		token = strings.ReplaceAll(strings.ReplaceAll(token, "~1", "/"), "~0", "~")
		switch v := cur.(type) {
		case map[string]any:
			cur = v[token]
		case []any:
			i, ok := arrayIndex(token)
			if !ok || i >= len(v) {
				return nil
			}
			cur = v[i]
		default:
			return nil
		}
	}
	return cur
}

// arrayIndex acepta solo índices decimales sin ceros a la izquierda (RFC 6901).
func arrayIndex(token string) (int, bool) {
	if token == "" || (len(token) > 1 && token[0] == '0') {
		return 0, false
	}
	for _, r := range token {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	i, err := strconv.Atoi(token)
	return i, err == nil
}

func applyOperation(path, name string, args []any) (any, error) {
	switch name {
	case "trim", "lowercase", "uppercase":
		return applyStringOperation(path, name, args[0])
	case "to_string":
		if args[0] == nil {
			return nil, nil
		}
		return scalarString(path+"/args/0", name, args[0])
	case "to_number":
		return toNumber(path, args[0])
	case "concat":
		var b strings.Builder
		for i, arg := range args {
			if arg == nil {
				continue // un campo opcional ausente no corta el texto
			}
			s, err := scalarString(fmt.Sprintf("%s/args/%d", path, i), name, arg)
			if err != nil {
				return nil, err
			}
			b.WriteString(s)
		}
		return b.String(), nil
	default:
		return nil, evalError(EvalCodeInvalidConfig, path+"/name", "unsupported operation %q", name)
	}
}

// applyStringOperation aplica trim/lowercase/uppercase. null pasa como null
// para que un campo opcional ausente no falle; otro tipo es un error.
func applyStringOperation(path, name string, arg any) (any, error) {
	if arg == nil {
		return nil, nil
	}
	s, ok := arg.(string)
	if !ok {
		return nil, evalError(EvalCodeTypeMismatch, path+"/args/0", "%s requires a string, got %s", name, jsonType(arg))
	}
	switch name {
	case "trim":
		return strings.TrimSpace(s), nil
	case "lowercase":
		return strings.ToLower(s), nil
	default:
		return strings.ToUpper(s), nil
	}
}

// scalarString convierte un string, número o booleano a texto. Objetos y
// arrays no se convierten: no hay una representación textual obvia.
func scalarString(path, op string, v any) (string, error) {
	switch x := v.(type) {
	case string:
		return x, nil
	case json.Number:
		return x.String(), nil
	case bool:
		return strconv.FormatBool(x), nil
	default:
		return "", evalError(EvalCodeTypeMismatch, path, "%s cannot convert %s to text", op, jsonType(v))
	}
}

// jsonNumberPattern es la gramática de número de JSON (RFC 8259). Se usa en
// lugar de strconv.ParseFloat porque este acepta además hex, "Inf" y "NaN".
var jsonNumberPattern = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

// Rango de los números que soporta Orkestria: los que produce to_number y
// los que acepta un payload de ejecución. Todo se guarda en
// jsonb, que almacena los números como numeric de PostgreSQL (hasta 131072
// dígitos enteros y 16383 decimales): un número válido para JSON como 1e200000
// no entra y haría fallar el guardado. Estos límites quedan muy por dentro de
// ese rango y cubren cualquier valor de negocio razonable.
const maxNumberText = 100

// maxExponent acota el exponente escrito. Hace falta además del rango de
// magnitud por el cero: no tiene magnitud, pero numeric guarda la escala que
// implica su exponente (0e-16383 son 16385 caracteres al leerlo y 0e-20000 ya
// no entra). Ningún número dentro del rango necesita un exponente mayor: la
// magnitud aporta hasta 1000 y los dígitos de la mantisa, menos de 100.
const maxExponent = 1100

var (
	minNumberMagnitude = mustParseNumber("1e-1000")
	maxNumberMagnitude = mustParseNumber("1e1000")
)

func mustParseNumber(s string) *big.Float {
	f, _, err := big.ParseFloat(s, 10, numberPrecision, big.ToNearestEven)
	if err != nil {
		panic(err)
	}
	return f
}

// SupportedNumber indica si un número ya validado con la gramática JSON entra
// en el rango soportado: hasta 100 caracteres, exponente de -1100 a 1100 y
// cero o una magnitud desde 1e-1000 hasta menos de 1e1000.
func SupportedNumber(s string) bool {
	if len(s) > maxNumberText {
		return false
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		exp, err := strconv.Atoi(s[i+1:])
		if err != nil || exp < -maxExponent || exp > maxExponent {
			return false
		}
	}
	f, _, err := big.ParseFloat(s, 10, numberPrecision, big.ToNearestEven)
	if err != nil || f.IsInf() {
		return false
	}
	if f.Sign() == 0 {
		return true
	}
	magnitude := new(big.Float).Abs(f)
	return magnitude.Cmp(minNumberMagnitude) >= 0 && magnitude.Cmp(maxNumberMagnitude) < 0
}

func toNumber(path string, v any) (any, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case json.Number:
		return x, nil
	case string:
		s := strings.TrimSpace(x)
		if !jsonNumberPattern.MatchString(s) {
			return nil, evalError(EvalCodeInvalidNumber, path+"/args/0", "to_number cannot parse %q as a number", truncate(x))
		}
		if !SupportedNumber(s) {
			return nil, evalError(EvalCodeInvalidNumber, path+"/args/0", "to_number: %q is out of the supported range", truncate(x))
		}
		return json.Number(s), nil
	default:
		return nil, evalError(EvalCodeTypeMismatch, path+"/args/0", "to_number requires a string or number, got %s", jsonType(v))
	}
}

// EvaluateTransform calcula la salida de un nodo data.transform: un objeto
// con cada campo configurado.
func EvaluateTransform(config json.RawMessage, out Outputs) (map[string]any, error) {
	var c transformConfig
	if err := decodeNodeConfig(config, &c); err != nil {
		return nil, err
	}
	result := make(map[string]any, len(c.Fields))
	for _, name := range slices.Sorted(maps.Keys(c.Fields)) {
		v, err := c.Fields[name].Evaluate("/fields/"+escapePointerToken(name), out)
		if err != nil {
			return nil, err
		}
		result[name] = v
	}
	return result, nil
}

// ConditionResult es el resultado de un nodo logic.condition. Operands guarda
// los valores ya resueltos de left y, si el operador lo usa, right: quedan en
// el historial para ver por qué se eligió una rama.
type ConditionResult struct {
	Matched  bool
	Operands map[string]any
}

// EvaluateCondition decide la rama de un nodo logic.condition. No convierte
// tipos: equals compara valores JSON estrictamente (tipos distintos no son
// iguales) y los operadores de orden solo aceptan números.
func EvaluateCondition(config json.RawMessage, out Outputs) (ConditionResult, error) {
	var c conditionConfig
	if err := decodeNodeConfig(config, &c); err != nil {
		return ConditionResult{}, err
	}
	if c.Left == nil {
		return ConditionResult{}, evalError(EvalCodeInvalidConfig, "/left", "left is required")
	}
	left, err := c.Left.Evaluate("/left", out)
	if err != nil {
		return ConditionResult{}, err
	}
	operands := map[string]any{"left": left}
	switch c.Operator {
	case "exists":
		return ConditionResult{Matched: left != nil, Operands: operands}, nil
	case "not_exists":
		return ConditionResult{Matched: left == nil, Operands: operands}, nil
	}

	if c.Right == nil {
		return ConditionResult{}, evalError(EvalCodeInvalidConfig, "/right", "right is required for operator %s", c.Operator)
	}
	right, err := c.Right.Evaluate("/right", out)
	if err != nil {
		return ConditionResult{}, err
	}
	operands["right"] = right
	matched, err := compareOperands(c.Operator, left, right)
	if err != nil {
		return ConditionResult{}, err
	}
	return ConditionResult{Matched: matched, Operands: operands}, nil
}

// compareOperands aplica un operador binario a los dos operandos resueltos.
func compareOperands(operator string, left, right any) (bool, error) {
	switch operator {
	case "equals":
		return jsonEqual(left, right), nil
	case "not_equals":
		return !jsonEqual(left, right), nil
	case "contains":
		return contains(left, right)
	case "greater_than", "greater_or_equal", "less_than", "less_or_equal":
		cmp, err := compareNumbers(operator, left, right)
		if err != nil {
			return false, err
		}
		switch operator {
		case "greater_than":
			return cmp > 0, nil
		case "greater_or_equal":
			return cmp >= 0, nil
		case "less_than":
			return cmp < 0, nil
		default:
			return cmp <= 0, nil
		}
	default:
		return false, evalError(EvalCodeInvalidConfig, "/operator", "unknown operator %q", operator)
	}
}

// decodeNodeConfig decodifica una config que ya pasó la validación al publicar.
// Si falla, la versión publicada es inconsistente: se reporta sin reintentar.
func decodeNodeConfig(config json.RawMessage, v any) error {
	if ps := decodeConfig(config, v); len(ps) > 0 {
		return evalError(EvalCodeInvalidConfig, ps[0].Path, "%s", ps[0].Message)
	}
	return nil
}

func contains(left, right any) (bool, error) {
	switch l := left.(type) {
	case string:
		r, ok := right.(string)
		if !ok {
			return false, evalError(EvalCodeTypeMismatch, "/right",
				"contains on a string requires a string, got %s", jsonType(right))
		}
		return strings.Contains(l, r), nil
	case []any:
		return slices.ContainsFunc(l, func(item any) bool { return jsonEqual(item, right) }), nil
	default:
		return false, evalError(EvalCodeTypeMismatch, "/left",
			"contains requires a string or an array, got %s", jsonType(left))
	}
}

func compareNumbers(op string, left, right any) (int, error) {
	l, err := numberValue("/left", op, left)
	if err != nil {
		return 0, err
	}
	r, err := numberValue("/right", op, right)
	if err != nil {
		return 0, err
	}
	return l.Cmp(r), nil
}

// numberPrecision son los bits de mantisa para comparar números: unos 115
// dígitos decimales. Un número soportado tiene menos de 100 dígitos
// (maxNumberText, ~330 bits), así que la comparación es exacta: dos ids
// enteros grandes que difieren en el último dígito nunca son iguales.
const numberPrecision = 384

func numberValue(path, op string, v any) (*big.Float, error) {
	n, ok := v.(json.Number)
	if !ok {
		return nil, evalError(EvalCodeTypeMismatch, path, "%s requires numbers, got %s", op, jsonType(v))
	}
	f, _, err := big.ParseFloat(n.String(), 10, numberPrecision, big.ToNearestEven)
	if err != nil || f.IsInf() {
		return nil, evalError(EvalCodeInvalidNumber, path, "%s: number %s is out of range", op, truncate(n.String()))
	}
	return f, nil
}

// jsonEqual compara dos valores JSON en profundidad. Los números se comparan
// por valor (1 y 1.0 son iguales); no hay conversión entre tipos.
func jsonEqual(a, b any) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case string, bool:
		return a == b
	case json.Number:
		y, ok := b.(json.Number)
		if !ok {
			return false
		}
		xf, _, errX := big.ParseFloat(x.String(), 10, numberPrecision, big.ToNearestEven)
		yf, _, errY := big.ParseFloat(y.String(), 10, numberPrecision, big.ToNearestEven)
		if errX != nil || errY != nil {
			return x == y
		}
		return xf.Cmp(yf) == 0
	case []any:
		y, ok := b.([]any)
		return ok && slices.EqualFunc(x, y, jsonEqual)
	case map[string]any:
		y, ok := b.(map[string]any)
		return ok && maps.EqualFunc(x, y, jsonEqual)
	default:
		return false
	}
}

// jsonType nombra el tipo JSON de un valor decodificado, para los mensajes.
func jsonType(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case json.Number:
		return "number"
	case bool:
		return "boolean"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return "unknown"
	}
}

// maxQuotedValue acota cuánto de un valor del usuario se copia a un mensaje
// de error, que queda guardado en el historial.
const maxQuotedValue = 64

func truncate(s string) string {
	if len(s) <= maxQuotedValue {
		return s
	}
	cut := maxQuotedValue
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
