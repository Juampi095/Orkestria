# Orkestria

**Intelligent Business Workflow Automation**  
*Automate processes. Orchestrate operations. Stay in control.*

Orkestria is an AI-assisted business workflow automation platform for designing, executing, and monitoring repeatable business processes.

It combines a visual workflow builder, a deterministic execution engine, execution history, and controlled AI capabilities. Users will be able to create workflows manually or generate a draft from natural-language instructions, validate it, and approve it before publication.

> **Project status:** In development. The backend authors workflows and runs them (manually or through a webhook) on a durable PostgreSQL queue, and the web app covers building, publishing and running them and following each execution; the AI nodes and MCP come next. Features described in the product brief are planned unless explicitly marked as implemented.

## Goals

- Demonstrate backend engineering with Go and PostgreSQL.
- Build a visual frontend with React, Vite, and TypeScript.
- Implement a focused workflow engine with durable execution state and bounded workers.
- Integrate LLM capabilities through a provider abstraction.
- Expose selected capabilities through a local MCP server.
- Maintain automated tests, Docker-based development, and GitHub Actions CI.
- Keep public demonstrations safe and free from paid API consumption.

## Technology stack

| Area | Technology |
|---|---|
| Backend | Go |
| Frontend | React, Vite, TypeScript |
| Database | PostgreSQL |
| Workflow editor | React Flow |
| AI providers | Gemini API for controlled local experiments, optional Ollama, MockAIProvider |
| Agent interoperability | Model Context Protocol (MCP), local STDIO transport for MVP |
| Local environment | Docker, Docker Compose |
| CI | GitHub Actions |

Exact dependency versions and implementation choices must follow the architecture specification and be recorded during implementation.

## Repository structure

```text
orkestria/
├── CLAUDE.md                         # Permanent project instructions for AI-assisted work
├── README.md
├── docs/
│   ├── api/
│   │   └── openapi.yaml              # REST API contract, checked against the router by a test
│   ├── product/
│   │   └── product-brief.md
│   ├── architecture/
│   │   ├── architecture-spec.md
│   │   └── decisions/                # ADRs that extend or clarify the spec
│   └── prompts/
│       ├── backend-prompt.md
│       └── frontend-prompt.md
├── backend/                          # Go API
│   ├── cmd/api/                      # API entry point and wiring
│   ├── cmd/migrate/                  # Schema migration command (up, down, status)
│   ├── cmd/bootstrap/                # Creates an owner account with its workspace
│   ├── internal/domain/workflow/     # Workflow lifecycle, versions, graph validation, expression evaluation
│   ├── internal/domain/execution/    # Execution, node and job states; node errors and retry policy
│   ├── internal/domain/identity/     # Users, workspaces, roles and permissions
│   ├── internal/application/authoring/ # Workflow authoring use cases and authorization
│   ├── internal/application/auth/    # Login, token renewal, current user, owner bootstrap
│   ├── internal/application/execution/ # Execution use cases and the node processing engine
│   ├── internal/adapters/security/   # Argon2id password hashing and JWT signing
│   ├── internal/platform/ids/        # UUID and random token generation
│   ├── internal/platform/config/     # Environment configuration
│   ├── internal/adapters/httpapi/    # HTTP router, handlers, middleware, server lifecycle
│   ├── internal/adapters/postgres/   # PostgreSQL connection, migrations, repositories and the durable job queue
│   ├── internal/adapters/worker/     # Execution worker runtime: job loops, lease reaper, graceful shutdown
│   └── Dockerfile
├── frontend/                         # React + Vite + TypeScript app
│   ├── public/                       # Static files (favicon)
│   └── src/                          # app (routes, styles), api (client, generated types), features, components, lib
├── .github/
│   ├── PULL_REQUEST_TEMPLATE.md
│   ├── dependabot.yml                # Monthly grouped dependency updates
│   └── workflows/ci.yml
├── docker-compose.yml                # Local PostgreSQL + migrations + API
├── .env.example
└── Makefile
```

The Backend and Frontend are separate applications inside one monorepo. Their code, dependencies, and build processes remain separate while sharing product and architecture documentation.

## Documentation

