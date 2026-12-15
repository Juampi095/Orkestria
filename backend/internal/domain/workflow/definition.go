package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

// SchemaVersion es la única versión del envelope de definición soportada (spec §3.2).
const SchemaVersion = "1.0"

// maxElementIDLength acota los IDs de nodos y edges: aparecen en referencias,
// paths de error y logs, así que conviene que sean cortos y predecibles.
const maxElementIDLength = 64

// Limits son los límites configurables de una definición (spec §3.1 y §5.6).
type Limits struct {
	MaxNodes              int
	MaxEdges              int
	MaxExpressionDepth    int
	MaxClassifyCategories int
}

// DefaultLimits devuelve los límites del MVP definidos en la spec.
func DefaultLimits() Limits {
	return Limits{
		MaxNodes:              25,
		MaxEdges:              30,
		MaxExpressionDepth:    5,
		MaxClassifyCategories: 10,
	}
}

// Definition es el grafo de un workflow tal como se guarda en una versión.
type Definition struct {
	SchemaVersion string `json:"schema_version"`
	Nodes         []Node `json:"nodes"`
	Edges         []Edge `json:"edges"`
}

// Node es un paso tipado del grafo. Config se conserva como JSON crudo: su
// forma depende del tipo y se valida contra el registry al publicar.
type Node struct {
	ID       string          `json:"id"`
	Type     NodeType        `json:"type"`
	Config   json.RawMessage `json:"config"`
	Position Position        `json:"position"`
}

// Position es metadata del editor; el motor nunca la usa.
type Position struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Edge conecta un puerto de salida de un nodo con la entrada de otro.
type Edge struct {
	ID           string `json:"id"`
	SourceNodeID string `json:"source_node_id"`
	SourcePort   Port   `json:"source_port"`
	TargetNodeID string `json:"target_node_id"`
}

// ParseDefinition decodifica una definición de forma estricta: campos
// desconocidos o datos sobrantes son error, para que un typo no se ignore en
// silencio. No valida reglas: eso ocurre al crear la versión y al publicar.
func ParseDefinition(data []byte) (Definition, error) {
	var d Definition
	if err := decodeStrict(data, &d); err != nil {
		var ps problems
		ps.add(CodeInvalidJSON, "", "invalid definition: %v", err)
		return Definition{}, ps.err()
	}
	if d.Nodes == nil {
		d.Nodes = []Node{}
	}
	if d.Edges == nil {
		d.Edges = []Edge{}
	}
	for i := range d.Nodes {
		if d.Nodes[i].Config == nil {
			d.Nodes[i].Config = json.RawMessage("{}")
		}
	}
	return d, nil
}

// validateStructure aplica las reglas de forma que valen siempre, incluso
// para un borrador a medio editar: versión del schema, límites de tamaño, IDs
// y referencias de edges a nodos existentes. Las reglas del grafo y la config
// de cada nodo se validan recién al publicar (validateForPublish).
func (d Definition) validateStructure(l Limits) problems {
	var ps problems
	if d.SchemaVersion != SchemaVersion {
		ps.add(CodeUnsupportedSchemaVersion, "/schema_version", "schema_version must be %q", SchemaVersion)
	}
	// Si se superan los límites cortamos acá: recorrer un payload abusivo
	// generaría miles de problemas sin aportar nada.
	if len(d.Nodes) > l.MaxNodes {
		ps.add(CodeTooManyNodes, "/nodes", "a workflow can have at most %d nodes, got %d", l.MaxNodes, len(d.Nodes))
	}
	if len(d.Edges) > l.MaxEdges {
		ps.add(CodeTooManyEdges, "/edges", "a workflow can have at most %d edges, got %d", l.MaxEdges, len(d.Edges))
	}
	if len(ps) > 0 {
		return ps
	}
	if ps := d.nulProblems(); len(ps) > 0 {
		return ps
	}

	nodeIDs := make(map[string]bool, len(d.Nodes))
	for i, n := range d.Nodes {
		path := nodePath(i)
		switch {
		case !validElementID(n.ID):
			ps.add(CodeInvalidID, path+"/id", "node id must be 1-%d characters of letters, digits, '_' or '-'", maxElementIDLength)
		case nodeIDs[n.ID]:
			ps.add(CodeDuplicateID, path+"/id", "node id %q is used more than once", n.ID)
		}
		nodeIDs[n.ID] = true
		if _, ok := nodeSpecs[n.Type]; !ok {
			ps.add(CodeUnknownNodeType, path+"/type", "unknown node type %q", n.Type)
		}
		if !isJSONObject(n.Config) {
			ps.add(CodeInvalidConfig, path+"/config", "config must be a JSON object")
		}
	}

	edgeIDs := make(map[string]bool, len(d.Edges))
	for i, e := range d.Edges {
		path := edgePath(i)
		switch {
		case !validElementID(e.ID):
			ps.add(CodeInvalidID, path+"/id", "edge id must be 1-%d characters of letters, digits, '_' or '-'", maxElementIDLength)
		case edgeIDs[e.ID]:
			ps.add(CodeDuplicateID, path+"/id", "edge id %q is used more than once", e.ID)
		}
		edgeIDs[e.ID] = true
		if !nodeIDs[e.SourceNodeID] {
			ps.add(CodeUnknownNode, path+"/source_node_id", "source node %q does not exist", e.SourceNodeID)
		}
		if !nodeIDs[e.TargetNodeID] {
			ps.add(CodeUnknownNode, path+"/target_node_id", "target node %q does not exist", e.TargetNodeID)
		}
	}
	return ps
}

