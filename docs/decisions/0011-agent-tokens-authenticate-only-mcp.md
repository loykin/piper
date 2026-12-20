# 0011. Agent tokens authenticate only the MCP endpoint

- Status: Accepted
- Date: 2026-12-21

## Context

An MCP client needs a credential that outlives Piper's 15-minute session
JWT and that the client can send as a static bearer header. None of the
existing credentials fits: the session JWT is the browser credential for
every route and cannot be revoked one at a time, the refresh token rotates
on every use, the workload project token (`ppt1.`) is an execution-plane
HMAC with no user or role, and stored credentials are outbound secrets.
A new long-lived inbound credential is needed, and its reach has to be
decided: every project route, or only the endpoint agents use. The design
is [mcp-access-tokens](../design/mcp-access-tokens.md).

## Decision

1. An **agent token** (`piper_agent_` + 64 hex characters) is created by a
   user for themselves in one project. Its holder must be a member of that
   project; a system admin who is not a member cannot create one.
2. Its role is at most the holder's membership role at create, and each
   use is capped again at min(token role, current membership role). The
   identity it yields is the holder's, never a system admin, with a
   `security.Identity.ProjectScope` that only the Authorizer applies
   (another project → 403).
3. Expiry is required, 1–365 days. Only a SHA-256 hash is stored, in the
   control plane's `agent_tokens`, whose FK to `project_members` cascades.
   Revoke is a hard delete ([ADR 0002](0002-no-general-soft-delete.md)).
4. The token is accepted **only** on the Home's MCP route
   (`ANY /api/projects/{p}/mcp`, `authenticateMCP`). Every other route
   reads only the session credential, so an agent token there answers 401.
   The Home verifies the token and relays with a delegation for the holder;
   the Member never sees it.
5. With the token as the access control, `mcp.enabled` is removed: every
   execution plane serves MCP, and the project's execution policy decides
   whether agents may run code.

## Alternatives considered

- **Accept agent tokens on every project API route.** It would also serve
  scripts and CI, but it makes every route reachable by a long-lived
  credential when only agents asked for one. Widening later is a change to
  one authenticate step.
- **A longer-lived session JWT.** Every browser session would become
  long-lived, and none could be revoked on its own.
- **MCP OAuth 2.1 (resource server, dynamic client registration).** The
  standard answer, but a much larger surface; it stays future work
  ([jupyter-mcp-execution §9.2](../design/jupyter-mcp-execution.md)).
- **Keep `mcp.enabled` as an installation kill switch.** Each operator
  would have to opt in and the UI would need to show where MCP is off. An
  operator who wants no agent execution sets
  `notebook_execution.mcp_policy: disabled`; read tools stay open to token
  holders.

## Consequences

- A leaked token reaches one project's MCP tools with at most its role,
  until it expires, is revoked, or the holder loses the membership.
- Executions record the holder (`requested_by`) and the MCP client name,
  not the token id; a token's own trail is `last_used_at`.
- Trusted mode (no authenticator) has no tokens; the endpoint is as open as
  every other route there.
- Rules: [api-conventions#project-roles](../playbooks/backend/api-conventions.md#project-roles),
  [notebooks#access](../playbooks/backend/notebooks.md#access); owner:
  [components#projects-auth](../architecture/components.md#projects-auth).
