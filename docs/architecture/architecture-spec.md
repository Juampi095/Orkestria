# Orkestria — Architecture & Implementation Specification v1.0

**Product:** AI-assisted Business Workflow Automation Platform  
**Status:** MVP design baseline — ready for implementation
**Repository:** `orkestria` (single monorepo)
**Document role:** Technical source of truth for architecture and implementation constraints  
**Backend:** Go  
**Frontend:** React + Vite + TypeScript  
**Persistence:** PostgreSQL  
**Architecture:** Modular monolith, hexagonal boundaries  
**MVP execution model:** Sequential DAG traversal, durable PostgreSQL job queue, concurrent workers across separate executions

---

## 0. Product boundary

Orkestria is a portfolio-grade, demonstrable platform for designing, executing and monitoring business workflows. Users create workflows visually or ask an AI assistant to draft one. A deterministic engine validates and executes the resulting workflow. AI may classify or extract information inside explicitly configured nodes; it does not autonomously publish workflows or execute arbitrary code.

Orkestria is **not** a clone of n8n, Zapier or Make. The MVP focuses on a smaller, well-engineered workflow engine, a useful visual builder, reliable execution history and controlled AI/MCP integration.

### Primary demo scenario

A business receives a lead through a webhook. Orkestria validates required data, classifies the message using an AI node, routes it through a condition, sends data to a controlled HTTP endpoint and records the complete execution history.

### MVP non-goals

- Hundreds of native integrations.
- Arbitrary JavaScript, Python, shell or user code execution.
- Cycles, loops, joins, parallel branches inside one workflow or subworkflows.
- Fully autonomous agents.
- Billing, subscriptions or commercial multi-tenancy administration.
- Production-grade high availability.
- Publicly exposed paid LLM credentials.

---

## 1. Architecture decisions (baseline)

| ID | Decision | Reason |
|---|---|---|
| ADR-001 | Modular monolith with hexagonal boundaries | Strong separation without microservice operations overhead. |
| ADR-002 | PostgreSQL is the system of record and MVP job queue | Avoid Redis and additional hosting costs initially. |
| ADR-003 | Workflow definitions are immutable, numbered versions | An execution always refers to the exact definition it used. |
| ADR-004 | MVP workflows are DAGs with one trigger and no joins/cycles | Predictable validation and execution semantics. |
| ADR-005 | One node at a time per execution; multiple executions can run concurrently | Easier consistency, recovery and debugging. |
| ADR-006 | At-least-once job processing with idempotency controls | Exactly-once external side effects cannot be guaranteed. |
| ADR-007 | LLM access goes through an AIProvider port | Gemini, Ollama and Mock can be swapped without changing domain logic. |
| ADR-008 | MCP uses the official Go SDK and stdio transport for MVP | Local Claude Desktop integration without exposing a public MCP endpoint. |
| ADR-009 | No public demo request may spend the owner's API credits | Public demo uses MockAIProvider and controlled sample workflows. |
| ADR-010 | HTTP action uses an egress adapter with SSRF protections | User-configurable HTTP requests are a security boundary. |

These decisions are the MVP baseline. Changes require a short Architecture Decision Record (ADR) explaining the reason and impact.

---

## 2. Domain model

### 2.1 Workspace

A workspace is the tenant/security boundary. All business data belongs to exactly one workspace. MVP supports a simple workspace with owner/editor/viewer roles; it does not implement enterprise organization hierarchies.

### 2.2 Workflow

A workflow is the named automation container. It owns immutable versions and may point to one published version. Lifecycle states:

- `DRAFT`: no published version yet.
- `ACTIVE`: a published version exists and new executions are accepted.
- `PAUSED`: published version is retained, but new executions are rejected.
- `ARCHIVED`: read-only; new executions are rejected.

Allowed lifecycle transitions:

- Create -> `DRAFT`.
- `DRAFT` -> `ACTIVE` by publishing a version.
- `ACTIVE` -> `PAUSED`.
- `PAUSED` -> `ACTIVE`.
- `DRAFT`, `ACTIVE` or `PAUSED` -> `ARCHIVED`.
- Archived workflows cannot be reactivated in MVP.

Pausing or archiving prevents new runs; existing executions continue unless explicitly cancelled.

### 2.3 WorkflowVersion

A saved workflow definition is an immutable snapshot with a monotonically increasing `version_number`. Saving edits creates a new version. Publishing changes the workflow's `published_version_id` pointer; it does not mutate a version. Existing executions keep their original `workflow_version_id`.

### 2.4 NodeDefinition

A node is one typed step in a versioned graph. It has:

- Stable `id` unique inside the version.
- `type` such as `action.http` or `ai.classify`.
- `config` validated by the node registry.
- `position` for editor layout only; never used by the engine.

The node registry is the source of truth for supported types, configuration validation, input/output contracts and execution behavior.

### 2.5 EdgeDefinition

An edge connects one node output port to another node input. It has `source_node_id`, `source_port` and `target_node_id`. Every non-trigger node has at most one incoming edge in MVP. Condition nodes expose `true` and `false` ports; all other nodes expose `next`.

### 2.6 WorkflowExecution

A concrete run of a specific immutable version. It stores trigger type/input, lifecycle status, timestamps and final output. It must not read the current workflow definition after it starts; it uses the referenced version snapshot.

### 2.7 NodeExecution

One reached node during one workflow execution. It stores node id/type, status, input/output, error details, attempt count and timestamps. Because MVP has no loops, `(execution_id, node_id)` is unique.

### 2.8 ExecutionJob

A durable queue item for a NodeExecution. PostgreSQL stores availability, status and worker lease. Jobs are claimed with transactional row locking (`FOR UPDATE SKIP LOCKED`).

### 2.9 ExecutionEvent

Append-only event/audit record describing execution lifecycle changes, node transitions, retries, failures and cancellation.

### 2.10 Connection

A workspace-scoped integration credential. Workflow node configuration references a `connection_id`; it never stores secret values. Credentials are encrypted at rest and redacted from logs and API responses.

### 2.11 MCP token

A personal access token for a local MCP client. Only a hash is stored. Tokens have explicit scopes, expiry and revocation.

---

## 3. Workflow graph rules and schema

### 3.1 Graph constraints

MVP limits:

- Exactly one trigger node per workflow.
- Trigger node has no incoming edge and is the graph root.
- Maximum 25 nodes and 30 edges per version.
- No cycles (DAG only).
- All nodes must be reachable from the trigger.
- Each node may have at most one incoming edge; joins are not supported.
- Non-condition nodes have zero or one outgoing edge through `next`.
- Condition nodes have exactly two outgoing edges: one `true`, one `false`.
- A branch may terminate without a further node.
- No arbitrary code/script node.

