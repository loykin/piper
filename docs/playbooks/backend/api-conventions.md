# HTTP API conventions

> Read this when: adding or changing an HTTP handler, route, response shape, or API client.
> Parent: [components.md#contract-rest](../../architecture/components.md#contract-rest);
> the last section refines [contract-workload-proxy](../../architecture/components.md#contract-workload-proxy)

[`docs/reference/openapi.yaml`](../../reference/openapi.yaml) is the machine-readable contract. New handlers and clients
must follow these rules so standalone and federated routing expose the same API.

- Project-owned resources live below `/api/projects/{project_id}`. System-owned
  resources live below `/api/system`; authentication endpoints live below
  `/api/auth`.
- Resource paths use plural nouns (`/pipeline-templates`, `/uploads`).
  A per-project singleton setting is the one singular exception
  (`/notebook-execution-policy`). Use a nested `POST /{resource}/{id}/{action}`
  only when the operation is not ordinary CRUD.
- Once created, a resource is addressed by its own id at its own collection
  (`/notebook-executions/{id}`), even when it belongs to a parent (an
  execution's notebook). Clients must not need the parent's name to read or
  act on it. Keys that contain `/` use a catch-all path
  segment (`/uploads/{name}/files/{path}`), never a `?key=` query.
- `PATCH` changes some fields and leaves the rest; `PUT` replaces the whole
  resource or document. Pick by what the handler does, not by habit.
- JSON fields and query parameters use `snake_case`.
- Every error answer (4xx, 5xx) is one shape, `httpx.ErrorResponse`
  (`{"error":"message"}`, plus `code` and `retryable` for a failure a
  client acts on), the spec's `Error` schema. Write it with
  `httpx.Error(c, status, msg)`, `httpx.AbortError`, or
  `c.JSON(status, httpx.ErrorResponse{…})` when it carries a code — never a
  `gin.H`/map or a JSON literal (`TestErrorBodiesAreErrorResponse`). Every
  4xx/5xx response an operation documents has the body `$ref Error`
  (`TestOpenAPIErrorResponsesReferenceError`).
- `GET` returns `200`; a collection returns a JSON array — `[]` when empty,
  never `null` (`list_contract_test.go`) — and a detail endpoint
  returns its documented resource or detail envelope. Clients must not accept
  undocumented legacy response unions.
- A list that can grow takes one query: `limit` (1 to 200, 50 when left out),
  `offset`, `search` (contained, any case, taken literally), `sort` (a name of
  the list, `-` in front for descending) and exact filters named like the
  field. Anything else in the first four is 400, and `X-Total-Count` is always
  sent. Read it with `httpx.ListQuery`, answer with `httpx.WriteList`, and
  declare the list's searched columns, sort names and key in
  `store/listsql/lists.go`, once for both databases. A repository's `List`
  returns `listing.Page[T]`; a zero `listing.Query` is the whole list, for the
  server's own use. A list bounded by its parent is named in
  `boundedLists` (`TestListsShareOneContract`); everything else follows the rule
  ([list-queries](../../design/list-queries.md)).
- A row of a list has no YAML; the detail does. A row names what it points to
  (a run its schedule), so that no page loads another list for a name.
- A `POST` that creates one or more resources returns `201`, including action
  endpoints such as rerun, backfill, and new viewer creation. An
  idempotent viewer open that returns an already-running resource returns `200`,
  and so does an action on an existing resource (cancel, retry). A
  successful mutation with no response body returns `204`. `DELETE` returns
  `204` unless it starts an asynchronous operation represented by a resource.
- Retriable mutations accept `Idempotency-Key`. Within a project the key
  belongs to the caller who used it: that caller's repeated identical
  request returns the original result, and reuse with different content, or
  by another caller, returns `409 Conflict`, never the stored response. The
  route's role is checked first, on a retry too: a refused request gets its
  `403`, is not recorded and does not use the key
  (`TestRefusedMutationsLeaveNoRecord`). A record is kept for 24 hours
  (`projectclient.MutationRetention`); each new claim deletes older ones.
  A key is at most 128 characters, longer answers `400`. All of this is the
  middleware's (`projectclient.RecordMutations`): a handler never reads the
  header or keeps a record of its own. When the first attempt died before
  its response was recorded, the retry runs the handler again under the same
  operation id (`projectclient.OperationID(ctx)`). Every route that starts
  runs passes it to the run lifecycle, whose `startOnce` is the one rule: a
  single run takes the operation id, one of several (sweep, backfill) an id
  derived from it and its trial index or tick, and a run that exists is the
  answer and is not dispatched again (`TestOperationStartsItsRunsOnce`,
  `TestInterruptedOperationContinues`, `TestOperationRaceStartsOneRun`,
  `TestReclaimedRunSubmitStartsOneRun`). A new way to start runs on request
  goes through `startOnce` too.
- A recorded mutation does not depend on its caller's connection: once the
  key is claimed the handler's context is not cancelled when the client or
  the Home goes away, so it finishes and the retry gets its real result
  (`TestMutationOutlivesItsCaller`). A recorded handler must therefore not
  wait for something that only its caller leaving would end. Shutting the
  execution plane down does cancel it and leaves the claim incomplete, so a
  retry after 30 seconds runs it again under the same operation id
  (`TestShutdownLeavesAMutationUnrecorded`).
- The first response is stored whatever its status, a `5xx` included, and
  the same key returns it for 24 hours: a key stands for one attempt, and a
  new attempt takes a new key (the rule Stripe documents for this header).
  The Home's own answers are not recorded: after its `503` for an
  unreachable Member (or a `502` for a relay that broke) the client retries
  with the same key, and gets the first attempt's result if the Member had
  received it.
- Member-owned (execution-plane) project routes are registered only on the
  Member project router (`newMemberProjectRouter`), never on the Home
  router. The Home serves only control-plane routes; every other
  `/api/projects/{p}/…` or `/projects/{p}/…` path falls to its NoRoute relay
  (`relayProject`), which authenticates, checks the project role and relays
  to the owning Member — the Local Member too, over the in-process
  transport. A new Member route therefore needs no Home change, and nothing
  project-scoped is answered from the Home's process.
- Every project route has exactly one public path, and the Member project
  router mounts it there; the Home relays the path unchanged. The JSON API
  (MCP and the event stream included) lives under
  `/api/projects/{p}/…`, the browser proxies (notebook, viewer, predict)
  under `/projects/{p}/…`. The other form of a path answers 404 at the
  owner, so a policy the Home applies on one path's route cannot be
  bypassed through the other.
- The relay is one HTTP stream for every project request: bodies, `Range`
  and other headers (minus Piper's credentials), downloads and SSE pass
  through unbuffered. The owner's router applies each route's body limit.
  A handler that streams (SSE) must write its own loop and flush each
  write; it must not rely on `http.CloseNotifier` (so not `gin.Context.Stream`),
  which the tunnel's writer does not provide.
- The Home adds an `Idempotency-Key` to every project mutation that lacks
  one. The Member project router records it (`projectclient.RecordMutations`)
  for the JSON API routes, which it registers behind that middleware;
  uploads and files (file bodies), MCP, the event stream and the browser
  proxies are registered beside it and are not recorded. MCP is JSON-RPC,
  not a REST mutation: its responses carry notebook content, which must not
  be stored, and an MCP tool that creates something takes its own
  `idempotency_key`, scoped to the requester (`TestMemberRouterDoesNotRecordMCP`).
- A route that needs the browser's `Origin`/`Host` (MCP) is checked at the
  Home's edge, against the request the client sent; the Member does not
  check it. MCP is the one project path the Home routes explicitly (Origin
  and Host check with CORS, then authenticate, authorize and the same relay
  step); the NoRoute relay has no MCP case. The edge check runs before
  authentication: it refuses a disallowed `Origin` or `Host` with 403, and
  for an allowed origin answers the CORS preflight (204) and adds
  `Access-Control-Allow-Origin` (no credentials mode) to the response.
- A create that must be unique relies on the database's unique key, not a
  read-then-insert check: the repository maps `store.IsUniqueViolation`
  (SQLite 2067/1555, Postgres 23505; the one place either driver's code is
  read) to the domain's conflict error, which the handler answers as 409.
- Renaming or reshaping a published endpoint requires an explicit compatibility
  window in the OpenAPI contract and tests. Do not leave silent aliases or
  frontend-only compatibility branches behind.
- An operation has one response shape. A sub-collection is its own
  endpoint (a run's steps are `GET /runs/{id}/steps`), never a query flag
  that adds fields to the parent's response.
- A lookup of an unknown id answers `404` — never `500`, and never `200` with
  an empty list for a sub-collection of a missing parent (`/runs/{id}/steps`).
  Repository convention: a `Get`/`Find` for a missing row returns `(nil, nil)`
  — no row is not an error — and any returned error is a real failure (the
  shared repository suites check this on both SQLite and Postgres). Handlers
  use `httpx.LookupFailed(c, err, found, msg)`: an error is a 500, a nil (or
  out-of-scope) result is a 404. The UI shows "Not Found" only for a 404, so
  mapping a database error to 404 tells the user the resource was deleted.
  `missing_resource_contract_test.go` walks every parameterized route with
  unknown ids.
- A resource looked up by id alone (notebook volumes) must be checked
  against the URL's project; another project's resource answers 404.
- An unexpected failure answers through `httpx.InternalError(c, err, msg)`: the
  full error is logged with a short reference id, and the response is only
  `{"error":"<msg> (ref 3f9a2c1b)"}`. Never put `err.Error()` in a 500 body —
  raw errors carry SQL, file paths, and upstream response bodies — and grep
  the server log for the ref a user reports instead.
  `internal_error_contract_test.go` fails on a 500 built from a value.
  Expected failures (404, 409, 400 validation) keep their specific message.
  Every route that starts runs answers through `run.WriteError`: the run
  lifecycle marks the caller's mistakes with `pipeline.InvalidRunInput`, and
  an unmarked error is a 500 (`TestRunStartErrorsAnswerWhatTheyAre`).
  A `401` or `403` is an answer about the caller: a store that fails while
  the credentials, the role or the membership are checked is a 500. An
  implementation of the `internal/security` interfaces says "no" with
  `security.RefusedError`; any other error is an internal failure, and
  `security.RespondAuthenticationError` / `RespondAuthorizationError` are the
  only mapping to a status. Access is denied either way
  (`TestStoreFailureIsNotARefusal`, `TestAuthErrorsAnswerWhatTheyAre`).
- Decode request bodies with `httpx.BindJSON`, whose 400 names the JSON field
  ("type is required") instead of the validator's Go-side text.
- Each API resource has one response type owned by its domain package
  (`serving.ServiceResponse`, `run.RunResponse`, `upload.Response`), built by
  one constructor (`NewServiceResponse`, `NewRunResponses`). The constructor
  is the only place the wire shape is decided; handlers serialize only
  these types and never call a redaction helper themselves.
  A definition a user submitted goes out exactly as stored ([ADR
  0012](../../decisions/0012-definitions-are-returned-as-stored.md)): every
  YAML document in a response (a string field named `yaml` or `*_yaml`:
  runs, schedules, services, templates, notebook servers, histories) and a
  run's or schedule's `params_json`. An editor that opens a definition and
  saves it again round-trips. Secrets do not belong in a definition: an env
  entry references a project credential by name (`valueFrom.credentialRef`,
  see the README's "Secrets in manifests"). `redact` is for runtime output
  only: log lines, error and diagnostic messages, metric keys, values
  exported to an outside system.
  `TestResponseYAMLIsAsStored` finds every response type with a YAML field,
  requires a row building it through its constructor, and fails unless a
  planted `password: …` line comes back byte for byte.
  A persistence model (a struct with `db` tags) carries no `json` tags and
  never reaches `c.JSON`: a model on the wire leaks every column added later
  and leaves redaction to each handler.
- A request body is likewise a dedicated type owned by the handler's domain
  (`schedule.CreateRequest`, `execplane.StorageTestRequest`), never a config
  struct or a model.
- No response field carries a secret value: report a secret as set or not
  (`token_set`) and redact URLs. Request bodies (login, credential data) are
  the only place a secret crosses the API, with one exception: the create
  that issues a credential answers its secret once (`AgentTokenCreated`, the
  201 of `POST /agent-tokens`). A definition is not a secret field: it is
  returned as the user wrote it, and a secret written inline in it is the
  user's choice against the credentialRef rule above.
  `TestOpenAPIResponsesCarryNoSecrets` fails on a string field named like a
  secret (token, password, secret, api_key, dsn, …) in any response type;
  there is no allow-list, so reshape the field rather than exempting it. The
  issued-credential body is bound as `createdSecretSchema`: its only secret
  field is the top-level `secret`, and it may answer only a POST 201.
- Every JSON request and response body in `docs/reference/openapi.yaml` is a
  `$ref` to `components.schemas` (or an array of one), never an inline
  object: only a component is mapped to a Go type and checked.
  `TestOpenAPIBodiesAreComponentSchemas` fails on an inline body.
- Every `components.schemas` entry maps to the Go type its handler
  serializes or decodes in `openAPISchemaTypes` (`openapi_schemas_test.go`);
  `TestOpenAPISchemasMatchGoTypes` fails when they differ,
  `TestOpenAPISchemaTypesAreNotPersistenceModels` when a mapped type reaches
  a `db`-tagged struct, and `TestPersistenceModelsHaveNoJSONTags` when a
  struct under `internal/` has both tags. Change the schema, the Go type and
  the frontend type in the same change.
- Every enum in the spec (schema properties, response headers, query
  parameters) has a row in `openAPIEnumValues` (`openapi_enums_test.go`)
  naming the Go constants of the values' owner (`run.StepDone`,
  `workloadlog.StreamCombined`); `TestOpenAPIEnumsMatchGo` fails when a value
  is on one side only or an enum has no row. A new enum value is a Go
  constant first, written through that constant, then the spec.
- `openapi_routes_test.go` fails when a registered JSON route is missing from
  `docs/reference/openapi.yaml` or the spec documents a route the server no longer
  registers — update both in the same change.

## Project roles

- Every operation under `/api/projects/{project_id}/` declares its minimum
  project role in `docs/reference/openapi.yaml` as `x-piper-role:
  viewer|member|admin`, read-only routes included. The route enforces it:
  the Home's relay and `project.Require` floor every project route at
  viewer, and a Member handler registers each route on the group of its role
  (`project.RoleRoutes`). The Member router composes those groups in one
  place, role check first and the idempotency recorder after it; a handler
  adds no `project.RequireRole` of its own. The Home's member routes and the
  notebook browser proxy, which have no role groups, add it where they are
  registered.
  Browser routes the spec does not document as operations (the notebook,
  viewer and predict proxies under `/projects/{project_id}/`, and MCP)
  declare theirs in the spec's top-level `x-piper-browser-routes` list
  (`path`, `role`; every method at the path shares one guard). The Go
  contract test and the UI's generated role table both read that list; a
  new browser route adds an entry there, never a table in a test or a
  role hard-coded in the UI.
- Agent tokens (`piper_agent_…`) authenticate only the MCP route
  (`ANY /api/projects/{project_id}/mcp`, the Home's `authenticateMCP`); every
  other route reads only the session credential, so an agent token there
  answers 401. A token's identity is scoped to its project and role ceiling
  (`security.Identity.ProjectScope`), which only the Authorizer applies.
- `TestProjectRoutesEnforceDeclaredRole` walks every project route through
  the Home with built-in auth: a route with no declared role fails, a
  caller one role below answers 403 (below viewer: a signed-in non-member;
  no identity: 401), a caller at the role does not.
- Role names are parsed and rendered only by `security.ParseProjectRole`
  and `ProjectRole.String`; an unknown role in a request answers 400.
- A system-admin route uses `security.RequireSystemAdmin(authorizer)`
  (401 without an identity, 403 otherwise; every caller in trusted mode).

## Calling user-entered URLs

- A URL a user enters and the server later calls (a webhook or Slack
  notification destination, an MLflow tracking URI) is checked only by
  `internal/outbound`: `Policy.CheckURL` when it is written, and requests go
  through a client from `Policy.Client`, which re-checks every resolved
  address at dial time (DNS rebinding), never follows redirects and ignores
  proxy environment variables. Don't write a scheme/host/IP check or a
  dialer of your own, because the copies drift and each one needs its own
  override keys.
- The policy is the installation's `outbound:` config block
  (`execplane.Config.Outbound`), passed in at construction from
  `internal/execplane`, never read from a package global or set later
  through a setter. Its keys only exempt destinations from the non-public
  address block (`trusted_hosts`, `trusted_cidrs`) or allow http
  (`allow_http`); there is no allow-list that restricts public destinations.
  Every refusal names the key that lifts it, and matches
  `errors.Is(err, outbound.ErrRefused)`: treat it as a configuration error,
  not a retryable failure. Tests: `internal/outbound/outbound_test.go`.
- Endpoints an administrator configures in the server config (storage,
  stats backends, Jupyter, probes) are not user-entered and don't use it.
- `scripts/check-outbound.sh` (run by `make lint`) fails on IP address
  classification (`IsPrivate`, `IsLoopback`, …) in non-test Go outside
  `internal/outbound`, and on an HTTP client, transport or dialer built
  outside an allow-list of packages that call admin-configured or internal
  endpoints. A new package that calls a user-entered URL uses
  `outbound.Policy.Client`; one that calls an admin-configured or internal
  endpoint is added to the script's allow-list with the endpoint it calls.

## Proxies to workloads and Members

- Forward a browser request out of Piper only through
  `tunnelproxy.ServeReverseProxy` (to a workload) or `tunnelproxy.ServeHTTP`
  (over the member tunnel). Both call `tunnelproxy.StripPiperCredentials`
  (`internal/tunnelproxy/request.go`) before any policy runs, removing every
  credential Piper accepts: the `Authorization` header and the
  `auth.AccessCookie` / `auth.RefreshCookie` cookies (`internal/auth/handler.go`).
  Piper reads no token from the query string. Everything else, including the
  workload's own cookies and query parameters, is kept. Don't write a new
  `httputil.ReverseProxy` or copy header handling into a policy, because the
  access cookie has path `/` and a workload runs user code that would
  capture the session of whoever opens it.
- If Piper starts accepting a credential somewhere new (another cookie, a
  header, a query parameter), extend `StripPiperCredentials` in the same
  change.
- A Member authenticates the Home by the signed delegation, never by the
  user's cookie; Member-side handlers must not read user credentials.
- Checks: `TestStripPiperCredentials*` (`internal/tunnelproxy`),
  `TestProxyNotebookStripsPiperCredentials`,
  `TestProxyNotebookWebSocketStripsPiperCredentials`,
  `TestProxyStripsPiperCredentials` (`internal/serving`),
  `TestTunnelProjectHTTPStreamStripsPiperCredentials` (`internal/membertunnel`).
