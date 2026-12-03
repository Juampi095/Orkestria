package workflow

import (
	"encoding/json"
	"fmt"
	"math"
)

// Tipos de ValueExpression (spec §3.3).
const (
	ExpressionLiteral   = "literal"
	ExpressionReference = "reference"
	ExpressionOperation = "operation"
)

// Expression es el AST acotado para valores dinámicos. No hay eval ni
// templates: solo literales, referencias a salidas de nodos ancestros y un
// conjunto cerrado de operaciones. Usamos un único struct con todos los campos
// para decodificar estricto; validate verifica que cada tipo use solo los suyos.
type Expression struct {
	Kind   string          `json:"kind"`
	Value  json.RawMessage `json:"value,omitempty"`
	NodeID string          `json:"node_id,omitempty"`
	Path   string          `json:"path,omitempty"`
	Name   string          `json:"name,omitempty"`
	Args   []Expression    `json:"args,omitempty"`
}

type arity struct{ min, max int }

// operationArity define las operaciones permitidas en el MVP y cuántos
// argumentos acepta cada una. Cualquier otra operación se rechaza.
var operationArity = map[string]arity{
	"trim":      {1, 1},
	"lowercase": {1, 1},
	"uppercase": {1, 1},
	"to_string": {1, 1},
	"to_number": {1, 1},
	"concat":    {2, math.MaxInt},
}

// validate revisa la expresión y sus argumentos. depth arranca en 1 para la
// raíz; superar maxDepth corta el descenso para no recorrer un árbol abusivo.
func (e Expression) validate(path string, depth, maxDepth int, ps *problems) {
	if depth > maxDepth {
		ps.add(CodeExpressionTooDeep, path, "expression exceeds the maximum depth of %d", maxDepth)
		return
	}
	switch e.Kind {
	case ExpressionLiteral:
		if e.Value == nil {
			ps.add(CodeRequired, path+"/value", "literal requires a value")
		}
		if e.NodeID != "" || e.Path != "" || e.Name != "" || e.Args != nil {
			ps.add(CodeNotAllowed, path, "literal only accepts kind and value")
		}
	case ExpressionReference:
		if e.NodeID == "" {
			ps.add(CodeRequired, path+"/node_id", "reference requires a node_id")
		}
		if !validJSONPointer(e.Path) {
			ps.add(CodeInvalidValue, path+"/path", "path must be a JSON Pointer such as /body/email")
		}
		if e.Value != nil || e.Name != "" || e.Args != nil {
			ps.add(CodeNotAllowed, path, "reference only accepts kind, node_id and path")
		}
	case ExpressionOperation:
		if e.Value != nil || e.NodeID != "" || e.Path != "" {
			ps.add(CodeNotAllowed, path, "operation only accepts kind, name and args")
		}
		a, ok := operationArity[e.Name]
		if !ok {
			ps.add(CodeUnsupportedOperation, path+"/name", "unsupported operation %q", e.Name)
			return
		}
		if len(e.Args) < a.min || len(e.Args) > a.max {
			ps.add(CodeInvalidValue, path+"/args", "%s takes %s", e.Name, a)
		}
		for i, arg := range e.Args {
			arg.validate(fmt.Sprintf("%s/args/%d", path, i), depth+1, maxDepth, ps)
		}
	default:
		ps.add(CodeInvalidValue, path+"/kind", "kind must be literal, reference or operation")
	}
}

// String describe la aridad para los mensajes de error. Solo contempla las
// formas que usa operationArity: fija o con mínimo y sin máximo.
func (a arity) String() string {
	if a.min == a.max {
		return fmt.Sprintf("exactly %d argument(s)", a.min)
	}
	return fmt.Sprintf("at least %d arguments", a.min)
}

// collectReferences agrega a out todas las referencias de la expresión, con el
// path de cada una para poder reportar problemas de ancestría.
func (e Expression) collectReferences(path string, out *[]locatedExpression) {
	switch e.Kind {
	case ExpressionReference:
		*out = append(*out, locatedExpression{path: path, expr: e})
	case ExpressionOperation:
		for i, arg := range e.Args {
			arg.collectReferences(fmt.Sprintf("%s/args/%d", path, i), out)
		}
	}
}

// locatedExpression es una expresión junto a su ubicación (JSON Pointer).
type locatedExpression struct {
	path string
	expr Expression
}

// validJSONPointer valida la sintaxis RFC 6901: vacío (documento entero) o
// segmentos que empiezan con '/', con '~' solo como escape de '~0' o '~1'.
func validJSONPointer(p string) bool {
	if p == "" {
		return true
	}
	if p[0] != '/' {
		return false
	}
	for i := 0; i < len(p); i++ {
		if p[i] != '~' {
			continue
		}
		if i+1 >= len(p) || (p[i+1] != '0' && p[i+1] != '1') {
			return false
		}
		i++
	}
	return true
}
