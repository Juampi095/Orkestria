package workflow

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"
)

// NodeType identifica un tipo de nodo soportado (spec §4).
type NodeType string

const (
	NodeTriggerManual  NodeType = "trigger.manual"
	NodeTriggerWebhook NodeType = "trigger.webhook"
	NodeActionHTTP     NodeType = "action.http"
	NodeDataTransform  NodeType = "data.transform"
	NodeLogicCondition NodeType = "logic.condition"
	NodeAIClassify     NodeType = "ai.classify"
	NodeAIExtract      NodeType = "ai.extract"
)

// Port es un puerto de salida de un nodo.
type Port string

const (
	PortNext  Port = "next"
	PortTrue  Port = "true"
	PortFalse Port = "false"
)

// nodeSpec describe lo que el dominio sabe de un tipo de nodo: si es trigger,
// qué puertos expone y cómo se valida su config. De la ejecución, acá solo
// viven los nodos puros (data.transform y logic.condition, en evaluate.go); los
// que dependen de servicios externos se ejecutan con adaptadores fuera del dominio.
type nodeSpec struct {
	trigger bool
	ports   []Port
	// parseConfig valida la config y devuelve sus expresiones, para que el
	// validador del grafo chequee la ancestría de las referencias. Los paths de
	// los problemas son relativos a la config.
	parseConfig func(raw json.RawMessage, l Limits) ([]locatedExpression, problems)
}

// nodeSpecs es el registry de tipos: la única fuente de verdad sobre qué
// tipos existen. Es un conjunto cerrado; no hay plugins en el MVP.
var nodeSpecs = map[NodeType]nodeSpec{
	NodeTriggerManual:  {trigger: true, ports: []Port{PortNext}, parseConfig: parseEmptyConfig},
	NodeTriggerWebhook: {trigger: true, ports: []Port{PortNext}, parseConfig: parseEmptyConfig},
	NodeActionHTTP:     {ports: []Port{PortNext}, parseConfig: parseHTTPConfig},
	NodeDataTransform:  {ports: []Port{PortNext}, parseConfig: parseTransformConfig},
	NodeLogicCondition: {ports: []Port{PortTrue, PortFalse}, parseConfig: parseConditionConfig},
	NodeAIClassify:     {ports: []Port{PortNext}, parseConfig: parseClassifyConfig},
	NodeAIExtract:      {ports: []Port{PortNext}, parseConfig: parseExtractConfig},
}

// decodeConfig decodifica estricto y traduce el error a un problema en la raíz de la config.
func decodeConfig(raw json.RawMessage, v any) problems {
	var ps problems
	if err := decodeStrict(raw, v); err != nil {
		ps.add(CodeInvalidConfig, "", "invalid config: %v", err)
	}
	return ps
}

// validateExpressions valida cada expresión ubicada y agrega sus problemas.
func validateExpressions(exprs []locatedExpression, l Limits, ps *problems) {
	for _, le := range exprs {
		le.expr.validate(le.path, 1, l.MaxExpressionDepth, ps)
	}
}

// --- trigger.manual / trigger.webhook ---

// Los triggers no tienen config: el endpoint y el secreto del webhook viven
// fuera del grafo inmutable (spec §4.3).
func parseEmptyConfig(raw json.RawMessage, _ Limits) ([]locatedExpression, problems) {
	var c struct{}
	return nil, decodeConfig(raw, &c)
}

// --- action.http ---

const maxHTTPTimeoutMS = 15000 // máximo duro de la spec §4.4; no es configurable.
const maxHTTPRetryAttempts = 3 // spec §4.9: el override no puede superar 3 intentos.

var httpMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE"}

// credentialMarkers reconoce nombres de headers y de parámetros de la URL que
// suelen llevar credenciales. Las credenciales llegan por connection_id y se
// guardan cifradas, nunca en el grafo (spec §4.1): sin connections todavía
// (Milestone 3.5), un usuario las pondría en un header como X-Auth-Token o en
// ?api_key=, y quedarían en texto plano en la versión y en el historial. Una
// lista así nunca es completa; cubre los nombres habituales.
var credentialMarkers = []string{
	"auth", "token", "secret", "password", "passwd", "credential", "signature",
	"session", "cookie", "apikey", "api-key", "api_key", "access-key", "access_key",
	"private-key", "private_key",
}

// credentialQueryParams son nombres de parámetro que, sin contener un
// marcador, se usan para credenciales (?key= de muchas APIs, ?sig=).
var credentialQueryParams = map[string]bool{"key": true, "sig": true}

