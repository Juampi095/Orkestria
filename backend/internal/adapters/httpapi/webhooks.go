package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	appexec "github.com/Juampi095/Orkestria/backend/internal/application/execution"
	domain "github.com/Juampi095/Orkestria/backend/internal/domain/execution"
)

// Límites del endpoint público de webhooks (spec §4.3 y §5.6, decisión D8).
const (
	webhookSecretHeader  = "X-Orkestria-Webhook-Secret"
	idempotencyKeyHeader = "Idempotency-Key"
	maxWebhookBodyBytes  = 256 << 10
	maxWebhookQueryKeys  = 20
	// maxWebhookTextLength acota, en caracteres, cada clave y valor de la
	// query y cada header permitido que se guardan en el trigger_payload.
	maxWebhookTextLength = 256
	// Cada IP arranca con webhookBurst requests y recupera uno por
	// webhookRefill (60 por minuto sostenidos): tolera las ráfagas de un
	// emisor real y corta un flood antes de leer el body o ir a la base.
	webhookBurst  = 60
	webhookRefill = time.Second
)

// webhookHeaders son los únicos headers que llegan al workflow: no sensibles
// y útiles para interpretar el body. Authorization, cookies y el propio
// secreto nunca se guardan.
var webhookHeaders = []string{"Content-Type", "User-Agent"}

// WebhookService son los casos de uso de webhooks que expone el API.
type WebhookService interface {
	RotateWebhook(ctx context.Context, actor appexec.Actor, workflowID string) (appexec.WebhookCredentials, error)
	GetWebhook(ctx context.Context, actor appexec.Actor, workflowID string) (domain.WebhookEndpoint, error)
	StartFromWebhook(ctx context.Context, publicID, secret string, req appexec.WebhookRequest) (appexec.WebhookStart, error)
}