// nulProblems rechaza el carácter NUL en cualquier texto o clave de la
// definición, incluida la config. No tiene uso legítimo y PostgreSQL no lo
// acepta ni en text ni en jsonb: sin este chequeo, el error aparecería recién
// al guardar, como fallo interno y sin path. Se recorre el JSON genérico para
// cubrir también la config, que el dominio guarda cruda.
func (d Definition) nulProblems() problems {
	var ps problems
	raw, err := json.Marshal(d)
	if err != nil {
		ps.add(CodeInvalidJSON, "", "definition cannot be encoded: %v", err)
		return ps
	}
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		ps.add(CodeInvalidJSON, "", "definition cannot be decoded: %v", err)
		return ps
	}
	findNUL(doc, "", &ps)
	return ps
}

func findNUL(v any, path string, ps *problems) {
	switch t := v.(type) {
	case string:
		if containsNUL(t) {
			ps.add(CodeInvalidValue, path, "text must not contain NUL characters")
		}
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(t)) {
			childPath := path + "/" + escapePointerToken(key)
			if containsNUL(key) {
				ps.add(CodeInvalidValue, childPath, "keys must not contain NUL characters")
				continue
			}
			findNUL(t[key], childPath, ps)
		}
	case []any:
		for i, item := range t {
			findNUL(item, fmt.Sprintf("%s/%d", path, i), ps)
		}
	}
}

func containsNUL(s string) bool { return strings.ContainsRune(s, 0) }

// clone devuelve una copia profunda: una versión es inmutable, así que no puede
// compartir slices ni bytes de config con quien la creó o la lee.
func (d Definition) clone() Definition {
	c := Definition{
		SchemaVersion: d.SchemaVersion,
		Nodes:         make([]Node, len(d.Nodes)),
		Edges:         slices.Clone(d.Edges),
	}
	for i, n := range d.Nodes {
		n.Config = slices.Clone(n.Config)
		c.Nodes[i] = n
	}
	return c
}

// IsTrigger indica si el tipo de nodo inicia ejecuciones.
func (t NodeType) IsTrigger() bool { return nodeSpecs[t].trigger }

// Trigger devuelve el nodo que inicia la ejecución. Una versión publicada
// tiene exactamente uno; en un borrador puede faltar (ok = false).
func (d Definition) Trigger() (Node, bool) {
	i := slices.IndexFunc(d.Nodes, func(n Node) bool { return n.Type.IsTrigger() })
	if i < 0 {
		return Node{}, false
	}
	return d.Nodes[i], true
}

// Node devuelve el nodo con ese id.
func (d Definition) Node(id string) (Node, bool) {
	i := slices.IndexFunc(d.Nodes, func(n Node) bool { return n.ID == id })
	if i < 0 {
		return Node{}, false
	}
	return d.Nodes[i], true
}

// Successor devuelve el nodo conectado al puerto port de sourceID. En una
// versión publicada cada puerto tiene a lo sumo una edge; sin edge la rama
// termina (ok = false).
func (d Definition) Successor(sourceID string, port Port) (Node, bool) {
	i := slices.IndexFunc(d.Edges, func(e Edge) bool { return e.SourceNodeID == sourceID && e.SourcePort == port })
	if i < 0 {
		return Node{}, false
	}
	return d.Node(d.Edges[i].TargetNodeID)
}

func validElementID(id string) bool {
	if id == "" || len(id) > maxElementIDLength {
		return false
	}
	for _, r := range id {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !isAlnum && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

// isJSONObject asume JSON ya válido (viene de un decode), así que alcanza con
// mirar el primer carácter significativo.
func isJSONObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && trimmed[0] == '{'
}

// decodeStrict decodifica un único valor JSON rechazando campos desconocidos y
// datos sobrantes después del valor. Sus errores llegan al usuario dentro de
// un Problem, así que se traducen: los de encoding/json nombran tipos de Go
// internos (por ejemplo "Go struct field httpConfig.timeout_ms of type int").
func decodeStrict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return describeDecodeError(err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after JSON value")
	}
	return nil
}

// describeDecodeError conserva lo útil para corregir el JSON (posición, campo,
// tipo JSON recibido) y descarta los nombres de tipos de Go.
func describeDecodeError(err error) error {
	var (
		syntaxErr *json.SyntaxError
		typeErr   *json.UnmarshalTypeError
	)
	switch {
	case errors.As(err, &syntaxErr):
		return fmt.Errorf("malformed JSON at byte %d", syntaxErr.Offset)
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return errors.New("unexpected end of JSON")
	case errors.As(err, &typeErr) && typeErr.Field == "":
		return fmt.Errorf("expected a JSON object, got %s", typeErr.Value)
	case errors.As(err, &typeErr):
		return fmt.Errorf("field %q has the wrong type (got %s)", typeErr.Field, typeErr.Value)
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		// encoding/json no exporta un tipo para este error; el prefijo es estable.
		return errors.New(strings.TrimPrefix(err.Error(), "json: "))
	default:
		return errors.New("malformed JSON")
	}
}

func nodePath(i int) string { return fmt.Sprintf("/nodes/%d", i) }
func edgePath(i int) string { return fmt.Sprintf("/edges/%d", i) }

// escapePointerToken escapa un segmento de JSON Pointer (RFC 6901 §3).
func escapePointerToken(s string) string {
	return strings.NewReplacer("~", "~0", "/", "~1").Replace(s)
}