func looksLikeCredential(name string) bool {
	lower := strings.ToLower(name)
	return slices.ContainsFunc(credentialMarkers, func(m string) bool { return strings.Contains(lower, m) })
}

// reservedHeaders los pone Orkestria o el transporte HTTP: aceptarlos de la
// config permitiría romper el request (Content-Length, Host) o la semántica
// del nodo (Idempotency-Key es el id del intento; con Accept-Encoding el
// cliente no descomprimiría y el límite de 1 MiB mediría bytes comprimidos).
var reservedHeaders = map[string]bool{
	"host": true, "content-length": true, "transfer-encoding": true, "connection": true,
	"keep-alive": true, "te": true, "trailer": true, "upgrade": true, "expect": true,
	"accept-encoding": true, "idempotency-key": true,
}

func reservedHeader(name string) bool {
	lower := strings.ToLower(name)
	return reservedHeaders[lower] || strings.HasPrefix(lower, "proxy-")
}

type httpConfig struct {
	Method       string                `json:"method"`
	URL          string                `json:"url"`
	Headers      map[string]Expression `json:"headers"`
	Body         *Expression           `json:"body"`
	ConnectionID *string               `json:"connection_id"`
	TimeoutMS    *int                  `json:"timeout_ms"`
	RetryPolicy  *httpRetryPolicy      `json:"retry_policy"`
}

type httpRetryPolicy struct {
	MaxAttempts int `json:"max_attempts"`
}

func parseHTTPConfig(raw json.RawMessage, l Limits) ([]locatedExpression, problems) {
	var c httpConfig
	if ps := decodeConfig(raw, &c); len(ps) > 0 {
		return nil, ps
	}

	var ps problems
	if !slices.Contains(httpMethods, c.Method) {
		ps.add(CodeInvalidValue, "/method", "method must be one of %s", strings.Join(httpMethods, ", "))
	}
	validateStaticURL(c.URL, &ps)

	var exprs []locatedExpression
	// Los nombres de header no distinguen mayúsculas: "X-Trace" y "x-trace"
	// son el mismo header y cuál se mandaría dependería del orden de un map.
	seen := make(map[string]string, len(c.Headers))
	// Ordenamos los nombres para que los problemas salgan en orden determinista.
	for _, name := range slices.Sorted(maps.Keys(c.Headers)) {
		path := "/headers/" + escapePointerToken(name)
		lower := strings.ToLower(name)
		first, repeated := seen[lower]
		seen[lower] = name
		switch {
		case !validHeaderName(name):
			ps.add(CodeInvalidValue, path, "invalid header name %q", name)
		case repeated:
			ps.add(CodeInvalidValue, path, "header %q repeats %q: header names are case-insensitive", name, first)
		case looksLikeCredential(name):
			ps.add(CodeSensitiveHeader, path, "header %q looks like it carries credentials, which must not be stored in a workflow", name)
		case reservedHeader(name):
			ps.add(CodeNotAllowed, path, "header %q is set by Orkestria and cannot be configured", name)
		}
		exprs = append(exprs, locatedExpression{path: path, expr: c.Headers[name]})
	}
	if c.Body != nil {
		// El body de un GET no tiene significado en HTTP (RFC 9110 §9.3.1) y
		// hay proxies que lo descartan: el servidor recibiría otra cosa que la
		// diseñada. En DELETE se acepta porque hay APIs que lo piden.
		if c.Method == "GET" {
			ps.add(CodeNotAllowed, "/body", "a GET request cannot have a body; use POST if the service expects one")
		}
		exprs = append(exprs, locatedExpression{path: "/body", expr: *c.Body})
	}
	// Las connections llegan en el Milestone 3.5: hasta entonces se rechaza al
	// publicar, no al ejecutar, para que el error aparezca al guardar el diseño.
	if c.ConnectionID != nil {
		ps.add(CodeNotAllowed, "/connection_id", "connections are not available yet")
	}
	if c.TimeoutMS != nil && (*c.TimeoutMS < 1 || *c.TimeoutMS > maxHTTPTimeoutMS) {
		ps.add(CodeInvalidValue, "/timeout_ms", "timeout_ms must be between 1 and %d", maxHTTPTimeoutMS)
	}
	if c.RetryPolicy != nil && (c.RetryPolicy.MaxAttempts < 1 || c.RetryPolicy.MaxAttempts > maxHTTPRetryAttempts) {
		ps.add(CodeInvalidValue, "/retry_policy/max_attempts", "max_attempts must be between 1 and %d", maxHTTPRetryAttempts)
	}
	validateExpressions(exprs, l, &ps)
	return exprs, ps
}