- [Product Brief](docs/product/product-brief.md): product vision, target users, value proposition, MVP scope, user journey, and success criteria.
- [Architecture Specification](docs/architecture/architecture-spec.md): architecture decisions, domain model, workflow graph rules, node contracts, execution semantics, persistence, APIs, security, MCP, and implementation milestones.
- [Architecture Decision Records](docs/architecture/decisions/): decisions taken during implementation that extend or clarify the spec.
- [OpenAPI contract](docs/api/openapi.yaml): the implemented REST API.
- [Backend Prompt](docs/prompts/backend-prompt.md): individual workflow for backend engineering tasks.
- [Frontend Prompt](docs/prompts/frontend-prompt.md): individual workflow for frontend engineering tasks.
- [Pull Request Template](.github/PULL_REQUEST_TEMPLATE.md): problem, solution, validation, and risk summary for each PR.

## Primary demonstration scenario

The MVP's reference scenario is lead intake and routing:

1. Receive a request through a webhook.
2. Validate required fields.
3. Classify the inquiry using a configured AI node.
4. Route it through a condition.
5. Send the result to a controlled endpoint.
6. Store an inspectable execution history.

The public demo will use fictional data, fixed sample workflows, controlled endpoints, and mock AI responses. It will not expose the developer's paid API credentials or arbitrary outbound HTTP execution.

## Local development

> The backend exposes authentication, workflow authoring (create, version, publish, pause, resume, archive) and execution (manual runs, webhooks, history, cancellation) over HTTP. Workflows can use the manual and webhook triggers, `data.transform`, `logic.condition`, `action.http`, and `ai.classify` and `ai.extract` with simulated (mock) answers by default or, for local development, the Gemini API; workflow drafts and MCP come later in Milestone 4. The frontend covers sign-in, workspace selection, the workflow dashboard, the visual editor, webhook setup, manual runs and the execution history with its timeline.

### Prerequisites

- Docker with Docker Compose
- Go 1.27+
- golangci-lint v2.16.0, the version pinned in CI (`go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0`)
- Node.js 26+ (see `frontend/.nvmrc`)
- GNU Make and a POSIX shell (on Windows, Git Bash)

### Quick start

```bash
cp .env.example .env        # local development values; .env is git-ignored
# set JWT_SIGNING_KEY in .env, e.g. with the output of: openssl rand -base64 48
make up                     # builds the backend image, starts PostgreSQL, applies migrations, starts the API
curl http://localhost:8080/healthz   # {"status":"ok"}    — process is alive
curl http://localhost:8080/readyz    # {"status":"ready"} — PostgreSQL is reachable
make down
```

Frontend:

```bash
make frontend-install
make db-bootstrap EMAIL=ana@example.com WORKSPACE=Acme   # an account to sign in with
make frontend-dev           # http://localhost:5173; forwards /api to the API on API_PORT (default 8080)
```

Run the API outside Docker (PostgreSQL still from Compose):

```bash
docker compose up -d postgres
make db-migrate
make backend-run
```

### Common commands

| Command | Purpose |
|---|---|
| `make help` | List all commands |
| `make check` | Run every CI check locally (Go format, vet, golangci-lint, tests, build; frontend format, lint, typecheck, tests, build; OpenAPI lint and generated types) |
| `make backend-test` | Go unit tests (integration tests skip without a database) |
| `make backend-test-integration` | Go tests including PostgreSQL integration, using `DATABASE_URL` from `.env` |
| `make frontend-test` | Frontend tests with Vitest |
| `make openapi-lint` | Validate `docs/api/openapi.yaml` with Redocly (`redocly.yaml`; exceptions in `.redocly.lint-ignore.yaml`) |
| `make openapi-types` | Regenerate the frontend's API types (`frontend/src/api/schema.gen.ts`) after changing the contract; CI fails if they are out of date |
| `make db-migrate` / `make db-rollback` / `make db-status` | Apply pending migrations / roll back the last one / list their state (uses `DATABASE_URL`) |
| `make db-bootstrap EMAIL=... WORKSPACE=...` | Create an owner account with its workspace; prompts for the password (uses `DATABASE_URL`) |

### Creating an account

