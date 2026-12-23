# ADR-014 — Durable execution queue, cancellation and webhooks

**Status:** Accepted (2026-12-21)

## Context

Milestone 2 builds the execution engine on top of ADR-002 (PostgreSQL is the queue), ADR-005 (one node at a time per execution) and ADR-006 (at-least-once). The spec describes the worker algorithm (§5.4) and the tables (§6), but leaves open how the worker runs, how a lost worker is detected, how cancellation behaves while a node runs, how events are ordered, and the webhook endpoint's shape and HTTP contract. While implementing, three parts of §6 also turned out not to fit:

1. §6.1 gives `workflow_webhook_endpoints` a `trigger_node_id`. A workflow has exactly one trigger (ADR-004) and every version can change its id, so the column would point into one version and go stale on the next publish.
2. §6.2 orders events by `(execution_id, occurred_at)`. Several events are written in the same transaction with the same timestamp, so that order is not total.
3. §6.2 indexes the queue on `(status, available_at)`. Only `QUEUED` rows are ever polled, and they are a small fraction of the table.

## Decision

**Worker runtime (D1)**

- The worker runs inside the API process (`cmd/api`) as a separate component with its own `Run(ctx)` and shutdown, so it can move to its own process later without code changes. `WORKER_CONCURRENCY` (default 2, maximum 8, bounded by the database pool) sets the number of loops; `0` disables the worker.
- Each loop polls every second and polls again immediately after finishing a job. LISTEN/NOTIFY is deferred: one query per second per worker is negligible at MVP scale.
- On shutdown, jobs already running finish with a context detached from the signal, up to `SHUTDOWN_TIMEOUT`. A job cut off there is not lost: the reaper recovers it.
- A panic in a node is recovered and logged, and the process keeps running. *(Since Milestone 3 the engine records it as a retryable `internal_error`, like any infrastructure failure, instead of waiting for the lease to expire; the worker's own recovery remains as a last resort.)*

**Leases and fencing (D2, D3)**

- Claiming takes one job with `FOR UPDATE SKIP LOCKED` and sets a fixed 60-second lease (`locked_by`, `locked_until`). There is no heartbeat: every M2 node finishes well within the lease, and M3/M4 nodes are capped at 30 seconds (§5.6).
- Every write after the claim is fenced: it only applies `WHERE locked_by = me AND attempt_count = claimed AND status = 'RUNNING'`. If the lease expired and another worker took the job, the late write changes zero rows and is discarded. This is what makes the at-least-once queue safe against a slow worker that comes back.
- The attempt is counted when the job is claimed, so a crash consumes an attempt. Retries use the same job row with exponential backoff and equal jitter (1 s, 2 s, 4 s… up to 30 s), at most 3 attempts (§4.9).
- The reaper runs at start-up and every 10 seconds, recovering up to 100 expired leases per pass. A job with attempts left goes back to `QUEUED` with a `lease_expired` error. One with no attempts left becomes `DEAD`, and its node and execution become `FAILED`. A job that cannot be recovered is skipped for the rest of the pass and reported, so it does not block the jobs behind it.
- Locks are always taken in the same order, job first and then execution, so two transactions never wait on each other in a cycle.
- The queue and lease indexes are partial: `(available_at) WHERE status = 'QUEUED'` and `(locked_until) WHERE status = 'RUNNING'`. They stay small however many finished jobs accumulate.

**Order and history**

- `node_executions` and `execution_events` each have an identity column `sequence` with an index on `(execution_id, sequence)`. Nodes and events are listed by `sequence`, which gives a total order even when many rows share a timestamp.
- Events (`execution.*`, `node.*`) are written in the same transaction as the state change they describe, so the timeline never disagrees with the state.
- A successful retry clears the node's `error_data`; earlier failures remain in the events.

**Cancellation (D4)**

- If no worker holds the execution's current job (a new execution, or a node waiting for a retry), cancellation is immediate: the node becomes `CANCELLED`, its job `COMPLETED` and the execution `CANCELLED`. A `RUNNING` execution passes through `CANCEL_REQUESTED` in the same transaction, so §5.1's transitions still hold.
- If a worker holds the job, the execution goes to `CANCEL_REQUESTED` and the worker does not enqueue the next node; the execution ends `CANCELLED`. A node that finishes anyway keeps its result (`SUCCEEDED`); one that fails is recorded as `CANCELLED`, without a retry. Its job ends `COMPLETED`: there is no new job state.
- Requesting cancellation again is idempotent. Cancelling an execution that already finished is `409 execution_finished`.
- Nodes that wait on an outside service (`action.http`; `ai.*` from Milestone 4) are interrupted while they run (context cancellation, §5.1; added in Milestone 3). While such a node runs, the worker reads the execution's status every 2 seconds; on `CANCEL_REQUESTED` it cancels the node's context, which aborts the request. The node is recorded as `CANCELLED` with no error and with the request it sent as its input: for a `POST` that the server may already have applied, that is what tells the user. A failed status read does not interrupt the node; it is tried again on the next tick. Pure nodes finish in milliseconds and are not watched.
- The 10-minute limit is checked when a job is claimed, from the execution's `started_at`; an execution over the limit fails with `execution_timeout`.

**Retention and ownership (D5)**

- Deleting an execution cascades to its nodes, jobs and events. Executions restrict deletes of workflows, versions and webhook endpoints, which keeps the history.
- Only `workflow_executions` carries `workspace_id`. Child rows are reached through their execution, and every read joins on it with the workspace.
- Composite foreign keys keep references inside one tenant and one workflow: `(workspace_id, workflow_id)` to workflows, `(workflow_id, workflow_version_id)` to versions, `(workflow_id, webhook_endpoint_id)` to webhook endpoints, and `(execution_id, node_execution_id)` from events. The database rejects an execution whose webhook belongs to another workflow, even if the application had a bug.

**Starting and the pause race**

- Creating an execution locks the workflow row with `SELECT … FOR SHARE` and checks that it is `ACTIVE`, in the same transaction as the insert. Pausing takes `FOR UPDATE`, so a start and a pause are serialized: once a pause commits, no new execution can start, manually or by webhook. Two starts do not block each other.

**Webhook endpoints (D7, D8)**

- One endpoint per workflow (`UNIQUE (workflow_id)`) and **no `trigger_node_id`**. When a request arrives, the published version's trigger decides: if it is not `trigger.webhook`, the answer is `409 trigger_mismatch`.
- `public_id` is 16 random bytes in base64url (22 characters). The secret is 32 random bytes in base64url (43 characters), returned once. Only its SHA-256 is stored, and it is compared in constant time. SHA-256 is enough because the secret is random and long, unlike a password.
- `POST /workflows/{id}/webhook` creates the endpoint or rotates its secret; `GET` returns its metadata without the secret. Both are for owners and editors. Allowed in `DRAFT`, `ACTIVE` and `PAUSED`; archived workflows answer `409 workflow_archived`.
- Rotating changes only the secret. The `public_id`, the row and the Idempotency-Keys already used stay. There is no grace period: requests already authenticated finish, and later ones with the old secret are rejected. Rotating also re-enables a disabled endpoint.
- `POST /hooks/{publicId}` is public. An unknown id, a disabled endpoint, a missing secret or a wrong one all answer the same `404 webhook_not_found`, so the endpoint does not reveal which ids exist.
- `Idempotency-Key` (1–255 characters) is optional. A repeated key on the same endpoint returns the original execution with `200` instead of `202`. The body is not compared, and the check runs before the workflow's status, so a client retry always gets the original.
- The request is checked in this order: rate limit; body, query and header limits; the secret; the Idempotency-Key and a possible replay; and finally the workflow's state and trigger. Each IP has its own bucket (60 burst, refilled 1 per second, separate from login), checked before reading the body or touching the database. The format checks do not depend on the id, so they reveal nothing about which ids exist.
- The stored trigger payload is `{body, query, headers}`. `body` is any JSON value up to 256 KiB. `query` keeps the first value of each key, with at most 20 keys of 256 characters. `headers` keeps only `Content-Type` and `User-Agent`, never the secret or credentials.

**HTTP contract (D9, D10)**

- `POST /workflows/{id}/executions` takes `{"payload": <any JSON>}` (at most 256 KiB, `{}` when omitted) and answers `202` with `{execution_id}` and a `Location` header. Running and cancelling are for owners and editors; viewers read. A workflow that is not `ACTIVE` answers `409 workflow_not_active`.
- `GET /executions?workflow_id=&status=` is paginated like workflows (ADR-013) by `created_at DESC, id DESC`, and returns summaries without `trigger_payload` or `final_output`. They are not even read from the database. `GET /executions/{id}` returns the full execution. `/nodes` and `/events` return `{items}` in `sequence` order, without pagination: an execution has at most 25 nodes.
- JSON stored as-is (the payload and the webhook body) is checked for what `encoding/json` accepts and `jsonb` rejects: invalid UTF-8, NUL, unpaired UTF-16 surrogate escapes and numbers outside the supported range. Each of these answers `400 invalid_json` instead of failing the insert.
- Manual executions have no rate limit until Milestone 5 (quotas, §12): they require an authenticated editor.

## Consequences

- Delivery is at-least-once (ADR-006). A worker that crashes after a side effect and before recording it causes the node to run again after the lease expires. The fencing prevents duplicate records, not duplicate side effects.
- A node can be interrupted after at most 60 seconds plus one reaper pass. A node that legitimately took longer than the lease would run twice; that is why node timeouts stay below the lease.
- With no grace period, a client that sends with the old secret during a rotation receives `404` until it is updated.
- An Idempotency-Key reused with a different body silently returns the first execution. Comparing a hash of the request (`422` on mismatch) is post-MVP.
- The rate limiter is per process and keyed by the connection's address. Behind a proxy, every request would share one bucket until a trusted proxy is configured (Milestone 5).
- A transient database error during a node consumes one of its attempts, so a short outage can fail an execution. That is acceptable for the MVP and is tracked for later.