// validateStaticURL solo valida la forma. La protección SSRF (IPs privadas,
// DNS rebinding) es responsabilidad del adaptador de egress en runtime (ADR-010).
func validateStaticURL(raw string, ps *problems) {
	u, err := url.Parse(raw)
	// No incluimos err en el mensaje: repite la URL, que podría traer credenciales.
	if raw == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		ps.add(CodeInvalidValue, "/url", "url must be an absolute http or https URL")
		return
	}
	if u.User != nil {
		ps.add(CodeCredentialsInURL, "/url", "url must not embed credentials")
	}
	for _, name := range queryParamNames(u.RawQuery) {
		if looksLikeCredential(name) || credentialQueryParams[strings.ToLower(name)] {
			ps.add(CodeCredentialsInURL, "/url", "query parameter %q looks like a credential, which must not be stored in a workflow", name)
		}
	}
}

// queryParamNames devuelve los nombres de parámetro del query, ordenados y
// sin repetir. Separa también por ";": url.ParseQuery descarta en silencio
// los pares que lo contienen, pero hay servidores que lo usan de separador y
// leerían ?x=1;api_key=... como una credencial. La URL se manda tal cual, así
// que un nombre mal escapado se revisa como está escrito.
func queryParamNames(rawQuery string) []string {
	names := map[string]bool{}
	for pair := range strings.FieldsFuncSeq(rawQuery, func(r rune) bool { return r == '&' || r == ';' }) {
		name, _, _ := strings.Cut(pair, "=")
		if unescaped, err := url.QueryUnescape(name); err == nil {
			name = unescaped
		}
		names[name] = true
	}
	return slices.Sorted(maps.Keys(names))
}

// validHeaderName aplica la gramática de token de RFC 9110 §5.6.2.
func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !isAlnum && !strings.ContainsRune("!#$%&'*+-.^_`|~", r) {
			return false
		}
	}
	return true
}

// --- data.transform ---

type transformConfig struct {
	Fields map[string]Expression `json:"fields"`
}

func parseTransformConfig(raw json.RawMessage, l Limits) ([]locatedExpression, problems) {
	var c transformConfig
	if ps := decodeConfig(raw, &c); len(ps) > 0 {
		return nil, ps
	}

	var ps problems
	if len(c.Fields) == 0 {
		ps.add(CodeRequired, "/fields", "at least one field is required")
	}
	var exprs []locatedExpression
	for _, name := range slices.Sorted(maps.Keys(c.Fields)) {
		path := "/fields/" + escapePointerToken(name)
		if strings.TrimSpace(name) == "" {
			ps.add(CodeInvalidValue, path, "field name must not be empty")
		}
		exprs = append(exprs, locatedExpression{path: path, expr: c.Fields[name]})
	}
	validateExpressions(exprs, l, &ps)
	return exprs, ps
}

// --- logic.condition ---

// conditionOperators indica, por operador, si requiere el operando right.
var conditionOperators = map[string]bool{
	"equals":           true,
	"not_equals":       true,
	"contains":         true,
	"greater_than":     true,
	"greater_or_equal": true,
	"less_than":        true,
	"less_or_equal":    true,
	"exists":           false,
	"not_exists":       false,
}

type conditionConfig struct {
	Left     *Expression `json:"left"`
	Operator string      `json:"operator"`
	Right    *Expression `json:"right"`
}

func parseConditionConfig(raw json.RawMessage, l Limits) ([]locatedExpression, problems) {
	var c conditionConfig
	if ps := decodeConfig(raw, &c); len(ps) > 0 {
		return nil, ps
	}

	var ps problems
	var exprs []locatedExpression
	if c.Left == nil {
		ps.add(CodeRequired, "/left", "left is required")
	} else {
		exprs = append(exprs, locatedExpression{path: "/left", expr: *c.Left})
	}

	needsRight, known := conditionOperators[c.Operator]
	switch {
	case !known:
		ps.add(CodeInvalidValue, "/operator", "unknown operator %q", c.Operator)
	case needsRight && c.Right == nil:
		ps.add(CodeRequired, "/right", "right is required for operator %s", c.Operator)
	case !needsRight && c.Right != nil:
		ps.add(CodeNotAllowed, "/right", "right must be omitted for operator %s", c.Operator)
	}
	if c.Right != nil {
		exprs = append(exprs, locatedExpression{path: "/right", expr: *c.Right})
	}
	validateExpressions(exprs, l, &ps)
	return exprs, ps
}

// --- ai.classify ---

const (
	minClassifyCategories = 2
	maxCategoryLength     = 100
)