References may only point to outputs of ancestor nodes on the same path. A reference to an unexecuted or sibling-branch node is invalid. The validator checks ancestry at publish time; runtime resolution still checks availability and type.

### 3.2 Definition envelope

```json
{
  "schema_version": "1.0",
  "nodes": [
    {
      "id": "trigger_01",
      "type": "trigger.webhook",
      "config": {},
      "position": { "x": 80, "y": 120 }
    },
    {
      "id": "classify_01",
      "type": "ai.classify",
      "config": {
        "input": {
          "kind": "reference",
          "node_id": "trigger_01",
          "path": "/body/message"
        },
        "categories": ["sales", "support"]
      },
      "position": { "x": 360, "y": 120 }
    }
  ],
  "edges": [
    {
      "id": "edge_01",
      "source_node_id": "trigger_01",
      "source_port": "next",
      "target_node_id": "classify_01"
    }
  ]
}
```

`position` is editor metadata. The backend may preserve it, but it must not affect graph execution.

### 3.3 Safe ValueExpression

No `eval`, JavaScript, templates with arbitrary expressions, or generated code. Dynamic values use a constrained expression AST:

```json
{ "kind": "literal", "value": "hello" }
{ "kind": "reference", "node_id": "trigger_01", "path": "/body/email" }
{ "kind": "operation", "name": "lowercase", "args": [
    { "kind": "reference", "node_id": "trigger_01", "path": "/body/email" }
] }
```

Supported operations in MVP: `trim`, `lowercase`, `uppercase`, `to_string`, `to_number`, `concat`. Maximum expression depth: 5. Any other operation is rejected.

References use JSON Pointer paths (RFC 6901 style), not free-form code. The resolver only reads outputs of nodes that completed successfully on the current execution path.

---

## 4. Node contracts

Every node runner receives an execution context and resolved inputs, then returns a JSON object plus an output port. Runners do not own HTTP routing, authentication or database transactions. They use injected ports/adapters for external services.

### 4.1 Common behavior

- Each node type has a config schema and a declared output schema.
- Inputs are resolved before calling the runner.
- Output must be valid JSON and pass the node's output validation.
- Errors are typed as validation, permanent, retryable or cancelled.
- Secrets are referenced by `connection_id`, never embedded in node config.
- Logs redact authorization headers, tokens, passwords and configured secret fields.

### 4.2 `trigger.manual`

Config: empty.  
Trigger input: JSON payload supplied by authenticated manual execution endpoint.  
Output: `{ "payload": <input>, "trigger_type": "manual", "received_at": "RFC3339" }`.  
Outgoing port: `next`.

### 4.3 `trigger.webhook`

Config: empty; endpoint and secret are managed outside the immutable graph in `workflow_webhook_endpoints`.  
Input: HTTP request with maximum 256 KiB body.  
Authentication: `X-Orkestria-Webhook-Secret` checked against a stored SHA-256 hash using constant-time comparison.  
Optional deduplication: `Idempotency-Key`; duplicate key for the same endpoint returns the original execution.  
Output: `{ "body": <JSON>, "query": <allowlisted query>, "headers": <allowlisted non-sensitive headers>, "received_at": "RFC3339" }`.  
Outgoing port: `next`.

### 4.4 `action.http`

Config:

- `method`: `GET`, `POST`, `PUT`, `PATCH` or `DELETE`.
- `url`: static URL; dynamic URL expressions are not supported in MVP.
- `headers`: non-sensitive static values or ValueExpressions.
- `body`: optional JSON/ValueExpression.
- `connection_id`: optional reference to encrypted credentials.
- `timeout_ms`: default 10,000; hard maximum 15,000.
- `retry_policy`: optional bounded override.

Output: `{ "status_code": number, "headers": <allowlisted response headers>, "body": <bounded parsed JSON/text> }`.  
Response body limit: 1 MiB. Redirects are disabled by default; if enabled later, each hop must pass egress validation.  
Retry only network errors, 429 and selected 5xx responses. POST is not retried unless an explicit idempotency strategy is configured.  
Production egress blocks loopback, private, link-local, metadata and reserved IP ranges; DNS results are checked and rechecked to mitigate DNS rebinding. Public demo only allows configured test endpoints.

### 4.5 `data.transform`

Config: `fields`, a map of output field names to ValueExpressions.  
Output: JSON object containing the mapped fields.  
Only the safe ValueExpression operations defined above are available; no scripting.

### 4.6 `logic.condition`

Config:

- `left`: ValueExpression.
- `operator`: `equals`, `not_equals`, `contains`, `greater_than`, `greater_or_equal`, `less_than`, `less_or_equal`, `exists`, `not_exists`.
- `right`: required except for `exists`/`not_exists`.

Output: `{ "matched": true|false }`.  
Output port: exactly one of `true` or `false`.  
Type-incompatible comparisons produce validation/permanent errors; they do not silently coerce arbitrary values.

### 4.7 `ai.classify`

Config:

- `input`: ValueExpression resolving to text or JSON serializable content.
- `categories`: 2–10 unique allowed category strings.
- `instruction`: optional short task instruction.

Output: `{ "category": string, "confidence": number, "rationale": string }`.  
The returned category must match one of the configured categories; confidence must be in `[0,1]`. Invalid structured output fails the node. A downstream condition can route low-confidence results to human review. The LLM never chooses an arbitrary workflow branch itself.

### 4.8 `ai.extract`

Config:

- `input`: ValueExpression.
- `fields`: list of `{ name, type, description, required }`, with type limited to `string`, `number`, `boolean` in MVP.

Output: `{ "data": <validated object>, "missing_fields": [string] }`.  
Output must validate against a schema built from the configured fields. Missing required data is reported; it is not fabricated.

### 4.9 Retry defaults

`max_attempts` means total attempts, including the initial attempt. Default: 3. Exponential backoff with jitter; default initial delay 1 second, maximum delay 30 seconds. Maximum override: 3 attempts. Retry only typed transient errors. Invalid node config, invalid model output, authentication errors and most 4xx responses are permanent failures.

---

## 5. Execution lifecycle and worker semantics

### 5.1 WorkflowExecution states

- `QUEUED`
- `RUNNING`
- `CANCEL_REQUESTED`
- `SUCCEEDED`
- `FAILED`
- `CANCELLED`

Transitions:

- `QUEUED -> RUNNING` when a worker starts the trigger node.
- `RUNNING -> SUCCEEDED` when the selected path reaches a terminal node successfully.
- `RUNNING -> FAILED` when a permanent/exhausted node failure occurs.
- `QUEUED -> CANCELLED` when cancelled before work starts.
- `RUNNING -> CANCEL_REQUESTED -> CANCELLED` for cooperative cancellation between nodes or via context cancellation for an in-flight node.
- Terminal states cannot transition again.