There is no public sign-up in the MVP. The `bootstrap` command creates a user, a new workspace and the owner membership in a single transaction. It never modifies an existing account: if the email is already registered it fails and changes nothing.

The password is read from standard input, never from a flag (flags end up in shell history and the process list). In a terminal it is asked twice without echo; when piped, the first line is used. It must be 12 to 128 characters.

```bash
# Local Go toolchain, against DATABASE_URL from .env
make db-bootstrap EMAIL=ana@example.com WORKSPACE="Acme"

# Inside Docker, with the Compose stack
docker compose run --rm --entrypoint /bootstrap api -email ana@example.com -workspace "Acme"
```

On success it logs the new `user_id` and `workspace_id`.

**Git Bash on Windows:** it rewrites arguments that start with `/` into Windows paths, so `--entrypoint /bootstrap` breaks. Prefix the Docker command with `MSYS_NO_PATHCONV=1`. Depending on its configuration, Git Bash's own window (mintty) may not be detected as a terminal: if the password is not asked twice, it is being read as a visible line. Use Windows Terminal or the VS Code terminal to type it hidden.

### Using the API

The contract is [docs/api/openapi.yaml](docs/api/openapi.yaml), and [ADR-013](docs/architecture/decisions/ADR-013-access-tokens-workspace-selection-and-api-conventions.md) explains its conventions. A typical session, after `make up` and creating an account:

```bash
API=http://localhost:8080/api/v1

# 1. Log in: returns a 30-minute token (renew it with POST /auth/token/renew, up to 8 hours)
TOKEN=$(curl -s -X POST $API/auth/login \
  -d '{"email":"ana@example.com","password":"<your password>"}' | jq -r .access_token)

# 2. Find your workspace id
curl -s $API/auth/me -H "Authorization: Bearer $TOKEN"
WS=<workspace id from /auth/me>

# 3. Workspace-scoped calls send X-Workspace-ID
curl -s -X POST $API/workflows -H "Authorization: Bearer $TOKEN" -H "X-Workspace-ID: $WS" -d '{
  "name": "Lead routing",
  "definition": {"schema_version": "1.0",
    "nodes": [{"id": "trigger_01", "type": "trigger.manual"}], "edges": []}}'

curl -s "$API/workflows?limit=20" -H "Authorization: Bearer $TOKEN" -H "X-Workspace-ID: $WS"
```

- Saving a version only checks structure; publishing (`POST /workflows/{id}/publish` with `{"version_id": "..."}`) runs the full validation ([ADR-012](docs/architecture/decisions/ADR-012-workflow-validation-levels-and-paused-publish.md)).
- Errors share one envelope: `{"error": {"code", "message", "request_id", "details"}}`. Branch on `code`; `request_id` matches the `X-Request-ID` header and the server logs.
- Lists return `{"items": [...], "next_cursor": ...}`. Pass `next_cursor` back as `?cursor=` until it is `null`.
- Roles: viewers read workflows and executions; editors also create, save, publish, pause, resume, run, cancel and see or rotate the webhook; only owners archive.

### Running workflows

Executions are asynchronous: starting one answers `202` with its id, and a worker inside the API process runs it node by node from a durable queue in PostgreSQL ([ADR-014](docs/architecture/decisions/ADR-014-durable-execution-queue-and-webhooks.md)). Continuing the session above:

```bash
H=(-H "Authorization: Bearer $TOKEN" -H "X-Workspace-ID: $WS")

# 1. A workflow that normalizes an email: manual trigger -> transform
WF=$(curl -s -X POST $API/workflows "${H[@]}" -d '{
  "name": "Normalize email",
  "definition": {"schema_version": "1.0",
    "nodes": [
      {"id": "trigger_01", "type": "trigger.manual"},
      {"id": "transform_01", "type": "data.transform", "config": {"fields": {"email":
        {"kind": "operation", "name": "lowercase", "args": [
          {"kind": "reference", "node_id": "trigger_01", "path": "/payload/email"}]}}}}],
    "edges": [{"id": "e1", "source_node_id": "trigger_01", "source_port": "next", "target_node_id": "transform_01"}]}}')
WF_ID=$(echo "$WF" | jq -r .workflow.id)
curl -s -X POST $API/workflows/$WF_ID/publish "${H[@]}" -d "{\"version_id\": \"$(echo "$WF" | jq -r .version.id)\"}"

# 2. Run it: 202 {"execution_id": ...}
EXEC=$(curl -s -X POST $API/workflows/$WF_ID/executions "${H[@]}" \
  -d '{"payload": {"email": "Ana@Example.COM"}}' | jq -r .execution_id)

# 3. Follow it: status and final output, the nodes in order, the event timeline
curl -s $API/executions/$EXEC "${H[@]}"          # "status": "SUCCEEDED", "final_output": {"email": "ana@example.com"}
curl -s $API/executions/$EXEC/nodes "${H[@]}"
curl -s $API/executions/$EXEC/events "${H[@]}"
curl -s "$API/executions?workflow_id=$WF_ID&status=SUCCEEDED" "${H[@]}"
curl -s -X POST $API/executions/$EXEC/cancel "${H[@]}"   # 409 execution_finished: it already ended
```

To start a workflow from another system, give it a `trigger.webhook` trigger instead, publish it and create its endpoint. The secret is shown only once: rotating it (calling the same endpoint again) keeps the URL and retires the old secret.

```bash
# HOOK_WF_ID: a published workflow like the one above, with "type": "trigger.webhook"
# in trigger_01 and the reference path "/body/email"
HOOK=$(curl -s -X POST $API/workflows/$HOOK_WF_ID/webhook "${H[@]}")   # {"public_id", "path", "secret", ...}
HOOK_PATH=$(echo "$HOOK" | jq -r .path); SECRET=$(echo "$HOOK" | jq -r .secret)

# No token: the secret authenticates. 202 the first time; 200 with the same
# execution_id when the Idempotency-Key repeats (a client retry).
curl -s -i -X POST "http://localhost:8080$HOOK_PATH?source=crm" \
  -H "X-Orkestria-Webhook-Secret: $SECRET" -H "Idempotency-Key: lead-1001" \
  -H "Content-Type: application/json" -d '{"email": "Ana@Example.COM"}'
```

- The trigger's output is `{"body", "query", "headers", "received_at"}`: the JSON body, the query (first value per key) and only the `Content-Type` and `User-Agent` headers. Reference them as `/body/email`, `/query/source`.
- An unknown endpoint and a wrong or missing secret both answer `404 webhook_not_found`. Each client IP may send a burst of 60 requests, then 1 per second (`429` with `Retry-After`).
- Only `ACTIVE` workflows run (`409 workflow_not_active`); a run that started before a pause finishes. Executions are at-least-once: after a worker crash a node may run again, so design side effects to tolerate it.

#### Calling other services: `action.http`

An `action.http` node sends a request and passes `{status_code, headers, body}` to the next node. Every attempt carries an `Idempotency-Key` header with the node execution id, the same on retries, so the receiving service can recognize a repeat.

- Only public addresses on ports 80, 443, 8080 and 8443 can be called; loopback, private networks and cloud metadata addresses are blocked after DNS resolution (`http_destination_blocked`). To call a mock service during development, list its range in `HTTP_EGRESS_ALLOWED_CIDRS`.
- Credentials cannot be stored in a workflow yet: headers or query parameters that look like one (`Authorization`, `X-Api-Key`, `?token=`) are rejected when you publish. Encrypted connections come in Milestone 3.5.
- `GET`, `PUT` and `DELETE` are retried on network errors, timeouts and `408`/`429`/`502`/`503`/`504`; `POST` and `PATCH` never are. Redirects are not followed. A `GET` cannot have a body (rejected when you publish). A non-`2xx` response fails the node, and its error shows the status and the first 256 bytes of the body.
- Cancelling the execution interrupts a request in flight within about 2 seconds.

