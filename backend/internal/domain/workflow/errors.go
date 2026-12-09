package workflow

import (
	"errors"
	"fmt"
	"strings"
)

// Errores de ciclo de vida. Los casos de uso los traducen a respuestas del API.
var (
	ErrInvalidTransition    = errors.New("invalid workflow status transition")
	ErrWorkflowArchived     = errors.New("workflow is archived")
	ErrVersionNotInWorkflow = errors.New("version does not belong to workflow")
)

// Errores de búsqueda. Los repositorios los devuelven también cuando el
// recurso existe pero en otro workspace: así no se revela su existencia.
var (
	ErrWorkflowNotFound = errors.New("workflow not found")
	ErrVersionNotFound  = errors.New("workflow version not found")
)

// Códigos estables de problemas de validación. Son parte del contrato: el
// editor y el asistente de IA los usan para ubicar y explicar errores.
const (
	CodeInvalidJSON              = "invalid_json"
	CodeUnsupportedSchemaVersion = "unsupported_schema_version"
	CodeTooManyNodes             = "too_many_nodes"
	CodeTooManyEdges             = "too_many_edges"
	CodeInvalidID                = "invalid_id"
	CodeDuplicateID              = "duplicate_id"
	CodeUnknownNodeType          = "unknown_node_type"
	CodeUnknownNode              = "unknown_node"
	CodeInvalidConfig            = "invalid_config"
	CodeRequired                 = "required"
	CodeInvalidValue             = "invalid_value"
	CodeTooLong                  = "too_long"
	CodeDuplicateValue           = "duplicate_value"
	CodeNotAllowed               = "not_allowed"
	CodeSensitiveHeader          = "sensitive_header"
	CodeCredentialsInURL         = "credentials_in_url"
	CodeMissingTrigger           = "missing_trigger"
	CodeMultipleTriggers         = "multiple_triggers"
	CodeTriggerIncomingEdge      = "trigger_incoming_edge"
	CodeJoinNotSupported         = "join_not_supported"
	CodeInvalidPort              = "invalid_port"
	CodeDuplicatePortEdge        = "duplicate_port_edge"
	CodeCycle                    = "cycle"
	CodeUnreachableNode          = "unreachable_node"
	CodeUnknownReferenceNode     = "unknown_reference_node"
	CodeReferenceNotAncestor     = "reference_not_ancestor"
	CodeExpressionTooDeep        = "expression_too_deep"
	CodeUnsupportedOperation     = "unsupported_operation"
)

// Problem es una violación concreta de una regla. Path es un JSON Pointer
// (RFC 6901) al campo afectado dentro del documento validado; vacío si aplica
// al documento entero.
type Problem struct {
	Code    string
	Path    string
	Message string
}

// ValidationError agrupa todos los problemas encontrados, para que el usuario
// pueda corregirlos en un solo intento en lugar de uno por vez.
type ValidationError struct {
	Problems []Problem
}

func (e *ValidationError) Error() string {
	msgs := make([]string, len(e.Problems))
	for i, p := range e.Problems {
		if p.Path == "" {
			msgs[i] = p.Message
			continue
		}
		msgs[i] = p.Path + ": " + p.Message
	}
	return "validation failed: " + strings.Join(msgs, "; ")
}

// problems acumula problemas durante una validación.
type problems []Problem

func (ps *problems) add(code, path, format string, args ...any) {
	*ps = append(*ps, Problem{Code: code, Path: path, Message: fmt.Sprintf(format, args...)})
}

// err devuelve nil si no hubo problemas; así los llamadores pueden usar el
// patrón habitual `if err != nil`.
func (ps problems) err() error {
	if len(ps) == 0 {
		return nil
	}
	return &ValidationError{Problems: ps}
}