### 5.2 NodeExecution states

- `QUEUED`
- `RUNNING`
- `RETRY_WAIT`
- `SUCCEEDED`
- `FAILED`
- `CANCELLED`

A node execution is created only when its path is selected. Nodes on the unselected condition branch are not created and are not marked as failed/skipped.

### 5.3 ExecutionJob states

- `QUEUED`
- `RUNNING`
- `COMPLETED`
- `DEAD`

A job has a worker lease (`locked_by`, `locked_until`). Expired running leases can be reclaimed. A unique constraint on `node_execution_id` prevents duplicate job records for one node execution; retries reuse the same job row.

### 5.4 Worker algorithm

1. Claim one eligible job in a short transaction using `FOR UPDATE SKIP LOCKED`.
2. Set job `RUNNING`, set lease, increment attempts, set NodeExecution `RUNNING`; transition WorkflowExecution from `QUEUED` to `RUNNING` if needed.
3. Commit before calling external services.
4. Resolve inputs from successful ancestor NodeExecution outputs.
5. Execute the node outside the DB transaction with context timeout.
6. In a new transaction, persist result/event and mark job complete.
7. Select the outgoing edge (`next`, `true` or `false`). If present, atomically create the next NodeExecution and ExecutionJob. If absent, mark WorkflowExecution `SUCCEEDED`.
8. On retryable failure, set NodeExecution `RETRY_WAIT`, job `QUEUED`, and future `available_at`; on exhausted/permanent failure mark node/job/workflow failed.
9. A background reaper finds expired leases and returns eligible jobs to `QUEUED` or marks them dead according to policy.

Workers must use bounded concurrency. Initial local configuration: 2 workers, configurable by environment and capped in the public demo.

### 5.5 Delivery guarantee and idempotency

The queue is at-least-once. A worker may perform an external side effect and crash before persisting success; the same node may run again after lease expiry. Exactly-once external execution is not promised.

Orkestria provides a stable idempotency key per NodeExecution and may pass it to external services when configured. Users are warned that non-idempotent HTTP POST operations can be repeated after ambiguous failures. The engine must never claim exactly-once semantics.

### 5.6 Runtime limits

- Maximum workflow nodes: 25.
- Maximum edges: 30.
- Maximum workflow runtime: 10 minutes.
- Default HTTP node timeout: 10 seconds; hard max 15 seconds.
- AI node timeout: 25 seconds, below the 30-second node deadline (§17, Milestone 4).
- Maximum webhook body: 256 KiB.
- Maximum HTTP response body: 1 MiB.
- Maximum expression depth: 5.
- Maximum AI categories: 10.
- Maximum worker concurrency in demo: 2.

All limits are configurable from server settings but cannot be raised by public demo users.

---

## 6. Persistence model

Use UUID primary keys. Use `timestamptz` for all timestamps and UTC in storage. Use JSONB only for workflow definition/config, trigger payloads, node inputs/outputs and event payloads where the shape is variable. Relational identity and ownership remain in normal columns.

### 6.1 Tables

**users**
- `id`, `email` (unique, normalized), `password_hash`, `created_at`, `updated_at`, `disabled_at`.

**workspaces**
- `id`, `name`, `created_at`.

**workspace_members**
- `workspace_id`, `user_id`, `role` (`owner`, `editor`, `viewer`), `created_at`; composite unique/PK.

**workflows**
- `id`, `workspace_id`, `name`, `description`, `status`, `published_version_id` nullable, `created_by`, `created_at`, `updated_at`.

**workflow_versions**
- `id`, `workflow_id`, `version_number`, `schema_version`, `definition` JSONB, `created_by`, `created_at`, `published_at` nullable; unique `(workflow_id, version_number)`.

