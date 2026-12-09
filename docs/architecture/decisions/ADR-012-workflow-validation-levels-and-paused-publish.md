# ADR-012 — Two validation levels for versions; publishing does not resume a paused workflow

**Status:** Accepted (2026-12-03)

## Context

1. §8 says `POST /workflows/{id}/versions` validates and creates a version, while §3.1 says ancestry of references is checked at publish time. If saving required a fully valid graph, the editor could not save work in progress.
2. §8 describes publish as "publish a specific version; activate workflow", and §2.2 allows `PAUSED -> ACTIVE` but §8 has no resume endpoint. Pausing is often an incident response: if publishing a fix also reactivated the workflow, the fix would start receiving executions before anyone reviewed it.

## Decision

**Validation levels**

- **Saving a version** validates structure only: `schema_version`, size limits (nodes, edges), node and edge ids, known node types, config is a JSON object, and edges point to existing nodes. Size limits are resource limits, so they always apply at the trust boundary.
- **Publishing** validates everything: structure, exactly one trigger, ports, no joins, no cycles, reachability, per-node config against the node registry, and that every reference points to an ancestor node.

**Publish and lifecycle**

- Publishing moves `published_version_id` to the chosen version, which may be an older one (rollback). `DRAFT` becomes `ACTIVE`. `ACTIVE` and `PAUSED` keep their status.
- `PAUSED -> ACTIVE` happens only through an explicit **resume** operation. When the HTTP API is built (ADR-011), §8 gains `POST /workflows/{workflowId}/resume`.
- `published_at` on a version records its first publish and is not overwritten by later publishes.

## Consequences

- Stored versions may be unpublishable drafts. Anything that executes or exposes a version as runnable must use the published one.
- Deploying a fix and resuming are two separate actions (separating deploy from release).
- §8 changes by one endpoint (resume), to be added together with the workflow API in M1.5.
