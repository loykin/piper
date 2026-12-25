# Agent tokens: connecting AI agents over MCP

> Status: Implemented. The tree holds the lasting rules:
> [ADR 0011](../decisions/0011-agent-tokens-authenticate-only-mcp.md) (the
> decision),
> [components#projects-auth](../architecture/components.md#projects-auth)
> (the token, its owner and lifecycle, `membership_role`),
> [components#api](../architecture/components.md#api) and
> [api-conventions](../playbooks/backend/api-conventions.md) (the MCP route,
> its edge check and CORS, one public path per project route),
> [contract-mcp](../architecture/components.md#contract-mcp) (methods,
> sessions, versions), [notebooks#access](../playbooks/backend/notebooks.md#access),
> [components#ui](../architecture/components.md#ui) (the Agent Access page),
> and the README section "Connect an AI agent (MCP)". This doc keeps only
> why.

## Problem

- The MCP endpoint accepted only Piper's 15-minute browser JWT, so no MCP
  client could stay connected (usability T15 failed).
- The endpoint was off by default (`mcp.enabled`), turning it on also
  required `mcp.allowed_origins`, and the UI could not tell whether the
  owning Member served it.
- `initialize` rejected every protocol version but `2025-11-25` instead of
  negotiating, so `2025-06-18` clients failed.
- No screen showed the endpoint or a client setup, and "MCP Executions"
  named the page after the protocol rather than what it holds.

## Non-goals

- No MCP OAuth 2.1 (resource server, dynamic client registration); it stays
  [jupyter-mcp-execution §9.2](jupyter-mcp-execution.md) stage 2.
- Agent tokens open nothing but the MCP endpoint: not the REST API, the
  browser proxies, `/store` or system routes.
- No new MCP tools, no standalone SSE stream, no MCP Tasks.
- No tokens for host-supplied authenticators; the capability is the
  built-in provider's.

## Why a new credential

- **Access JWT**: the browser credential for every route, not revocable one
  at a time; making it long-lived makes every session long-lived.
- **Refresh token**: rotates on every use, so a client would have to speak
  Piper's login protocol.
- **Workload project token** (`ppt1.`): an execution-plane HMAC for
  `/store`, with no user or role, and not stored, so not revocable.
- **Credentials**: outbound secrets stored decryptably; an inbound secret
  must be stored only as a hash.

"Agent token" says what it is for and avoids "access token" (the JWT) and
"project token" (the workload token).

## Key choices and why

- **Held by a member, in their own name.** The holder needs a
  `project_members` row, even a system admin, so a long-lived credential
  never carries system-admin reach. The UI therefore reads the caller's
  `membership_role`, not the effective `role`, for token creation.
- **Role is a ceiling, not stored truth.** Each use is min(token role,
  current membership), so a demotion applies at once. The FK to
  `project_members` cascades, so a removed member's tokens are gone and do
  not return if the user is re-added.
- **SHA-256, not a slow hash.** The secret is 256 random bits; there is
  nothing to slow down.
- **Accepted only on the MCP route.** Every other route reads only the
  session credential, so a leaked token reaches one project's MCP tools.
  Widening later is one change at the authenticate step.
- **`mcp.enabled` removed.** The token is the access control and the
  project's execution policy decides what agents may run; a second switch
  only made the endpoint undiscoverable.
- **One public path, edge check first.** The MCP Origin/Host policy is the
  Home's, on the request the client sent. The Member mounts MCP only under
  `/api/projects/{p}/`, so no second path reaches it around that check, and
  the edge runs before authentication so a browser preflight from an
  allowed origin can be answered.
- **MCP calls are not recorded for idempotent replay.** A record would store
  every response, notebook content included. `piper_execute_notebook` and
  `piper_execute_cell` take their own `idempotency_key`, scoped to the
  requester; the other tools are safe to repeat.
- **The negotiated version is the session's.** It is settled once at
  `initialize`, so later requests are compared with it, not with the
  supported set. Neither supported version has JSON-RPC batches.
- **`.mcp.json` reads the token from the environment.** The file is meant
  to be committed; the one-off `claude mcp add` command keeps the token
  inline because it is run, not stored in the repository.

## Alternatives

- **Tokens on every project route**: serves scripts and CI too, but makes
  every route reachable by a long-lived credential when only agents asked.
- **Store the role and trust it**: a demoted member's tokens would keep the
  old role.
- **FK only to `users` and `project_directory`**: a removed member's tokens
  would linger and revive on re-add.
- **Tokens for system admins without membership**: system-admin reach in a
  long-lived credential.
- **Keep `mcp.enabled` and report it per Member**: every operator must opt
  in, and the UI needs an "off here" state.

## Product trade-offs (decided)

1. `mcp.enabled` removed. An operator who wants no agent execution sets
   `notebook_execution.mcp_policy: disabled`; read tools stay open to token
   holders.
2. Tokens only on MCP, not the whole project API.
3. Expiry required, 1–365 days; no "never", so a forgotten token does not
   live as long as the membership.
4. Executions record the holder and the MCP client name, not the token id
   (that would need a new signed delegation field); a token's own trail is
   `last_used_at`.
5. Viewers may create viewer-role tokens: a read-only agent is useful.