**workflow_webhook_endpoints**
- `id`, `workspace_id`, `workflow_id` unique, `public_id` unique, `secret_hash`, `enabled`, `created_at`, `updated_at`. *(Implemented without `trigger_node_id`: the published version's trigger is used when a request arrives ([ADR-014](decisions/ADR-014-durable-execution-queue-and-webhooks.md)).)*

**connections**
- `id`, `workspace_id`, `name`, `provider`, `auth_type`, `encrypted_payload` BYTEA, `key_version`, `created_by`, `created_at`, `updated_at`.

**workflow_executions**
- `id`, `workspace_id`, `workflow_id`, `workflow_version_id`, `webhook_endpoint_id` nullable, `trigger_type`, `status`, `trigger_payload` JSONB, `final_output` JSONB nullable, `idempotency_key` nullable, `created_at`, `started_at` nullable, `finished_at` nullable, `cancel_requested_at` nullable.

**node_executions**
- `id`, `execution_id`, `node_id`, `node_type`, `status`, `attempt_count`, `input_data` JSONB, `output_data` JSONB nullable, `error_data` JSONB nullable, `created_at`, `started_at` nullable, `finished_at` nullable; unique `(execution_id, node_id)`.

**execution_jobs**
- `id`, `node_execution_id` unique, `status`, `available_at`, `locked_by` nullable, `locked_until` nullable, `attempt_count`, `last_error` JSONB nullable, `created_at`, `updated_at`.

**execution_events**
- `id`, `execution_id`, `node_execution_id` nullable, `event_type`, `payload` JSONB, `occurred_at`; append-only.

**mcp_tokens**
- `id`, `workspace_id`, `name`, `token_hash`, `scopes` text array/JSONB, `expires_at`, `revoked_at` nullable, `created_at`, `last_used_at` nullable.

**auth_sessions** (optional only if refresh sessions are implemented; do not add unless required)
- Not required for MVP if short-lived bearer JWT is used.

### 6.2 Important constraints and indexes

- Unique normalized email.
- Unique `(workspace_id, user_id)` membership.
- Unique `(workflow_id, version_number)`.
- Unique `(execution_id, node_id)`.
- Unique `execution_jobs.node_execution_id`.
- Partial unique idempotency index for webhook executions on `(webhook_endpoint_id, idempotency_key)` when both are non-null.
- Index queue on `(status, available_at)` and lease on `(status, locked_until)`. *(Implemented as partial indexes on `available_at` for `QUEUED` and `locked_until` for `RUNNING`.)*
- Index executions by `(workspace_id, created_at DESC)` and `(workflow_id, created_at DESC)`. *(Both with `id DESC` appended for keyset pagination.)*
- Index node executions by `(execution_id, created_at)`. *(Implemented on `(execution_id, sequence)`: see below.)*
- Index execution events by `(execution_id, occurred_at)`. *(Implemented on `(execution_id, sequence)`: rows written in one transaction share a timestamp, so an identity `sequence` gives the total order ([ADR-014](decisions/ADR-014-durable-execution-queue-and-webhooks.md)).)*
- All tenant-scoped reads/updates include `workspace_id` authorization checks in application code. Never trust workspace_id supplied by the client without membership validation.

The implementation must define foreign keys and deletion behavior explicitly. Published versions and executions are retained; deleting a workflow is archive-only in MVP. Connections cannot be deleted while referenced by an active workflow version unless the workflow is updated/paused.

---

## 7. Authentication and authorization

MVP does not include public self-service registration, email verification or password reset. A local bootstrap command creates an owner account. A seeded public demo account may be read-only.

- Password hashing: Argon2id using a maintained Go library.
- API auth: short-lived signed bearer JWT (15–30 minutes); no refresh tokens in MVP to reduce scope. A valid token can be renewed up to an absolute session limit ([ADR-013](decisions/ADR-013-access-tokens-workspace-selection-and-api-conventions.md)).
- Workspace roles: `owner`, `editor`, `viewer`.
- Owner: manage members, connections, MCP tokens, workflows and publishing.
- Editor: create/edit/publish workflows and execute them; cannot manage workspace secrets/tokens.
- Viewer: read workflows and executions only.
- Public demo account: viewer permissions plus narrowly scoped sample-run capability using MockAI and a fixed allowlisted demo workflow; no arbitrary HTTP egress, webhooks or connection management.
- MCP tokens: random high-entropy token shown once; only SHA-256 hash stored; scopes are `workflows:read`, `executions:read`, `executions:run`; revoke and expiry supported.

Every API and MCP tool checks workspace membership and required scope. The workspace context is derived from authenticated identity, not accepted blindly from request payloads: the client names the workspace in the `X-Workspace-ID` header and every request checks that the authenticated user is an enabled member with a sufficient role (ADR-013).

---

## 8. REST API contract (MVP)

Base path: `/api/v1`. The implemented contract is [`docs/api/openapi.yaml`](../api/openapi.yaml), kept in sync with the router by a test. Workspace-scoped endpoints take the `X-Workspace-ID` header; lists are paginated with an opaque cursor (`{items, next_cursor}`, `?limit=` 1–100, default 50). Error envelope and status codes: [ADR-013](decisions/ADR-013-access-tokens-workspace-selection-and-api-conventions.md).

### Auth
- `POST /auth/login` — email/password, returns short-lived access token.
- `POST /auth/token/renew` — exchanges a valid token for a new one, up to 8 hours after login (ADR-013).
- `GET /auth/me` — current user and the workspaces they belong to, with their role in each.

### Workflows
- `POST /workflows` — create workflow and first immutable version.
- `GET /workflows` — list workspace workflows.
- `GET /workflows/{workflowId}` — workflow metadata and latest/published definition.
- `POST /workflows/{workflowId}/versions` — validate and create a new immutable version.
- `POST /workflows/{workflowId}/publish` — publish a specific version; activate workflow.
- `POST /workflows/{workflowId}/pause` — stop accepting new executions.
- `POST /workflows/{workflowId}/resume` — accept executions again with the published version (ADR-012).
- `POST /workflows/{workflowId}/archive` — archive workflow.

### Executions
Behaviour, limits and error codes: [ADR-014](decisions/ADR-014-durable-execution-queue-and-webhooks.md). Owners and editors run and cancel; viewers read.
- `POST /workflows/{workflowId}/executions` — run the published version manually with `{"payload": <JSON>}` (at most 256 KiB); returns `202 Accepted` with `{execution_id}` and a `Location` header. Not `ACTIVE` → `409 workflow_not_active`; webhook trigger → `409 trigger_mismatch`.
- `GET /executions` — list workspace executions, newest first, filtered by `?workflow_id=` and `?status=`; summaries without payloads.
- `GET /executions/{executionId}` — status, trigger payload and final output.
- `GET /executions/{executionId}/nodes` — node executions in the order they ran, with inputs, outputs and errors. *(Redaction of secrets arrives with connections in Milestone 3; M2 nodes handle no secrets.)*
- `GET /executions/{executionId}/events` — execution event timeline, in order.
- `POST /executions/{executionId}/cancel` — request cancellation; returns the execution. Already finished → `409 execution_finished`.

### Webhooks
- `POST /workflows/{workflowId}/webhook` — create the workflow's endpoint or rotate its secret (owner, editor). Returns `public_id`, the URL path and the secret, which is displayed only once.
- `GET /workflows/{workflowId}/webhook` — endpoint metadata, without the secret (owner, editor).
- `POST /hooks/{publicId}` — public trigger endpoint; requires `X-Orkestria-Webhook-Secret`; optional `Idempotency-Key`. `202` with `{execution_id}`, or `200` with the original execution when the key was already used. Unknown id or wrong secret → the same `404 webhook_not_found`. Rate limited per IP.

### AI
- `POST /ai/workflow-drafts` — prompt + allowed node catalog -> proposed workflow definition, warnings and explanation. Does not save, publish or execute the result.

### Connections
- `POST /connections`, `GET /connections`, `PATCH /connections/{id}`, `DELETE /connections/{id}` — owner only; secrets are write-only and masked on reads.

### MCP tokens
- `POST /mcp-tokens` — create token with scopes/expiry; raw token returned once.
- `GET /mcp-tokens` — metadata only.
- `DELETE /mcp-tokens/{id}` — revoke.

### Health
- `GET /healthz` — process alive.
- `GET /readyz` — database and required dependencies ready.

All endpoints use consistent JSON error envelopes with stable error codes, request id/correlation id and field-level validation details where safe. Use `202 Accepted` for asynchronous execution creation.

---

## 9. AI architecture and cost safety

### 9.1 AIProvider port

The application depends on a provider interface, not directly on Gemini/Ollama SDKs. Required operations:

- `GenerateWorkflowDraft(ctx, request) -> draft + explanation`.
- `Classify(ctx, request) -> structured classification`.
- `Extract(ctx, request) -> structured fields`.

Implementations:
- `GeminiProvider`: development/local use only, Free Tier model configured through environment.
- `OllamaProvider`: optional local alternative.
- `MockAIProvider`: deterministic fixtures for tests and public demo.

Provider selection is server-side configuration. Public users cannot choose a provider or supply prompts that reach the owner's paid credentials.

### 9.2 AI safety rules

- Use structured JSON outputs and validate them against application schemas.
- Never trust model-provided node types, URLs, connection IDs or permissions without validation.
- AI-generated workflow is a draft only; user must review, save and publish explicitly.
- AI nodes cannot execute tools or arbitrary actions themselves.
- Do not log full prompts or sensitive input by default.
- Apply timeouts, input size limits and bounded token/output budgets.
- Invalid structured output is a permanent node failure in MVP; do not retry indefinitely.

### 9.3 Cost policy

- Public deployment uses only MockAIProvider.
- Gemini API key is local development secret only and never deployed to a public environment.
- Ollama is optional and not required for development on low-spec hardware.
- Unit/integration tests use mocks; they must not call an external LLM.
- No public request may charge the project owner's API account.

---

## 10. MCP design

MVP provides a local MCP server using the official Go SDK with **stdio transport**, configured in Claude Desktop. This avoids exposing a remote MCP endpoint publicly while still demonstrating real MCP integration.

The MCP process authenticates using a personal Orkestria MCP token and calls the same application use cases/authorization layer. It must not bypass business rules or access repositories directly from tool handlers.

Initial tools:

| Tool | Scope | Behavior |
|---|---|---|
| `list_workflows` | `workflows:read` | List workflows visible to token workspace. |
| `get_workflow` | `workflows:read` | Read metadata and published definition. |
| `get_execution_status` | `executions:read` | Read execution status/summary. |
| `get_execution_logs` | `executions:read` | Read redacted node/event history. |
| `execute_workflow` | `executions:run` | Request execution of an active, authorized workflow; never bypasses workflow permissions or demo restrictions. |

MCP tool schemas must be strict and bounded. Tool descriptions explain side effects. Read tools are preferred. Execute requires explicit user action in the MCP client and a token with `executions:run`.

A future remote MCP transport can use Streamable HTTP, but it is out of scope for MVP and would require transport-specific authentication, Origin validation and additional abuse controls. The official Go SDK supports current and prior protocol revisions; pin a released SDK version and test against the Claude Desktop client actually used. See the official SDK and transport specifications:
- https://github.com/modelcontextprotocol/go-sdk
- https://github.com/modelcontextprotocol/modelcontextprotocol/tree/main/docs/specification

---

## 11. Security requirements

- Argon2id password hashing.
- JWT signing key from environment/secret manager; never committed.
- MCP token stored hashed; raw token shown once.
- Connection credentials encrypted at rest using authenticated encryption (AES-256-GCM); encryption key supplied via environment and versioned for rotation.
- Redact authorization, cookie, API key and secret values from logs and execution history.
- Validate workspace membership on every access.
- Request body limits and rate limits on login, AI draft generation, execution and webhooks.
- SSRF-protected HTTP egress adapter; public demo only allows fixed endpoints.
- No redirects for HTTP action in MVP.
- Restrict methods and response sizes/timeouts.
- CORS allowlist for deployed frontend origin.
- Security headers and HTTPS in deployment.
- Public demo is read-only except for fixed mock/sample executions; arbitrary workflow execution, webhooks and connections are disabled.
- Never expose Gemini API key or other provider secrets to browser or public deployment.

---

## 12. Observability, retention and operational limits

- Structured JSON logs with request id, execution id, workflow id and node execution id.
- Never log secrets or full sensitive payloads.
- `/healthz` and `/readyz` endpoints.
- Execution event timeline for user-facing traceability.
- Initial retention target: 7 days for detailed execution payloads/events in demo; retain workflow metadata and version definitions. Retention is configurable and should be implemented as a cleanup job.
- Initial worker concurrency: 2 in demo, configurable locally.
- Maximum workflow runtime: 10 minutes.
- Public demo rate limits and per-account execution quotas are server-enforced.

---

## 13. Suggested Go module boundaries

The implementation must choose idiomatic Go package boundaries and avoid excessive layering. Proposed layout:

```text
cmd/
  api/                 # HTTP API entry point
  worker/              # optional separate process; may initially run in same binary
  mcp/                 # stdio MCP server entry point
internal/
  domain/
    workflow/
    execution/
    identity/
    connection/
  application/
    workflow/
    execution/
    ai/
    mcp/
  ports/
    repository/
    queue/
    ai/
    httpclient/
    clock/
  adapters/
    http/
    postgres/
    worker/
    ai/gemini/
    ai/ollama/
    ai/mock/
    mcp/                # SDK server and tool handlers
    security/
  platform/
    config/
    logging/
    observability/
migrations/
```

This is a starting proposal, not a mandate to create a package for every noun. Keep packages cohesive, avoid import cycles and keep domain independent from HTTP, PostgreSQL, SDKs and provider clients. If worker is initially in the API process, keep its startup/lifecycle separable so it can be split later.

Frontend proposed layout:

```text
src/
  app/
  features/
    auth/
    workflows/
    workflow-editor/
    executions/
    ai-assistant/
    connections/
  components/
  lib/
  api/
  types/
```

React Flow node components and visual state must be separated from the backend workflow schema. Define explicit mapping/serialization between editor graph and API definition.

---

## 14. Quality gates

A milestone is not complete until:

- `go test ./...` passes.
- Go formatting and static analysis pass (`gofmt`, `go vet`; linter selected by repository setup).
- Frontend lint, typecheck and tests pass.
- Migration up/down behavior is tested where supported.
- Critical use cases have unit tests.
- Repository and worker behavior have integration tests against PostgreSQL (test container or local service), without real LLM calls.
- Workflow validator tests cover invalid graphs, cycles, unreachable nodes, wrong ports and invalid references.
- Worker tests cover retry, lease expiry, cancellation, duplicate job prevention and crash recovery semantics.
- API tests cover tenant isolation and authorization.
- AI tests use MockAIProvider and invalid JSON fixtures.
- MCP tests cover tool schema, scopes and authorization.
- Docker Compose starts the system locally.
- GitHub Actions runs formatting, linting, tests and builds.
- README includes setup, environment variables, demo mode, architecture diagrams, limitations and screenshots.

Do not claim exactly-once execution, production-grade availability or real AI in the public demo when using mocks. Clearly label simulated capabilities.

---

## 15. Implementation order

Implement in small vertical milestones. Do not generate the entire project in one request.

### Milestone 0 — Repository foundation
- Initialize Go module and React/Vite/TypeScript app.
- Add formatter/linter/test commands.
- Add Docker Compose with PostgreSQL.
- Add configuration loading and structured logging.
- Add GitHub Actions baseline.
- Add health/readiness endpoints.
- No business features yet.

### Milestone 1 — Domain and workflow authoring
- Implement domain types and invariants.
- Implement graph/node registry and schema validation.
- Add database migrations/repositories.
- Create and version workflows.
- Publish/pause/archive lifecycle.
- Unit and integration tests.

### Milestone 1.5 — Authentication and workflow API
- Added by [ADR-011](decisions/ADR-011-defer-authentication-from-m1.md): Milestone 1 ships without HTTP endpoints.
- Authentication and authorization from §7 (Argon2id, short-lived JWT, owner bootstrap command).
- Workflow endpoints from §8, plus `POST /workflows/{workflowId}/resume` ([ADR-012](decisions/ADR-012-workflow-validation-levels-and-paused-publish.md)).
- Request body limits before decoding definitions.
- API tests for tenant isolation and authorization.
- Token renewal, workspace selection, login protection, error envelope and pagination: [ADR-013](decisions/ADR-013-access-tokens-workspace-selection-and-api-conventions.md).

### Milestone 2 — Execution engine
- Execution and node execution state machines.
- Durable PostgreSQL queue and worker lease.
- Trigger manual and webhook.
- Data transform and condition nodes.
- Execution history/events.
- Retry, idempotency, cancellation and recovery tests.
- Worker runtime, leases and fencing, cancellation, webhook endpoints and the execution and webhook endpoints from §8: [ADR-014](decisions/ADR-014-durable-execution-queue-and-webhooks.md).

### Milestone 3 — HTTP integration and UI
- SSRF-safe HTTP egress adapter and action.http.
- React dashboard and React Flow editor.
- Node configuration forms and API contract integration.
- Execution timeline/history view.

### Milestone 4 — AI and MCP
- AIProvider port, Mock, Gemini and optional Ollama adapters.
- AI classify/extract nodes.
- Workflow draft generation + validation + approval flow.
- Local stdio MCP server and scoped tools.
- Tests with mocks only.

### Milestone 5 — Demo hardening and deployment
- Seeded read-only demo workspace.
- MockAI-only public mode; fixed sample workflow runs.
- Disable arbitrary HTTP egress, webhooks and user connections in public demo.
- Rate limits and quotas.
- Docker production build, CI checks and free-tier deployment.
- README, screenshots and demo walkthrough.

Each milestone must end with a short summary of changed files, commands run, test results, known limitations and a proposed next milestone. Do not proceed to the next milestone until the current one passes its quality gate.

---

## 16. Open implementation notes (not blockers)

- Choose a maintained Go router and database library based on project needs; keep choices conventional and documented.
- Use database migrations with a versioned migration tool.
- Generate OpenAPI from a maintained source of truth or keep the YAML contract and handlers synchronized by tests. *(Chosen in M1.5: hand-written `docs/api/openapi.yaml`; a test fails when a registered route is undocumented or a documented operation does not exist.)*
- Pin dependency versions; do not blindly use latest on every build.
- Pin an official MCP Go SDK release and verify its supported protocol negotiation with Claude Desktop.
- Confirm the exact currently available Gemini Free Tier model and rate limits immediately before configuring the local provider; do not hard-code assumptions into domain logic.
- Use fictional data only in public demos and external LLM tests.

---

## 17. Clarifications approved during implementation

Rules the spec left open, decided while implementing Milestone 1 (2026-12-04). They are enforced by the domain validator in `backend/internal/domain/workflow`.

- **Element ids:** node and edge ids are 1–64 characters of letters, digits, `_` or `-`.
- **Workflow metadata:** name is required, at most 100 characters after trimming; description at most 1000 characters.
- **`ai.classify`:** instruction at most 500 characters; each category at most 100 characters.
- **`ai.extract`:** at most 20 fields; field name at most 64 characters; field description at most 500 characters. Like the classify instruction, everything here ends up in the model prompt, so it is bounded for cost and prompt-injection surface.
- **Text input:** the NUL character is rejected in workflow name, description and anywhere in a definition (values and keys). It has no legitimate use, and PostgreSQL rejects it in both `text` and `jsonb`.
- **`action.http`:** header values and `body` are ValueExpressions (a static value is a `literal`). `retry_policy` accepts only `max_attempts` (1–3). Credentials never go in the graph: they will go through `connection_id` (Milestone 3.5; see Milestone 3 below for the rules until then). `timeout_ms` is 1–15,000.
- **ValueExpression:** `concat` takes two or more arguments; the other operations take exactly one. A `reference` with an empty `path` refers to the whole output of the node.
- **Condition branches:** each of the `true` and `false` ports has zero or one outgoing edge. A missing edge ends that branch, and the execution succeeds when that branch is selected (§5.4). This resolves the wording "exactly two outgoing edges" in §3.1.
- **Versions:** `published_at` records the first publish of a version; republishing does not overwrite it.
- **Lifecycle permissions (2026-12-09):** owners and editors can pause and resume; only owners can archive. Pausing is the emergency brake, so whoever edits a workflow must be able to stop it, and resuming adds no risk beyond what publishing already allows. Archiving is irreversible, so it stays with the owner. Enforced by the authoring use cases, not by the domain validator.

### Milestone 1.5 (2026-12-10)

Decided while implementing the workflow API; the broader conventions are in ADR-013.

- **Request size:** create-workflow and save-version bodies are limited to 256 KiB, the same limit as a webhook body (§5.6). The bodies are measured while reading, before decoding.
- **Page size:** `?limit=` outside 1–100 is rejected with `400`, not silently adjusted, so a client bug is visible.
- **Workspace header:** a malformed `X-Workspace-ID` answers `403`, the same as a workspace the user does not belong to. The header is not trusted, so a malformed and a foreign id are the same case.
- **Disabled users:** a disabled user with an unexpired token gets `403` on workspace-scoped endpoints and `401` on `/auth/me` and `/auth/token/renew`. Disabling an account cuts access immediately, without waiting for the token to expire.
- **Validation paths:** `details[].path` is a JSON Pointer into the request body. For create and save version, definition problems are under `/definition` (for example `/definition/nodes/0/id`). For publish, paths point into the stored definition of the version being published.
- **Decode errors:** messages describe the position, field and received JSON type, and never Go type names.

### Milestone 2 (2026-12-14 to 2026-12-21)

Decided while implementing the execution engine. The queue, leases, cancellation and webhook design are in [ADR-014](decisions/ADR-014-durable-execution-queue-and-webhooks.md); these are the smaller rules the spec left open.

**Expressions and conditions** (enforced in `backend/internal/domain/workflow`)

- **Missing values:** a `reference` path that does not exist evaluates to `null`, without an error, so optional fields do not break a workflow. `exists` is true when the value exists and is not `null`.
- **Array indexes** in a path follow RFC 6901: decimal digits without leading zeros. `-`, `01` or an index out of range evaluate to `null`, like any missing value.
- **`null` in operations:** `trim`, `lowercase`, `uppercase`, `to_string` and `to_number` return `null` for `null`. `concat` skips `null` arguments and converts numbers and booleans to text. Converting an object or array to text (`to_string`, `concat`) fails with `type_mismatch`.
- **Numbers:** `to_number` accepts only JSON number syntax after trimming spaces (no hex, `NaN` or `Infinity`), at most 100 characters, with a written exponent from -1100 to 1100 and a magnitude of zero or from 1e-1000 up to (not including) 1e1000. The exponent bound matters for zero, which has no magnitude but is stored with the scale its exponent implies (`0e-16383` reads back as 16,385 characters). The same range applies to numbers in execution payloads and webhook bodies. Comparisons are exact: `1` equals `1.0`, and two large ids that differ in the last digit are different.
- **Comparisons:** `equals` and `not_equals` are strict (values of different types are not equal). `greater_than`, `less_than` and the like accept only numbers. `contains` accepts a string in a string or an element in an array. Anything else is an error.
- **Evaluation errors** in `data.transform` and `logic.condition` are permanent: the same input would fail the same way, so they are not retried. User values quoted in error messages are truncated to 64 bytes, so a payload is never copied whole into `error_data` or logs.

**Engine**

- `final_output` is the output of the last node that ran on the selected path.
- `received_at` in a trigger's output is the moment the execution was created, not when a worker picked it up.
- `node_executions.input_data` stores only what is useful to debug: a condition records its evaluated `{left, right}`; triggers and transforms store `{}`.
- Node types without a runner fail permanently with `unsupported_node`. Since Milestone 4 every node type has one. An infrastructure error while processing a node is a retryable `internal_error` with a generic message. A malformed stored definition is `invalid_definition`, and a trigger payload that does not decode is `invalid_trigger_payload`.
- The stable idempotency key for a node (§5.5) is its NodeExecution id. Since Milestone 3, `action.http` sends it as the `Idempotency-Key` header, the same on every attempt.
- A worker's id is the host name plus a random 8-character suffix and its index, so two processes on the same host never share an id and cannot satisfy each other's fencing.
- Jobs already running are not cancelled when the process receives a shutdown signal. They finish or are recovered by the reaper (ADR-014).

**API**

- **Payloads:** a manual execution without `payload` runs with `{}`, and `"payload": null` runs with `null`. JSON that PostgreSQL cannot store (invalid UTF-8, NUL, unpaired surrogate escapes, numbers outside the range above) answers `400 invalid_json`.
- **Error codes** added in this milestone: `execution_not_found` and `webhook_not_found` (404), `execution_finished`, `workflow_not_active` and `trigger_mismatch` (409), `invalid_idempotency_key` (400). An unknown `?status=` or a `?limit=` outside 1–100 is `400 bad_request`.
- **Responses:** cancelling returns `200` with the execution. Creating or rotating a webhook returns `200` with `Cache-Control: no-store`, because the body carries the secret. `/nodes` and `/events` return `{items}` without a cursor.
- **Webhook limits:** a query key or value, or an allowlisted header, longer than 256 characters, a NUL in the query, or more than 20 query keys answer `400 bad_request`. An `Idempotency-Key` longer than 255 characters or not valid UTF-8 answers `400 invalid_idempotency_key`.

### Milestone 3 (2026-12-22)

Decided while implementing the HTTP action and the user interface.

- **Storable JSON:** the rules for JSON stored as-is (invalid UTF-8, NUL, unpaired surrogate escapes and numbers outside the supported range of Milestone 2) also apply to workflow definitions. A definition that breaks them answers `422` with the path of the value (`invalid_value`) when it is saved, instead of failing when it is stored. A number that does not fit a numeric field of the definition, such as `position.x`, is reported as out of range, not as a wrong type.
- **Panics:** a panic while a node runs fails that attempt with a retryable `internal_error`. The panic value and stack go to the logs, never to the execution history.
- **Reaper:** a job whose lease cannot be recovered is skipped for the rest of the pass and its error is logged, so the jobs behind it are still recovered.

**`action.http`** (validation in `backend/internal/domain/workflow`, runner in `backend/internal/application/execution`, egress in `backend/internal/adapters/egress`)

- **Credentials until connections exist (Milestone 3.5):** `connection_id` is rejected with `not_allowed` when the workflow is published, like every node config rule (ADR-012). Header names and URL query parameters that look like credentials (containing `auth`, `token`, `secret`, `password`, `passwd`, `credential`, `signature`, `session`, `cookie`, `apikey`, `api-key`, `api_key`, `access-key`, `access_key`, `private-key` or `private_key`, plus the query parameters `key` and `sig`) are rejected with `sensitive_header` and `credentials_in_url`, and so are URLs with embedded user info. Query parameters are read split by `&` and by `;`, which some servers also treat as a separator. Otherwise a user would put a secret in plain text in the version and the history. The list catches the usual names; it cannot be complete.
- **Reserved headers:** `Host`, `Content-Length`, `Transfer-Encoding`, `Connection`, `Keep-Alive`, `TE`, `Trailer`, `Upgrade`, `Expect`, `Accept-Encoding`, `Idempotency-Key` and any `Proxy-*` header are set by Orkestria or the transport and are rejected with `not_allowed`. Header names are case-insensitive: two names that differ only in case (`X-Trace`, `x-trace`) are rejected with `invalid_value`, because which value is sent would be arbitrary.
- **Request:** the body is sent as JSON, at most 1 MiB (`http_request_too_large`). A `GET` with a `body` is rejected with `not_allowed` when publishing, because HTTP gives it no meaning and some proxies drop it; a `DELETE` may have one, since some APIs require it. Orkestria adds `Content-Type: application/json` when there is a body and `User-Agent: Orkestria-Workflow/1.0` unless the node sets them, and always `Idempotency-Key`. The node's input records the request as it was sent.
- **Retries:** network failures, timeouts and `408`, `429`, `502`, `503` and `504` are retried only for `GET`, `PUT` and `DELETE`. `POST` and `PATCH` are never retried: after an ambiguous failure the server may already have applied them. A `500`, any other `4xx` and a redirect (`3xx`, never followed) fail without a retry.
- **Response:** a `2xx` is a success. The body is parsed as JSON when `Content-Type` is `application/json` or `*+json`, and kept as text otherwise; a binary or non-UTF-8 body, or JSON that cannot be stored, fails with `http_invalid_response`. Only `content-type`, `content-length`, `etag`, `location`, `retry-after` and `x-request-id` reach the output, so `Set-Cookie` and session data never do.
- **Failed responses:** the node error carries `details: {status_code, body_excerpt}`, with the first 256 bytes of the body as text. The server's reason is usually there; the whole body is not stored.
- **Error codes:** `http_destination_blocked`, `http_timeout`, `http_connection_failed`, `http_tls_failed`, `http_request_too_large`, `http_response_too_large`, `http_redirect`, `http_status` and `http_invalid_response`. Messages never repeat the network error, which can name internal addresses.
- **Egress policy (ADR-010):** the address is checked when each connection is made, after DNS resolution, so DNS rebinding cannot reach a different address than the one checked. Blocked: loopback, private, link-local (cloud metadata), CGNAT, multicast, reserved and documentation ranges, IPv4 carried inside IPv6 (compatible, NAT64, 6to4, Teredo) and IPv6 outside `2000::/3`. IPv4-mapped addresses (`::ffff:a.b.c.d`) are checked as the IPv4 address they carry. Only TCP to ports 80, 443, 8080 and 8443. No proxy from the environment, no redirects, TLS 1.2 or later, 5-second connect and TLS handshake timeouts, response headers up to 64 KiB.
- **Egress exceptions:** `HTTP_EGRESS_ALLOWED_CIDRS` lists non-public ranges that may be called, for development (for example a mock service on the Compose network). It does not open ports, rejects `/0` ranges (which would turn the protection off) and logs a warning at startup when set.
- **Node deadline:** every node runs within 30 seconds, below the 60-second lease, which leaves time to record the result. A request cut by that deadline is a retryable `internal_error`, not a node failure: the server did not reject it, and a `POST` must not stay failed because of it. One cut by a hard shutdown (after `SHUTDOWN_TIMEOUT`) cannot be recorded, because the worker's context is gone: its job stays claimed and the reaper recovers it as `lease_expired` once the lease ends. Both cost an attempt.
- **Engine errors and `retry_policy`:** an `internal_error` or `lease_expired` uses the default 3 attempts, not the node's `retry_policy.max_attempts`, because the failure is not the node's. A `POST` with `max_attempts: 1` can therefore be sent again after one of them, for example if the result could not be saved after a `2xx`. This is the at-least-once delivery of §5.5, and the `Idempotency-Key` lets the server recognize the repeat.
- **Logs:** the network cause of a failed request (the resolved address and why it was blocked, the DNS or TLS error) is logged as a warning with the execution and node ids, never stored in the history. The URL is not repeated in the log.
- **Cancellation:** a running `action.http` is interrupted when its execution is cancelled (ADR-014).

**User interface** (`frontend/src`)

- **Active workspace:** it is part of the URL (`/w/{workspaceId}/...`), not stored state. A link or a refresh keeps it, and two tabs can work on different workspaces. The API still checks the membership on every request.
- **Session:** the token is kept in `sessionStorage`, so it survives a refresh and ends with the tab. It is renewed 5 minutes before it expires, up to the 8-hour limit of ADR-013. A `401` for the current token ends the session and returns to the sign-in page. A script injected in the page could read the token: accepted for the MVP, where the app loads no third-party scripts.
- **Unsaved changes:** the editor keeps them in `sessionStorage`, tied to the user and to the version they started from, and recovers them after a reload or an expired session. Signing out deletes them.
- **Concurrent edits:** if someone else saved a version meanwhile, the editor warns and does not publish over it, but the save itself is accepted. Preventing it needs the base version in the save request, which the contract does not have.
- **Roles:** the interface hides the actions a role cannot perform. This is only convenience; the API authorizes.
- **Exact numbers:** JSON written by users (definitions, payloads, outputs) is read and sent back without going through a double, so a 20-digit id keeps every digit.
- **Following an execution:** the history and the detail are polled every 2 seconds while something is unfinished, and not at all afterwards. New webhook executions appear on refresh. Streaming is not needed at this scale. The run dialog cannot be closed while its request is in progress: closing it would not stop the execution.
- **Webhook secret:** it is shown once, in the dialog that creates or replaces it, and is never cached or stored. The page is blocked while it is being created, because leaving the panel would lose the only copy.
- **Accessibility:** the target is WCAG 2.2 AA, from 360 px wide. Everything can be done with the keyboard, including connecting nodes (from the panel of the selected node). Once the app has loaded, an action must not lose the keyboard focus: a button that becomes unavailable under the focus uses `aria-disabled` (`ActionButton`), and what goes away hands the focus to something that stays.

### Milestone 4 (2026-12-28, in progress)

**AI nodes** (validation of the result in `backend/internal/domain/workflow/ai.go`, runner in `backend/internal/application/execution/ai.go`)

- **Untrusted output:** a provider returns the model's raw answer and the domain validates it, so every provider goes through the same rules. Keys that were not asked for are dropped; a wrong type, an unknown category, a confidence outside `[0,1]` or JSON that cannot be stored fails the node with `ai_invalid_output`, without a retry. A `rationale` over 1,000 characters is cut, because it is only informative.
- **Input:** text is sent as it is and any other value as JSON, at most 32 KiB (`input_too_large`). An input that resolves to `null` or blank text fails with `empty_input` without calling the model, which would answer anyway by making something up. Use a condition with `exists` before the node when the value is optional.
- **`ai.extract`:** `data` always has every configured field, with `null` for those the model did not find (absent, `null` or blank text). `missing_fields` lists only the required ones. A missing required field does not fail the node: the workflow decides with a condition.
- **Confidence** is the model's own estimate, not a calibrated probability.
- **Timeout and retries:** each call is cut after 25 seconds, so a slow model ends as `ai_timeout` instead of the engine's generic deadline. `ai_timeout`, `ai_rate_limited` and `ai_unavailable` are retried with the default policy; `ai_rejected` is permanent. The cause goes to the logs, never to the history.
- **History:** the node's input records the text sent and the `provider` and `model` that answered, so a simulated answer can be told from a real one.
- **Cancellation:** a running AI call is interrupted when its execution is cancelled (ADR-014).
- **Mock provider:** deterministic and offline. It looks for the category name or for `field: value` in the text, and its rationale says that the answer is simulated.
- **Provider selection:** `AI_PROVIDER` is `mock` by default, even when a Gemini key is set, because a real model receives the workflow's data. With `gemini`, the API needs `GEMINI_API_KEY` and logs a warning at startup.
- **Gemini provider** (`backend/internal/adapters/ai/gemini`): Interactions API over REST with the standard library, `store: false`, a JSON schema built from the node and at most 8,192 output tokens. The author's instruction goes in the system instruction and the text to process goes separately as input, which reduces prompt injection but does not remove it: the validation above is the real limit. Redirects are never followed, because the key travels in a header.
- **Gemini failures** are classified by HTTP status, because the error body has more than one format (an invalid key answers `400`, not `401`): `429` is `ai_rate_limited`; `408`, `5xx` and network failures are `ai_unavailable`; any other status and blocked content are `ai_rejected`. An empty answer or one cut at the output limit is `ai_invalid_output`. Only the status and the provider's error code reach the logs.