// maxInstructionLength acota la instrucción opcional ("short" en la spec
// §4.7); limita el costo del prompt y el espacio para prompt injection.
const maxInstructionLength = 500

type classifyConfig struct {
	Input       *Expression `json:"input"`
	Categories  []string    `json:"categories"`
	Instruction string      `json:"instruction"`
}

func parseClassifyConfig(raw json.RawMessage, l Limits) ([]locatedExpression, problems) {
	var c classifyConfig
	if ps := decodeConfig(raw, &c); len(ps) > 0 {
		return nil, ps
	}

	var ps problems
	exprs := requiredInput(c.Input, &ps)
	if n := len(c.Categories); n < minClassifyCategories || n > l.MaxClassifyCategories {
		ps.add(CodeInvalidValue, "/categories", "between %d and %d categories are required, got %d",
			minClassifyCategories, l.MaxClassifyCategories, n)
	}
	seen := make(map[string]bool, len(c.Categories))
	for i, cat := range c.Categories {
		path := fmt.Sprintf("/categories/%d", i)
		switch {
		case strings.TrimSpace(cat) == "":
			ps.add(CodeRequired, path, "category must not be empty")
		case utf8.RuneCountInString(cat) > maxCategoryLength:
			ps.add(CodeTooLong, path, "category must be at most %d characters", maxCategoryLength)
		case seen[cat]:
			ps.add(CodeDuplicateValue, path, "category %q is repeated", cat)
		}
		seen[cat] = true
	}
	if utf8.RuneCountInString(c.Instruction) > maxInstructionLength {
		ps.add(CodeTooLong, "/instruction", "instruction must be at most %d characters", maxInstructionLength)
	}
	validateExpressions(exprs, l, &ps)
	return exprs, ps
}

// --- ai.extract ---

// Tipos de dato que puede pedir un campo de ai.extract.
const (
	ExtractString  = "string"
	ExtractNumber  = "number"
	ExtractBoolean = "boolean"
)

var extractFieldTypes = []string{ExtractString, ExtractNumber, ExtractBoolean}

// Límites de ai.extract: igual que la instrucción de classify, todo esto
// termina en el prompt, así que se acota por costo y superficie de injection.
const (
	maxExtractFields            = 20
	maxExtractFieldNameLength   = 64
	maxExtractDescriptionLength = 500
)

// ExtractField es un dato que ai.extract le pide al modelo.
type ExtractField struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

type extractConfig struct {
	Input  *Expression    `json:"input"`
	Fields []ExtractField `json:"fields"`
}

func parseExtractConfig(raw json.RawMessage, l Limits) ([]locatedExpression, problems) {
	var c extractConfig
	if ps := decodeConfig(raw, &c); len(ps) > 0 {
		return nil, ps
	}

	var ps problems
	exprs := requiredInput(c.Input, &ps)
	switch n := len(c.Fields); {
	case n == 0:
		ps.add(CodeRequired, "/fields", "at least one field is required")
	case n > maxExtractFields:
		// Cortamos acá para no reportar cientos de problemas por campo.
		ps.add(CodeInvalidValue, "/fields", "at most %d fields are allowed, got %d", maxExtractFields, n)
		return nil, ps
	}
	seen := make(map[string]bool, len(c.Fields))
	for i, f := range c.Fields {
		path := fmt.Sprintf("/fields/%d", i)
		switch {
		case strings.TrimSpace(f.Name) == "":
			ps.add(CodeRequired, path+"/name", "field name must not be empty")
		case utf8.RuneCountInString(f.Name) > maxExtractFieldNameLength:
			ps.add(CodeTooLong, path+"/name", "field name must be at most %d characters", maxExtractFieldNameLength)
		case seen[f.Name]:
			ps.add(CodeDuplicateValue, path+"/name", "field name %q is repeated", f.Name)
		}
		seen[f.Name] = true
		if !slices.Contains(extractFieldTypes, f.Type) {
			ps.add(CodeInvalidValue, path+"/type", "type must be one of %s", strings.Join(extractFieldTypes, ", "))
		}
		if utf8.RuneCountInString(f.Description) > maxExtractDescriptionLength {
			ps.add(CodeTooLong, path+"/description", "description must be at most %d characters", maxExtractDescriptionLength)
		}
	}
	validateExpressions(exprs, l, &ps)
	return exprs, ps
}

// requiredInput valida el campo input que comparten los nodos de IA.
func requiredInput(input *Expression, ps *problems) []locatedExpression {
	if input == nil {
		ps.add(CodeRequired, "/input", "input is required")
		return nil
	}
	return []locatedExpression{{path: "/input", expr: *input}}
}
