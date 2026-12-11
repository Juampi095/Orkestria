# ADR-013 — Access tokens, workspace selection and API conventions

**Status:** Accepted (2026-12-10)

## Context

Milestone 1.5 ([ADR-011](ADR-011-defer-authentication-from-m1.md)) adds authentication and the workflow API. The spec leaves several points open or in tension:

1. §7 says the workspace context "is derived from authenticated identity", but a user can belong to several workspaces and nothing says how a request picks one.
2. §7 asks for a 15–30 minute JWT with no refresh flow. On its own, that logs the user out of the editor in the middle of their work every half hour.
3. §11 asks for rate limits on login, and Argon2id costs about 19 MiB of memory per hash, so concurrent logins are also a memory risk on a small server.
4. §8 asks for "consistent JSON error envelopes with stable error codes" and lists workflows, but defines neither the envelope nor pagination.

## Decision

**Token**

- HS256 JWT signed with `JWT_SIGNING_KEY` (at least 32 bytes), using `github.com/golang-jwt/jwt/v5` and accepting only HS256. Claims: `sub` (user id), `iss` = `orkestria`, `aud` = `orkestria-api`, `iat`, `exp`, and `auth_time` (when the user logged in).
- The token carries **no workspace or role**. Roles change. A token that carried them would keep granting a removed role until it expired.
- Lifetime is 30 minutes (`AUTH_TOKEN_TTL`). `POST /auth/token/renew` exchanges a valid token for a new one with the same `auth_time`, up to an absolute limit of 8 hours after login (`AUTH_MAX_SESSION`). After that the user must log in again. Renewing checks that the user still exists and is enabled.
- This is not a refresh-token flow: there is no long-lived credential to store or revoke. A stolen token is useful for at most 8 hours, and for at most 30 minutes unless the thief keeps renewing it. Real refresh tokens with revocation are post-MVP.

**Workspace selection**

- Every workspace-scoped request sends the `X-Workspace-ID` header. A missing header is `400 missing_workspace`.
- The header is a choice, not a claim. Each use case checks that the user is a member of that workspace with a sufficient role, and also that the user is enabled. Otherwise the result is `403 forbidden`. A malformed id behaves as a workspace the user does not belong to.
- `GET /auth/me` returns the user and the list of their workspaces with their role, so a client knows which ids it may send.

**Login protection**

- In-memory token bucket per client IP: 10 attempts, refilled 1 every 12 seconds, with IPv6 grouped by /64. Exceeding it returns `429 rate_limited` with `Retry-After`. The IP is the connection's remote address. `X-Forwarded-For` is ignored until a trusted proxy is configured (Milestone 5).
- At most 4 password hashes run at the same time. A login waits up to 3 seconds for a slot, then gets `503 server_busy`.
- Login does not reveal whether an email exists: unknown emails, wrong passwords and disabled accounts all return `401 invalid_credentials`, and an unknown email still costs one hash.

**Error envelope**

```json
{ "error": { "code": "validation_failed", "message": "validation failed", "request_id": "…", "details": [ { "code": "invalid_id", "path": "/definition/nodes/0/id", "message": "…" } ] } }
```

- `code` is part of the contract, and clients branch on it. `message` is for humans and never includes internal errors. `request_id` matches the `X-Request-ID` response header and the server logs. The server generates it and ignores any value the client sends.
- `details[].path` is a JSON Pointer (RFC 6901) into the request body. When publishing, it points into the stored definition of the published version.
- Status mapping: 400 malformed request, 401 authentication (always with a `WWW-Authenticate: Bearer` challenge), 403 authorization, 404 not found (also for another workspace's resources and for paths that match no route), 405 wrong method (with `Allow`), 409 state conflict, 413 body too large, 422 validation, 429 rate limit, 503 overload. Every one of them uses the envelope, including the router's own 404 and 405.

**Pagination**

- Lists return `{ "items": [...], "next_cursor": "…" | null }`. `?limit=` accepts 1–100, defaults to 50, and returns `400` when out of range. `?cursor=` takes the previous `next_cursor` as an opaque value.
- The cursor encodes the last item's sort key (keyset pagination), so every page costs the same and no row repeats or disappears between pages. Workflows are sorted by `updated_at DESC, id DESC`.

## Consequences

- Clients must send `X-Workspace-ID` and handle `403` when a membership changes. Role changes take effect on the next request, not when the token expires.
- Each workspace-scoped request costs one membership lookup. That is acceptable at MVP scale, and it is the price of not putting roles in the token.
- The in-memory limiter is per process. With more than one API instance, or behind a proxy, it has to be revisited (tracked for Milestone 5).
- A workflow edited while a client walks the list moves to the front, so that client may miss it or see it twice. That is acceptable for a UI list. Listing views that need a consistent snapshot would need another approach.
