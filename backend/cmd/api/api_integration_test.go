package main

// Tests de API de punta a punta (spec §14: "API tests cover tenant isolation
// and authorization"). Usan el mismo wiring que producción (newRouter) con
// Argon2id, JWT, casos de uso y repositorios reales contra PostgreSQL, y
// hablan HTTP con un servidor real. Solo corren con ORKESTRIA_TEST_DATABASE_URL.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Juampi095/Orkestria/backend/internal/adapters/postgres"
	"github.com/Juampi095/Orkestria/backend/internal/adapters/postgres/postgrestest"
	"github.com/Juampi095/Orkestria/backend/internal/adapters/security"
	"github.com/Juampi095/Orkestria/backend/internal/application/auth"
	"github.com/Juampi095/Orkestria/backend/internal/platform/config"
	"github.com/Juampi095/Orkestria/backend/internal/platform/ids"
)

const testPassword = "correct horse battery staple"

// publishableDefinition: trigger manual -> transform que lee del trigger.
const publishableDefinition = `{"schema_version": "1.0",
  "nodes": [
    {"id": "trigger_01", "type": "trigger.manual"},
    {"id": "transform_01", "type": "data.transform", "config": {"fields": {"email":
      {"kind": "reference", "node_id": "trigger_01", "path": "/payload/email"}}}}
  ],
  "edges": [{"id": "e1", "source_node_id": "trigger_01", "source_port": "next", "target_node_id": "transform_01"}]}`

// apiEnv es un API levantado sobre una base temporal con dos workspaces:
// A (owner, editor, viewer) y B (otro owner, sin relación con A).
type apiEnv struct {
	t      *testing.T
	server *httptest.Server
	pool   *pgxpool.Pool

	workspaceA, workspaceB string
	ownerA, editorA        session
	viewerA, ownerB        session
}

// session es un usuario logueado: su id y su token.
type session struct {
	userID, token string
}

