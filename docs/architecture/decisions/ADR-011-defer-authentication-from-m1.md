# ADR-011 — Milestone 1 ships without HTTP endpoints; authentication gets its own milestone

**Status:** Accepted (2026-12-03)

## Context

The implementation order (spec §15) does not schedule authentication (§7) in any milestone. Milestone 1 ("Domain and workflow authoring") needs `workflows.workspace_id` and `created_by` (§6.1), and every tenant-scoped access must validate workspace membership (§6.2, §7). Exposing the workflow endpoints of §8 in M1 without authentication would violate that rule, even locally.

## Decision

- Milestone 1 delivers the domain, migrations, repositories and application use cases for workflow authoring. It exposes **no** workflow HTTP endpoints.
- The `users`, `workspaces` and `workspace_members` tables are created in M1 because workflows reference them. No login, password hashing or tokens yet.
- Use cases receive the acting user and workspace explicitly. Membership and role checks live in the application layer from day one, so the HTTP layer only has to authenticate and pass the identity in.
- A new milestone, **M1.5 — Authentication and workflow API**, runs before M2. It adds §7 (Argon2id, short-lived JWT, owner bootstrap) and the workflow endpoints of §8.

## Consequences

- M1 can be closed with its quality gate (domain, validator, migrations, integration tests) without mixing in security-sensitive work.
- Workflow authoring is not usable end-to-end until M1.5. It is exercised through tests only.
- Spec §15 should list M1.5 explicitly. Until it does, this ADR is the reference.
