// Package mock implementa un proveedor de IA simulado y determinista: la misma
// entrada da siempre la misma respuesta, sin red ni costo. Lo usan los tests,
// el desarrollo local y la demo pública (ADR-009). No entiende el texto: busca
// palabras, y sus respuestas dicen que son simuladas.
package mock

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	appexec "github.com/Juampi095/Orkestria/backend/internal/application/execution"
	"github.com/Juampi095/Orkestria/backend/internal/domain/workflow"
)

// Confianza que informa Classify. La baja permite probar una condición que
// deriva los casos dudosos a una persona (spec §4.7).
const (
	matchConfidence    = 0.9
	fallbackConfidence = 0.3
)

// Provider implementa appexec.AIProvider. No guarda estado.
type Provider struct{}

func (Provider) Info() appexec.AIModel {
	return appexec.AIModel{Provider: "mock", Model: "simulated"}
}

// Classify elige la primera categoría configurada cuyo nombre aparece en el
// texto como palabra entera. Si no hay ninguna, elige la primera con poca
// confianza.
func (Provider) Classify(_ context.Context, task workflow.ClassifyTask) ([]byte, error) {
	category, confidence := task.Categories[0], fallbackConfidence
	rationale := "Simulated answer: the text does not mention any category."
	text := words(task.Input)
	for _, candidate := range task.Categories {
		// Una categoría sin letras ni números queda en blanco: no se busca.
		if w := words(candidate); w != "  " && strings.Contains(text, w) {
			category, confidence = candidate, matchConfidence
			rationale = fmt.Sprintf("Simulated answer: the text mentions %q.", candidate)
			break
		}
	}
	return json.Marshal(map[string]any{"category": category, "confidence": confidence, "rationale": rationale})
}

// words normaliza un texto a palabras en minúscula separadas y rodeadas por un
// espacio, para buscar una dentro de otro sin coincidencias parciales.
func words(s string) string {
	fields := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
	return " " + strings.Join(fields, " ") + " "
}

// Extract busca cada campo por su nombre: como clave si la entrada es un
// objeto JSON, o como "nombre: valor" si es texto. Lo que no encuentra, o no
// es del tipo pedido, va como null.
func (Provider) Extract(_ context.Context, task workflow.ExtractTask) ([]byte, error) {
	object := map[string]any{}
	if v, err := workflow.DecodeValue([]byte(task.Input)); err == nil {
		if m, ok := v.(map[string]any); ok {
			object = m
		}
	}
	result := make(map[string]any, len(task.Fields))
	for _, f := range task.Fields {
		value, found := object[f.Name]
		if !found {
			value = labelled(task.Input, f.Name)
		}
		result[f.Name] = convert(value, f.Type)
	}
	return json.Marshal(result)
}

// labelled devuelve lo que sigue a "name:" o "name=" hasta el final de la
// línea, una coma o un punto y coma; nil si no aparece.
func labelled(text, name string) any {
	re := regexp.MustCompile(`(?i)(?:^|[^\pL\pN_])` + regexp.QuoteMeta(name) + `\s*[:=]\s*([^\r\n,;]+)`)
	m := re.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	return strings.TrimSpace(m[1])
}

// convert lleva un valor al tipo pedido, o a nil si no corresponde.
func convert(v any, fieldType string) any {
	s, isText := v.(string)
	switch fieldType {
	case workflow.ExtractString:
		if isText {
			return s
		}
	case workflow.ExtractNumber:
		if n, ok := v.(json.Number); ok {
			return n
		}
		if parsed, err := workflow.DecodeValue([]byte(s)); isText && err == nil {
			if n, ok := parsed.(json.Number); ok {
				return n
			}
		}
	case workflow.ExtractBoolean:
		if b, ok := v.(bool); ok {
			return b
		}
		switch strings.ToLower(s) {
		case "true", "yes":
			return true
		case "false", "no":
			return false
		}
	}
	return nil
}