The full rules are in the [Architecture Specification](docs/architecture/architecture-spec.md#milestone-3-2026-12-22).

### Database migrations

Schema changes are versioned SQL files in `backend/internal/adapters/postgres/migrations/`, applied with [goose](https://github.com/pressly/goose) and embedded in the backend binary. Each migration runs in its own transaction, and a PostgreSQL advisory lock prevents two processes from migrating at once.

- Migrations run as a separate step (`/migrate up`), never inside the API. In Compose, the `migrate` service runs before the API starts.
- New migration: add `NNNNN_short_description.sql` with the next sequential number, containing `-- +goose Up` and `-- +goose Down` sections. The Down section must undo the Up section exactly.
- Integration tests create a throwaway database per test, so running them never touches your development data.

### Environment variables

| Variable | Default | Description |
|---|---|---|
| `DATABASE_URL` | — (required) | PostgreSQL connection string for the API. Never logged. |
| `HTTP_ADDR` | `:8080` | API listen address |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` (JSON logs) |
| `SHUTDOWN_TIMEOUT` | `10s` | Grace period for in-flight requests and execution jobs on shutdown |
| `WORKER_CONCURRENCY` | `2` | Execution workers inside the API process (0–8). `0` turns the worker off, for example to run API-only instances |
| `HTTP_EGRESS_ALLOWED_CIDRS` | — (none) | Comma-separated non-public CIDR ranges that `action.http` nodes may call, for development (for example a mock service on the Compose network). Ports stay limited to 80, 443, 8080 and 8443; `/0` ranges are rejected, and the API logs a warning at startup when any range is set |
| `AI_PROVIDER` | `mock` | Who answers the `ai.*` nodes: `mock` (simulated, offline) or `gemini` (local development only; the API logs a warning at startup) |
| `GEMINI_API_KEY` | — (required with `gemini`) | Gemini API key. Never logged, and never set in a public deployment |
| `GEMINI_MODEL` | `gemini-3.5-flash-lite` | Gemini model that answers |
| `JWT_SIGNING_KEY` | — (required by the API) | HMAC key that signs access tokens; at least 32 random bytes. Never logged. Not needed by `migrate` or `bootstrap` |
| `AUTH_TOKEN_TTL` | `30m` | Lifetime of each access token |
| `AUTH_MAX_SESSION` | `8h` | Maximum time since login; after it, renewing fails and the user must log in again |
| `POSTGRES_PASSWORD` | — (required) | Local Compose database password. Compose refuses to start without it; set it in `.env` |
| `POSTGRES_USER` / `POSTGRES_DB` | `orkestria` | Local Compose database user and name |
| `POSTGRES_PORT` / `API_PORT` | `5432` / `8080` | Host ports published by Compose (bound to `127.0.0.1`) |

**Port 5432 already in use?** If a local PostgreSQL is installed, set `POSTGRES_PORT=5433` in `.env` and update the port in `DATABASE_URL`.

### Health endpoints

- `GET /healthz` — liveness: the process is running. Does not check dependencies.
- `GET /readyz` — readiness: returns `503 {"status":"not_ready"}` while PostgreSQL is unreachable and recovers automatically when it is back.

## Cost and credential policy

- No paid API credentials are used by the public demo.
- `MockAIProvider` is the default provider for public demonstrations and automated tests.
- Gemini API may be used only for controlled local development while respecting the provider's current Free Tier limits and terms. On the Free Tier, Google may use the content sent to it and human reviewers may read it: use fictional data only.
- Ollama is an optional local alternative and is not a hardware prerequisite.
- API keys and encryption keys must remain outside source control and browser bundles.

## Current implementation milestones

See the [Architecture Specification](docs/architecture/architecture-spec.md#15-implementation-order) for the complete milestone plan. Milestones 0 (repository foundation) and 1 (domain and workflow authoring) are complete. Milestone 1.5 (authentication and the workflow API, see [ADR-011](docs/architecture/decisions/ADR-011-defer-authentication-from-m1.md)) is complete. Milestone 2 (execution engine: durable queue, worker, manual and webhook triggers, transform and condition nodes, execution history and cancellation, see [ADR-014](docs/architecture/decisions/ADR-014-durable-execution-queue-and-webhooks.md)) is complete. Milestone 3 (HTTP integration and the visual editor) is in progress: the SSRF-safe `action.http` node is implemented; the frontend covers authoring, running and following workflows, and its final review is pending.

## License

No license has been granted at this stage. The repository is public for portfolio review, but public visibility alone does not grant general permission to reuse, redistribute, or create derivative works. A license may be added later if the project is intentionally released as open source.