func newAPIEnv(t *testing.T) *apiEnv {
	t.Helper()
	ctx := context.Background()
	pool := postgrestest.NewDatabase(t)
	migrateUp(t, pool)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	router, err := newRouter(logger, config.Config{
		JWTSigningKey: []byte(strings.Repeat("k", security.MinSigningKeyBytes)),
		TokenTTL:      30 * time.Minute,
		MaxSession:    8 * time.Hour,
	}, pool)
	if err != nil {
		t.Fatalf("new router: %v", err)
	}
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	env := &apiEnv{t: t, server: server, pool: pool}

	// Cada usuario se crea con el caso de uso real de bootstrap (queda owner
	// de su propio workspace). Editor y viewer se suman además a A por SQL:
	// todavía no hay endpoint de gestión de miembros.
	ownerA, workspaceA := env.bootstrap(ctx, "owner-a@example.com", "Acme")
	ownerB, workspaceB := env.bootstrap(ctx, "owner-b@example.com", "Globex")
	editorA, _ := env.bootstrap(ctx, "editor-a@example.com", "Editor home")
	viewerA, _ := env.bootstrap(ctx, "viewer-a@example.com", "Viewer home")
	env.exec(ctx, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'editor'), ($1, $3, 'viewer')`,
		workspaceA, editorA, viewerA)

	env.workspaceA, env.workspaceB = workspaceA, workspaceB
	env.ownerA = session{ownerA, env.login("owner-a@example.com")}
	env.ownerB = session{ownerB, env.login("owner-b@example.com")}
	env.editorA = session{editorA, env.login("editor-a@example.com")}
	env.viewerA = session{viewerA, env.login("viewer-a@example.com")}
	return env
}

func migrateUp(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	migrator, err := postgres.NewMigrator(pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("new migrator: %v", err)
	}
	t.Cleanup(func() {
		if err := migrator.Close(); err != nil {
			t.Errorf("close migrator: %v", err)
		}
	})
	if _, err := migrator.Up(context.Background()); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
}

func (e *apiEnv) bootstrap(ctx context.Context, email, workspace string) (userID, workspaceID string) {
	e.t.Helper()
	res, err := auth.BootstrapOwner(ctx, postgres.NewUserRepository(e.pool), security.Argon2idHasher{}, ids.NewUUID,
		auth.BootstrapInput{Email: email, Password: testPassword, WorkspaceName: workspace})
	if err != nil {
		e.t.Fatalf("bootstrap %s: %v", email, err)
	}
	return res.UserID, res.WorkspaceID
}

func (e *apiEnv) exec(ctx context.Context, sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
		e.t.Fatalf("exec %q: %v", sql, err)
	}
}

func (e *apiEnv) login(email string) string {
	e.t.Helper()
	res := e.do(http.MethodPost, "/api/v1/auth/login", "", "", fmt.Sprintf(`{"email": %q, "password": %q}`, email, testPassword))
	res.expect(http.StatusOK)
	var body struct {
		AccessToken string `json:"access_token"`
	}
	res.decode(&body)
	return body.AccessToken
}

// response es una respuesta ya leída, con helpers que fallan el test.
type response struct {
	t      *testing.T
	label  string
	status int
	body   []byte
}

// do manda un request; token y workspace vacíos omiten sus headers.
func (e *apiEnv) do(method, path, token, workspace, body string) response {
	e.t.Helper()
	req, err := http.NewRequest(method, e.server.URL+path, strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if workspace != "" {
		req.Header.Set("X-Workspace-ID", workspace)
	}
	return e.send(req)
}

// send manda un request ya armado y lee la respuesta entera.
func (e *apiEnv) send(req *http.Request) response {
	e.t.Helper()
	resp, err := e.server.Client().Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", req.Method, req.URL.Path, err)
	}
	data, err := io.ReadAll(resp.Body)
	if closeErr := resp.Body.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		e.t.Fatalf("read body: %v", err)
	}
	return response{t: e.t, label: req.Method + " " + req.URL.Path, status: resp.StatusCode, body: data}
}

// expect exige el status y, si se pasa, el código de error del envelope.
func (r response) expect(status int, code ...string) response {
	r.t.Helper()
	if r.status != status {
		r.t.Errorf("%s: status = %d, want %d (body %s)", r.label, r.status, status, r.body)
		return r
	}
	if len(code) > 0 {
		var env struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(r.body, &env); err != nil || env.Error.Code != code[0] {
			r.t.Errorf("%s: error code = %q, want %q (body %s)", r.label, env.Error.Code, code[0], r.body)
		}
	}
	return r
}

func (r response) decode(dst any) {
	r.t.Helper()
	if err := json.Unmarshal(r.body, dst); err != nil {
		r.t.Fatalf("%s: decode %s: %v", r.label, r.body, err)
	}
}

// createPublished crea un workflow en el workspace y publica su versión 1.
func (e *apiEnv) createPublished(s session, workspace, name string) (workflowID, versionID string) {
	e.t.Helper()
	return e.createPublishedWith(s, workspace, name, publishableDefinition)
}

func (e *apiEnv) createPublishedWith(s session, workspace, name, definition string) (workflowID, versionID string) {
	e.t.Helper()
	var created struct {
		Workflow struct{ ID string } `json:"workflow"`
		Version  struct{ ID string } `json:"version"`
	}
	e.do(http.MethodPost, "/api/v1/workflows", s.token, workspace,
		fmt.Sprintf(`{"name": %q, "definition": %s}`, name, definition)).
		expect(http.StatusCreated).decode(&created)
	e.do(http.MethodPost, "/api/v1/workflows/"+created.Workflow.ID+"/publish", s.token, workspace,
		fmt.Sprintf(`{"version_id": %q}`, created.Version.ID)).expect(http.StatusOK)
	return created.Workflow.ID, created.Version.ID
}

// workflowState lee el estado guardado directamente de la base, para
// comprobar que un request rechazado no cambió nada.
func (e *apiEnv) workflowState(workflowID string) string {
	e.t.Helper()
	var status string
	var versions int
	err := e.pool.QueryRow(context.Background(), `
		SELECT w.status, (SELECT count(*) FROM workflow_versions v WHERE v.workflow_id = w.id)
		FROM workflows w WHERE w.id = $1`, workflowID).Scan(&status, &versions)
	if err != nil {
		e.t.Fatalf("read workflow state: %v", err)
	}
	return fmt.Sprintf("%s/%d versions", status, versions)
}

// workflowOps son todas las operaciones sobre un workflow existente.
func workflowOps(workflowID, versionID string) []struct{ method, path, body string } {
	base := "/api/v1/workflows/" + workflowID
	return []struct{ method, path, body string }{
		{http.MethodGet, base, ""},
		{http.MethodPost, base + "/versions", `{"definition": ` + publishableDefinition + `}`},
		{http.MethodPost, base + "/publish", fmt.Sprintf(`{"version_id": %q}`, versionID)},
		{http.MethodPost, base + "/pause", ""},
		{http.MethodPost, base + "/resume", ""},
		{http.MethodPost, base + "/archive", ""},
	}
}

func TestAPITenantIsolation(t *testing.T) {
	env := newAPIEnv(t)
	workflowA, versionA := env.createPublished(env.ownerA, env.workspaceA, "A's workflow")
	before := env.workflowState(workflowA)

	t.Run("another workspace's workflow does not exist for its owner", func(t *testing.T) {
		for _, op := range workflowOps(workflowA, versionA) {
			env.do(op.method, op.path, env.ownerB.token, env.workspaceB, op.body).expect(http.StatusNotFound, "workflow_not_found")
		}
		var list struct{ Items []struct{ ID string } }
		env.do(http.MethodGet, "/api/v1/workflows", env.ownerB.token, env.workspaceB, "").expect(http.StatusOK).decode(&list)
		if len(list.Items) != 0 {
			t.Errorf("workspace B lists %d workflows, want none", len(list.Items))
		}
	})

	t.Run("naming a workspace you do not belong to is forbidden", func(t *testing.T) {
		env.do(http.MethodGet, "/api/v1/workflows", env.ownerB.token, env.workspaceA, "").expect(http.StatusForbidden, "forbidden")
		env.do(http.MethodPost, "/api/v1/workflows", env.ownerB.token, env.workspaceA,
			`{"name": "intruder", "definition": `+publishableDefinition+`}`).expect(http.StatusForbidden, "forbidden")
		for _, op := range workflowOps(workflowA, versionA) {
			env.do(op.method, op.path, env.ownerB.token, env.workspaceA, op.body).expect(http.StatusForbidden, "forbidden")
		}
	})

	t.Run("a version of another workspace cannot be published", func(t *testing.T) {
		workflowB, versionB := env.createPublished(env.ownerB, env.workspaceB, "B's workflow")
		env.do(http.MethodPost, "/api/v1/workflows/"+workflowA+"/publish", env.ownerA.token, env.workspaceA,
			fmt.Sprintf(`{"version_id": %q}`, versionB)).expect(http.StatusNotFound, "version_not_found")
		if got := env.workflowState(workflowB); got != "ACTIVE/1 versions" {
			t.Errorf("B's workflow changed: %s", got)
		}
	})

	if after := env.workflowState(workflowA); after != before {
		t.Errorf("rejected requests changed A's workflow: %s -> %s", before, after)
	}
}

func TestAPIAuthorizationByRole(t *testing.T) {
	env := newAPIEnv(t)
	workflowID, versionID := env.createPublished(env.ownerA, env.workspaceA, "Lead routing")
	base := "/api/v1/workflows/" + workflowID
	createBody := `{"name": "new", "definition": ` + publishableDefinition + `}`

	t.Run("viewer reads but cannot change anything", func(t *testing.T) {
		env.do(http.MethodGet, "/api/v1/workflows", env.viewerA.token, env.workspaceA, "").expect(http.StatusOK)
		env.do(http.MethodGet, base, env.viewerA.token, env.workspaceA, "").expect(http.StatusOK)
		env.do(http.MethodPost, "/api/v1/workflows", env.viewerA.token, env.workspaceA, createBody).expect(http.StatusForbidden, "forbidden")
		for _, op := range workflowOps(workflowID, versionID)[1:] { // todas menos GET
			env.do(op.method, op.path, env.viewerA.token, env.workspaceA, op.body).expect(http.StatusForbidden, "forbidden")
		}
		if got := env.workflowState(workflowID); got != "ACTIVE/1 versions" {
			t.Errorf("viewer changed the workflow: %s", got)
		}
	})

	t.Run("editor edits, publishes, pauses and resumes but cannot archive", func(t *testing.T) {
		env.do(http.MethodPost, "/api/v1/workflows", env.editorA.token, env.workspaceA, createBody).expect(http.StatusCreated)
		var v2 struct{ ID string }
		env.do(http.MethodPost, base+"/versions", env.editorA.token, env.workspaceA, `{"definition": `+publishableDefinition+`}`).
			expect(http.StatusCreated).decode(&v2)
		env.do(http.MethodPost, base+"/publish", env.editorA.token, env.workspaceA, fmt.Sprintf(`{"version_id": %q}`, v2.ID)).expect(http.StatusOK)
		env.do(http.MethodPost, base+"/pause", env.editorA.token, env.workspaceA, "").expect(http.StatusOK)
		env.do(http.MethodPost, base+"/resume", env.editorA.token, env.workspaceA, "").expect(http.StatusOK)
		env.do(http.MethodPost, base+"/archive", env.editorA.token, env.workspaceA, "").expect(http.StatusForbidden, "forbidden")
		if got := env.workflowState(workflowID); got != "ACTIVE/2 versions" {
			t.Errorf("state = %s, want ACTIVE/2 versions", got)
		}
	})

	t.Run("owner archives", func(t *testing.T) {
		env.do(http.MethodPost, base+"/archive", env.ownerA.token, env.workspaceA, "").expect(http.StatusOK)
		env.do(http.MethodPost, base+"/versions", env.ownerA.token, env.workspaceA, `{"definition": `+publishableDefinition+`}`).
			expect(http.StatusConflict, "workflow_archived")
	})
}

// TestAPIDisabledUserLosesAccess: deshabilitar una cuenta corta el acceso en
// el request siguiente, aunque su token todavía no haya vencido.
func TestAPIDisabledUserLosesAccess(t *testing.T) {
	env := newAPIEnv(t)
	env.do(http.MethodGet, "/api/v1/workflows", env.editorA.token, env.workspaceA, "").expect(http.StatusOK)

	env.exec(context.Background(), `UPDATE users SET disabled_at = now() WHERE id = $1`, env.editorA.userID)

	env.do(http.MethodGet, "/api/v1/workflows", env.editorA.token, env.workspaceA, "").expect(http.StatusForbidden, "forbidden")
	env.do(http.MethodGet, "/api/v1/auth/me", env.editorA.token, "", "").expect(http.StatusUnauthorized, "invalid_token")
	env.do(http.MethodPost, "/api/v1/auth/token/renew", env.editorA.token, "", "").expect(http.StatusUnauthorized, "invalid_token")
	env.do(http.MethodPost, "/api/v1/auth/login", "", "",
		fmt.Sprintf(`{"email": "editor-a@example.com", "password": %q}`, testPassword)).expect(http.StatusUnauthorized, "invalid_credentials")
}

// TestAPIMeListsOnlyOwnWorkspaces: /auth/me es la fuente de los ids que un
// cliente puede mandar en X-Workspace-ID; no puede incluir ajenos.
func TestAPIMeListsOnlyOwnWorkspaces(t *testing.T) {
	env := newAPIEnv(t)
	var me struct {
		Workspaces []struct {
			ID   string `json:"id"`
			Role string `json:"role"`
		} `json:"workspaces"`
	}
	env.do(http.MethodGet, "/api/v1/auth/me", env.viewerA.token, "", "").expect(http.StatusOK).decode(&me)
	roles := map[string]string{}
	for _, w := range me.Workspaces {
		roles[w.ID] = w.Role
	}
	if len(roles) != 2 || roles[env.workspaceA] != "viewer" {
		t.Errorf("viewer's workspaces = %v, want own workspace + A as viewer", roles)
	}
	if _, ok := roles[env.workspaceB]; ok {
		t.Error("/auth/me lists a workspace the user does not belong to")
	}
}

// TestAPIRejectsUnstorableDefinitions: la config de cada nodo se guarda cruda
// en jsonb. Lo que encoding/json acepta y PostgreSQL rechaza tiene que
// responder 422 con su path, no 500 al insertar, y el mensaje no puede nombrar
// tipos de Go.
func TestAPIRejectsUnstorableDefinitions(t *testing.T) {
	env := newAPIEnv(t)
	const valuePath = "/definition/nodes/1/config/fields/f/value"
	const configPath = "/definition/nodes/1/config"
	for name, tt := range map[string]struct{ literal, path string }{
		"unpaired surrogate escape":     {`"\ud800"`, configPath},
		"invalid UTF-8":                 {"\"\xff\"", configPath},
		"zero with a huge exponent":     {`0e-20000`, valuePath},
		"number beyond float64":         {`1e1000000`, valuePath},
		"number beyond supported range": {`1e1000`, valuePath},
	} {
		t.Run(name, func(t *testing.T) {
			definition := `{"schema_version": "1.0", "nodes": [
				{"id": "trigger_01", "type": "trigger.manual"},
				{"id": "transform_01", "type": "data.transform", "config": {"fields": {"f": {"kind": "literal", "value": ` + tt.literal + `}}}}],
				"edges": [{"id": "e1", "source_node_id": "trigger_01", "source_port": "next", "target_node_id": "transform_01"}]}`
			var body struct {
				Error struct {
					Details []struct{ Code, Path, Message string } `json:"details"`
				} `json:"error"`
			}
			env.do(http.MethodPost, "/api/v1/workflows", env.ownerA.token, env.workspaceA,
				`{"name": "unstorable", "definition": `+definition+`}`).
				expect(http.StatusUnprocessableEntity, "validation_failed").decode(&body)
			if d := body.Error.Details; len(d) != 1 || d[0].Code != "invalid_value" || d[0].Path != tt.path {
				t.Errorf("details = %+v, want one invalid_value at %s", d, tt.path)
			}
			for _, d := range body.Error.Details {
				if strings.Contains(d.Message, "float64") || strings.Contains(d.Message, "Go struct") {
					t.Errorf("message names Go types: %q", d.Message)
				}
			}
		})
	}
}
