package httpapi

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// openAPIPath es el contrato escrito a mano, relativo a este paquete.
const openAPIPath = "../../../../docs/api/openapi.yaml"

// TestOpenAPIDocumentsEveryRoute mantiene sincronizados el contrato y el
// router (spec §16): cada ruta registrada tiene que estar documentada y cada
// operación documentada tiene que existir. No compara campos ni status: eso
// lo cubren los tests de cada handler.
func TestOpenAPIDocumentsEveryRoute(t *testing.T) {
	documented, err := openAPIOperations(openAPIPath)
	if err != nil {
		t.Fatalf("read OpenAPI contract: %v", err)
	}
	if len(documented) == 0 {
		t.Fatal("no operations found in the OpenAPI contract; did its layout change?")
	}

	var registered []string
	for _, rt := range (&api{}).routes() {
		registered = append(registered, normalizeRoute(rt.pattern))
	}

	for _, op := range registered {
		if !slices.Contains(documented, op) {
			t.Errorf("route %q is registered but not documented in %s", op, openAPIPath)
		}
	}
	for _, op := range documented {
		if !slices.Contains(registered, op) {
			t.Errorf("operation %q is documented but not registered", op)
		}
	}
}

var (
	// Con la indentación del archivo: paths a 2 espacios, métodos a 4.
	openAPIPathLine   = regexp.MustCompile(`^  (/\S*):\s*$`)
	openAPIMethodLine = regexp.MustCompile(`^    (get|put|post|patch|delete):\s*$`)
	pathParam         = regexp.MustCompile(`\{[^}]+\}`)
)

// openAPIOperations lee las operaciones ("GET /path") de la sección paths sin
// parsear YAML: alcanza con la indentación y evita sumar una dependencia.
func openAPIOperations(file string) ([]string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var ops []string
	inPaths, currentPath := false, ""
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		switch {
		case line == "paths:":
			inPaths = true
		case inPaths && line != "" && !strings.HasPrefix(line, " "):
			// Otra sección de primer nivel (components): terminó paths.
			inPaths = false
		case !inPaths:
		case openAPIPathLine.MatchString(line):
			currentPath = openAPIPathLine.FindStringSubmatch(line)[1]
		case openAPIMethodLine.MatchString(line) && currentPath != "":
			method := openAPIMethodLine.FindStringSubmatch(line)[1]
			ops = append(ops, normalizeRoute(strings.ToUpper(method)+" "+currentPath))
		}
	}
	return ops, nil
}

// normalizeRoute iguala los nombres de parámetros: el contrato usa
// {workflowId} y el router {workflowID}; lo que importa es la forma.
func normalizeRoute(op string) string {
	return pathParam.ReplaceAllString(op, "{}")
}
