package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// MaxAIInputBytes acota el texto que un nodo de IA manda al modelo: limita el
// costo de cada llamada y el espacio para prompt injection.
const MaxAIInputBytes = 32 << 10

// maxRationaleLength acota la explicación del modelo. Es informativa, así que
// una más larga se corta en vez de fallar el nodo.
const maxRationaleLength = 1000

// Códigos de error al resolver la entrada de un nodo de IA.
const (
	EvalCodeEmptyInput    = "empty_input"
	EvalCodeInputTooLarge = "input_too_large"
)

// ClassifyTask es un ai.classify con su entrada resuelta.
type ClassifyTask struct {
	Input       string
	Categories  []string
	Instruction string
}

// ExtractTask es un ai.extract con su entrada resuelta.
type ExtractTask struct {
	Input  string
	Fields []ExtractField
}

// Classification es la salida de ai.classify (spec §4.7).
type Classification struct {
	Category   string  `json:"category"`
	Confidence float64 `json:"confidence"`
	Rationale  string  `json:"rationale"`
}

// Extraction es la salida de ai.extract (spec §4.8). Data tiene siempre todos
// los campos configurados, con null en los que el modelo no encontró;
// MissingFields nombra los obligatorios que faltan.
type Extraction struct {
	Data          map[string]any `json:"data"`
	MissingFields []string       `json:"missing_fields"`
}

// EvaluateClassify resuelve la config de un ai.classify con las salidas de los
// nodos anteriores.
func EvaluateClassify(config json.RawMessage, out Outputs) (ClassifyTask, error) {
	var c classifyConfig
	if err := decodeNodeConfig(config, &c); err != nil {
		return ClassifyTask{}, err
	}
	input, err := aiInput(c.Input, out)
	if err != nil {
		return ClassifyTask{}, err
	}
	return ClassifyTask{Input: input, Categories: c.Categories, Instruction: c.Instruction}, nil
}

// EvaluateExtract resuelve la config de un ai.extract con las salidas de los
// nodos anteriores.
func EvaluateExtract(config json.RawMessage, out Outputs) (ExtractTask, error) {
	var c extractConfig
	if err := decodeNodeConfig(config, &c); err != nil {
		return ExtractTask{}, err
	}
	input, err := aiInput(c.Input, out)
	if err != nil {
		return ExtractTask{}, err
	}
	return ExtractTask{Input: input, Fields: c.Fields}, nil
}

// aiInput resuelve la entrada como texto: un string va tal cual y cualquier
// otro valor, como JSON. Sin contenido (null o solo espacios) falla: el modelo
// respondería igual, inventando.
func aiInput(input *Expression, out Outputs) (string, error) {
	if input == nil {
		return "", evalError(EvalCodeInvalidConfig, "/input", "input is required")
	}
	v, err := input.Evaluate("/input", out)
	if err != nil {
		return "", err
	}
	text, isText := v.(string)
	if v == nil || isText && strings.TrimSpace(text) == "" {
		return "", evalError(EvalCodeEmptyInput, "/input", "the input is empty: there is nothing to send to the model")
	}
	if !isText {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false) // "<" le sirve más al modelo que "\u003c"
		if err := enc.Encode(v); err != nil {
			return "", fmt.Errorf("encode AI input: %w", err)
		}
		text = strings.TrimSuffix(buf.String(), "\n")
	}
	if len(text) > MaxAIInputBytes {
		return "", evalError(EvalCodeInputTooLarge, "/input",
			"the input is %d bytes; the maximum is %d", len(text), MaxAIInputBytes)
	}
	return text, nil
}

// ParseResult valida la respuesta cruda del modelo. Es entrada no confiable:
// la categoría tiene que ser una de las configuradas y la confianza estar en
// [0, 1]. Los mensajes de error no citan la respuesta.
func (t ClassifyTask) ParseResult(raw []byte) (Classification, error) {
	result, err := decodeAIObject(raw)
	if err != nil {
		return Classification{}, err
	}
	category, ok := result["category"].(string)
	if !ok {
		return Classification{}, errors.New("category must be a string")
	}
	if !slices.Contains(t.Categories, category) {
		return Classification{}, errors.New("category is not one of the configured categories")
	}
	number, ok := result["confidence"].(json.Number)
	if !ok {
		return Classification{}, errors.New("confidence must be a number")
	}
	confidence, err := number.Float64()
	if err != nil || confidence < 0 || confidence > 1 {
		return Classification{}, errors.New("confidence must be between 0 and 1")
	}
	rationale, ok := result["rationale"].(string)
	if !ok {
		return Classification{}, errors.New("rationale must be a string")
	}
	if runes := []rune(rationale); len(runes) > maxRationaleLength {
		rationale = string(runes[:maxRationaleLength])
	}
	return Classification{Category: category, Confidence: confidence, Rationale: rationale}, nil
}

// ParseResult valida la respuesta cruda del modelo: un objeto con un valor por
// campo. Un campo ausente, null o en blanco es un dato que el modelo no
// encontró; uno de otro tipo invalida la respuesta. Las claves que no se
// pidieron se descartan.
func (t ExtractTask) ParseResult(raw []byte) (Extraction, error) {
	result, err := decodeAIObject(raw)
	if err != nil {
		return Extraction{}, err
	}
	x := Extraction{Data: make(map[string]any, len(t.Fields)), MissingFields: []string{}}
	for _, f := range t.Fields {
		v := result[f.Name]
		if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
			v = nil
		}
		if v != nil && !f.accepts(v) {
			return Extraction{}, fmt.Errorf("field %q must be a %s", f.Name, f.Type)
		}
		if v == nil && f.Required {
			x.MissingFields = append(x.MissingFields, f.Name)
		}
		x.Data[f.Name] = v
	}
	return x, nil
}

func (f ExtractField) accepts(v any) bool {
	switch f.Type {
	case ExtractString:
		_, ok := v.(string)
		return ok
	case ExtractNumber:
		_, ok := v.(json.Number)
		return ok
	case ExtractBoolean:
		_, ok := v.(bool)
		return ok
	default:
		return false
	}
}

// decodeAIObject decodifica una respuesta del modelo, que se va a guardar en
// jsonb. Se decodifica a un mapa y no a un struct porque encoding/json
// aceptaría claves con otra capitalización.
func decodeAIObject(raw []byte) (map[string]any, error) {
	if !json.Valid(raw) {
		return nil, errors.New("the response is not valid JSON")
	}
	if problem := CheckStorableJSON(raw); problem != nil {
		return nil, fmt.Errorf("the response %s", problem.Reason)
	}
	v, err := DecodeValue(raw)
	if err != nil {
		return nil, errors.New("the response is not valid JSON")
	}
	object, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("the response must be a JSON object")
	}
	return object, nil
}