type webhookResponse struct {
	WorkflowID string `json:"workflow_id"`
	PublicID   string `json:"public_id"`
	// Path es la ruta a la que se le hace POST; el servidor no conoce su
	// URL pública (puede estar detrás de un proxy), así que no la arma entera.
	Path      string    `json:"path"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// webhookCredentialsResponse es la única respuesta que lleva el secreto.
type webhookCredentialsResponse struct {
	webhookResponse
	Secret string `json:"secret"`
}

func newWebhookResponse(e domain.WebhookEndpoint) webhookResponse {
	return webhookResponse{
		WorkflowID: e.WorkflowID,
		PublicID:   e.PublicID,
		Path:       "/api/v1/hooks/" + e.PublicID,
		Enabled:    e.Enabled,
		CreatedAt:  e.CreatedAt.UTC(),
		UpdatedAt:  e.UpdatedAt.UTC(),
	}
}

// handleRotateWebhook crea el webhook del workflow o le genera otro secreto
// (decisión D7). El secreto sale solo en esta respuesta.
func (a *api) handleRotateWebhook(w http.ResponseWriter, r *http.Request) {
	actor, err := executionActorFrom(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	creds, err := a.deps.Webhooks.RotateWebhook(r.Context(), actor, r.PathValue("workflowID"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	// Ni el navegador ni un proxy intermedio deben guardar una respuesta con
	// un secreto (RFC 9111 §5.2.2.5).
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, webhookCredentialsResponse{webhookResponse: newWebhookResponse(creds.Endpoint), Secret: creds.Secret})
}

func (a *api) handleGetWebhook(w http.ResponseWriter, r *http.Request) {
	actor, err := executionActorFrom(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	endpoint, err := a.deps.Webhooks.GetWebhook(r.Context(), actor, r.PathValue("workflowID"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newWebhookResponse(endpoint))
}

// handleWebhook es el endpoint público que dispara un workflow (decisión
// D8). Primero el límite por IP (barato), después la forma del request y
// por último el secreto, que verifica el caso de uso: un header ausente se
// trata como un secreto incorrecto (404), sin un camino de error aparte.
func (a *api) handleWebhook(w http.ResponseWriter, r *http.Request) {
	ip, ok := remoteIP(r)
	if !ok {
		a.fail(w, r, errorf(http.StatusBadRequest, codeBadRequest, "cannot determine client address"))
		return
	}
	if allowed, wait := a.webhookLimiter.allow(ip); !allowed {
		a.rateLimited(w, r, wait, "too many webhook requests; try again later")
		return
	}
	req, err := readWebhookRequest(w, r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	start, err := a.deps.Webhooks.StartFromWebhook(r.Context(), r.PathValue("publicID"), r.Header.Get(webhookSecretHeader), req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	// 200 para un reintento con una Idempotency-Key ya usada: no se creó
	// nada y la ejecución es la original.
	status := http.StatusAccepted
	if start.Replayed {
		status = http.StatusOK
	}
	writeJSON(w, status, executionAcceptedResponse{ExecutionID: start.Execution.ID})
}

// readWebhookRequest arma lo que se guarda del request: el body, la query y
// los headers permitidos, ya validados.
func readWebhookRequest(w http.ResponseWriter, r *http.Request) (appexec.WebhookRequest, error) {
	body, err := readWebhookBody(w, r)
	if err != nil {
		return appexec.WebhookRequest{}, err
	}
	query, err := webhookQuery(r.URL.RawQuery)
	if err != nil {
		return appexec.WebhookRequest{}, err
	}
	headers, err := allowedWebhookHeaders(r.Header)
	if err != nil {
		return appexec.WebhookRequest{}, err
	}
	return appexec.WebhookRequest{
		Body:           body,
		Query:          query,
		Headers:        headers,
		IdempotencyKey: r.Header.Get(idempotencyKeyHeader),
	}, nil
}

// readWebhookBody acepta cualquier valor JSON (objeto, array, texto...): el
// emisor es un sistema externo y el workflow decide qué leer.
func readWebhookBody(w http.ResponseWriter, r *http.Request) (json.RawMessage, error) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBodyBytes))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		return nil, decodeError(err, maxWebhookBodyBytes)
	case err != nil:
		return nil, invalidJSON("cannot read request body")
	case len(bytes.TrimSpace(raw)) == 0:
		return nil, invalidJSON("request body is required")
	case !json.Valid(raw):
		return nil, invalidJSON("request body must be valid JSON")
	}
	if err := checkStorableJSON(raw, "request body"); err != nil {
		return nil, err
	}
	return raw, nil
}

// webhookQuery se queda con el primer valor de cada clave: el workflow lee
// un objeto de strings, no listas.
func webhookQuery(rawQuery string) (map[string]string, error) {
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return nil, errorf(http.StatusBadRequest, codeBadRequest, "query string is malformed")
	}
	if len(values) > maxWebhookQueryKeys {
		return nil, errorf(http.StatusBadRequest, codeBadRequest,
			"query string must not have more than "+strconv.Itoa(maxWebhookQueryKeys)+" parameters")
	}
	query := make(map[string]string, len(values))
	for key, list := range values {
		value := list[0] // ParseQuery nunca deja una clave sin valores
		if !storableText(key) || !storableText(value) {
			return nil, errorf(http.StatusBadRequest, codeBadRequest, "query parameters and values must be at most "+
				strconv.Itoa(maxWebhookTextLength)+" characters, without NUL")
		}
		query[key] = value
	}
	return query, nil
}

// allowedWebhookHeaders guarda los headers permitidos con el nombre en
// minúsculas, como los expone HTTP/2.
func allowedWebhookHeaders(h http.Header) (map[string]string, error) {
	headers := map[string]string{}
	for _, name := range webhookHeaders {
		value := h.Get(name)
		if value == "" {
			continue
		}
		// net/http ya rechaza NUL en los headers; queda el largo.
		if utf8.RuneCountInString(value) > maxWebhookTextLength {
			return nil, errorf(http.StatusBadRequest, codeBadRequest,
				"header "+name+" must be at most "+strconv.Itoa(maxWebhookTextLength)+" characters")
		}
		headers[strings.ToLower(name)] = value
	}
	return headers, nil
}

// storableText: dentro del largo permitido y sin NUL, que jsonb rechaza.
// Los bytes que no son UTF-8 los reemplaza encoding/json al guardar.
func storableText(s string) bool {
	return utf8.RuneCountInString(s) <= maxWebhookTextLength && !strings.ContainsRune(s, 0)
}
