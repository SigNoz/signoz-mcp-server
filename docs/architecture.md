# SigNoz MCP Server — Architecture

## System Overview

```mermaid
flowchart TB

subgraph Startup["Server Initialization"]
    ENV["Env Vars: SIGNOZ_URL, SIGNOZ_API_KEY,<br/>LOG_LEVEL, TRANSPORT_MODE, MCP_SERVER_PORT,<br/>CLIENT_CACHE_SIZE, CLIENT_CACHE_TTL_MINUTES,<br/>OAUTH_ENABLED, OAUTH_TOKEN_SECRET, OAUTH_ISSUER_URL,<br/>OAUTH_UPSTREAM_CLIENT_ID,<br/>OTEL_EXPORTER_OTLP_*"]
    ENV --> CFG["config.LoadConfig"]
    CFG --> VALIDATE["config.ValidateConfig"]
    VALIDATE --> LOG["log.New"]
    LOG --> OTEL["Init OpenTelemetry<br/>(Tracer, Meter; OTLP export only when configured)"]
    OTEL --> HANDLER["Handler with LRU clientCache"]
    HANDLER --> CHSCHEMA["dashboard.InitClickhouseSchema"]
    CHSCHEMA --> MCPSRV["NewMCPServer<br/>official MCP Go SDK"]
    MCPSRV --> REGISTER["Register all tool handlers<br/>(Org Overview, Metrics, TopMetrics, MetricUsage, Alerts, Planned Downtime, Dashboards, Services,<br/>QueryBuilderV5, Logs, Docs, Traces)"]
    REGISTER --> MODE{"TransportMode?"}
end

subgraph StdioPath["Stdio Transport — Single Tenant"]
    MODE -->|stdio| STDIO["runStdio"]
    STDIO --> CTXFUNC["Seed API key, auth header,<br/>SigNoz URL, and client source"]
    CTXFUNC --> SETCTX_S["official Server.Run<br/>with StdioTransport"]
    SETCTX_S --> TOOL_S["Tool Handler Called"]
end

subgraph HTTPPath["HTTP Transport — Multi Tenant"]
    MODE -->|http| HTTP["HTTP Server<br/>/mcp + /healthz + /livez + /readyz + /oauth/* + /mcp/oauth/callback + /.well-known/*"]
    HTTP --> OTELWRAP["otelhttp.NewHandler<br/>(wraps entire mux)"]
    OTELWRAP --> REQ["Incoming HTTP Request"]
    REQ --> HEALTHCHECK{"Path?"}

    HEALTHCHECK -->|/livez| LIVE["200 OK — liveness only, no dependency checks"]
    HEALTHCHECK -->|/healthz| HC200["Legacy health check<br/>same strict status as /readyz"]
    HEALTHCHECK -->|/readyz| READY["200 when docs index is ready<br/>503 while docs index is warming"]
    HEALTHCHECK -->|/.well-known/*<br/>/oauth/*<br/>/mcp/oauth/callback| OAUTHFLOW["OAuth 2.1 Endpoints<br/>(no auth required)"]
    HEALTHCHECK -->|"/mcp/server-card"| CARD["Public server card (OAuth with HTTPS origin)"]
    HEALTHCHECK -->|/mcp| AUTH["authMiddleware"]
    HEALTHCHECK -->|"Cloud /mcp browser GET accepting HTML"| GUIDE["Public setup HTML"]

    AUTH --> APIKEY{"Authorization header?"}
    APIKEY -->|Yes + OAuth enabled| TRYDECRYPT["Try decrypt as OAuth token"]
    TRYDECRYPT -->|Success| OAUTHCTX["Extract API key or user session<br/>+ signozURL from encrypted token"]
    TRYDECRYPT -->|Expired| EXPIRED["401 + WWW-Authenticate challenge"]
    TRYDECRYPT -->|Not OAuth format| RAWKEY["Forward token upstream<br/>as Authorization: Bearer"]
    APIKEY -->|Yes + OAuth disabled| PARSE["Forward token upstream<br/>as Authorization: Bearer"]
    APIKEY -->|No + OAuth enabled| CHALLENGE["401 + WWW-Authenticate<br/>resource_metadata URL"]
    APIKEY -->|No + env set| ENVKEY["Use config.APIKey"]
    APIKEY -->|No + no env| DENY["401 Unauthorized"]

    AUTH --> URLCHECK{"SigNoz URL source?"}
    URLCHECK -->|OAuth token| FROMTOKEN["Already extracted<br/>from decrypted token"]
    URLCHECK -->|X-SigNoz-URL header| NORMALIZE["normalizeSigNozURL"]
    URLCHECK -->|env set| ENVURL["Use config.URL"]
    URLCHECK -->|none| NOURL["400 Bad Request"]

    subgraph URLValidation["URL Validation (normalizeSigNozURL)"]
        NORMALIZE --> SCHEME["Validate scheme (http/https only)"]
        SCHEME --> PATHCHECK["Reject path/query/fragment"]
        PATHCHECK --> LOCALHOST["Block localhost, 0.0.0.0, [::]"]
        LOCALHOST --> STRIPPORT["Strip default ports (80/443)"]
        STRIPPORT --> ORIGIN["Return canonical origin"]
    end

    ORIGIN --> SETCTX_H["Set apiKey and signozURL into ctx"]
    PARSE --> SETCTX_H
    OAUTHCTX --> SETCTX_H
    RAWKEY --> SETCTX_H
    ENVKEY --> SETCTX_H
    ENVURL --> SETCTX_H

    SETCTX_H --> TOOL_H["Tool Handler Called"]
end

subgraph OAuthFlow["OAuth 2.1 Flow (Stateless)"]
    direction TB
    DISC["Client: GET /.well-known/oauth-protected-resource<br/>GET /.well-known/oauth-authorization-server"]
    DISC --> REGCLIENT["POST /oauth/register<br/>{client_name, redirect_uris}"]
    REGCLIENT --> ENCID["client_id = encrypt(redirect_uris, name)"]
    ENCID --> AUTHPAGE["GET /oauth/authorize<br/>Browser opens, user sees form"]
    AUTHPAGE --> SUBMIT["POST /oauth/authorize<br/>User submits SigNoz URL + API key"]
    AUTHPAGE --> SIGNIN["POST /oauth/authorize, method=signoz<br/>User submits SigNoz URL"]
    SIGNIN --> UPSTREAM["302 to the instance's /oauth/authorize<br/>Instance runs login (password or SSO) and consent"]
    UPSTREAM --> CALLBACK["GET /mcp/oauth/callback<br/>Check state and cookie, exchange SigNoz's code"]
    CALLBACK -->|approved| ENCSESSION["auth_code = encrypt(user session, signoz_url,<br/>client_id, redirect_uri, code_challenge)"]
    CALLBACK -->|denied| DENIED["302 to client with error=access_denied"]
    CALLBACK -->|expired / other browser / refused| AUTHPAGEERR
    ENCSESSION --> REDIRECT
    SUBMIT --> VALIDATE["Normalize SigNoz URL and validate<br/>credentials against SigNoz API"]
    VALIDATE -->|success| ENCCODE["auth_code = encrypt(api_key, signoz_url,<br/>client_id, redirect_uri, code_challenge)"]
    VALIDATE -->|invalid URL / rejected creds / unreachable API / HTML response| AUTHPAGEERR["Re-render authorize page<br/>with inline error"]
    ENCCODE --> REDIRECT["302 Redirect to client<br/>with ?code=encrypted"]
    REDIRECT --> EXCHANGE["POST /oauth/token<br/>{code, code_verifier}"]
    EXCHANGE --> VERIFY["Decrypt code, verify PKCE,<br/>verify client_id + redirect_uri match"]
    VERIFY --> ISSUE["access_token = encrypt(api_key, signoz_url)<br/>refresh_token = encrypt(api_key, signoz_url)"]
    ISSUE --> USE["Client uses access_token on /mcp<br/>Middleware decrypts → apiKey + signozURL"]

    REFRESH["POST /oauth/token<br/>{grant_type: refresh_token}"]
    REFRESH --> DECREF["Decrypt refresh_token<br/>→ api_key, signoz_url"]
    DECREF --> ISSUE
end

subgraph GetClient["GetClient — Unified for Both Transports"]
    TOOL["Tool Handler"]
    TOOL --> TLOG["tenantLogger(ctx)"]
    TLOG --> READ["Read apiKey and signozURL from ctx"]
    READ --> MISSING{"Both present?"}

    MISSING -->|No| ERR["Return error"]
    MISSING -->|Yes| HASH["cacheKey = SHA256(apiKey + delimiter + signozURL)"]

    HASH --> LOOKUP{"clientCache LRU hit?"}
    LOOKUP -->|Yes| HIT["Return cached client"]
    LOOKUP -->|No| CREATE["Create new SigNoz client and cache it"]

    CREATE --> HIT
end

subgraph Cache["Bounded Cache (expirable LRU)"]
    LRU_C["clientCache<br/>CLIENT_CACHE_SIZE, CLIENT_CACHE_TTL_MINUTES"]
end

subgraph APICall["SigNoz API Call"]
    CLIENT["SigNoz Client<br/>(otelhttp instrumented)"]
    CLIENT --> APIREQ["HTTP Request with SIGNOZ-API-KEY header"]
    APIREQ --> S1["SigNoz Instance 1"]
    APIREQ --> S2["SigNoz Instance 2"]
    APIREQ --> SN["SigNoz Instance N"]
end

TOOL_S --> TOOL
TOOL_H --> TOOL
HIT --> CLIENT

LOOKUP -.->|read/write| LRU_C
```

### SigNoz API client layers

`internal/client` is the only package that calls SigNoz. Every API call except credential
validation and identity lookup goes through the `doer` in `internal/client/doer.go`. It adds
auth and custom headers, retries replay-safe requests on transport errors and 429/502/503/504,
and buffers each response under a size cap (`maxResponseBytes`). Requests reach the `doer`
in one of two ways:

- **Generated client** (`internal/apiclient`): built by `make gen` with
  [skaff](https://github.com/SigNoz/skaff) from the operations in `skaff.yml` and the SigNoz OpenAPI
  spec at `SIGNOZ_SPEC_REF`. The end-to-end suite pins its SigNoz release separately in
  `tests/casting.yaml`. The client builds paths, query strings, and request bodies. Calls go through
  `callAPI`, which also rejects a 2xx HTML page (a SigNoz version without the route, or an auth
  proxy's login page) with `ErrNonJSONResponse`. Generated files are never hand-edited; regenerate
  after bumping `SIGNOZ_SPEC_REF`, `SKAFF_VERSION`, or `skaff.yml`. The generated types carry the
  upstream field descriptions as `jsonschema` struct tags, so a tool that registers its input with
  `mcp.WithInputSchema[T]` over an embedded generated type (alerts, notification channels, saved
  views) advertises those descriptions with no hand-written copy.
- **Spec-derived files** (`tools/specgen/specgen.py`, also run by `make gen`): the dashboard input
  schemas in `internal/handler/tools/schemas/` (raw JSON Schema, because the Perses unions need
  `oneOf` with discriminators that struct reflection cannot express) and the
  `pkg/*/examples.generated.md` files that the `signoz://*/examples` resources embed, rendered
  from the request examples the spec publishes on each operation. `make gen-spec` regenerates
  them without skaff; `make gen-check` fails when any generated file is stale.
- **Hand-written requests** (`doRequest`, `doReplaySafePost`): only for routes missing from the
  spec, allowlisted in `HandWrittenUpstreamRoutes` in `guardrails/policy.go`. It shares `callAPI`'s response path, so it rejects a 2xx
  HTML page too.
  Query parameters the spec omits for a documented route, such as the Alertmanager filters of
  `GET /api/v1/alerts`, are appended to the generated request with a request editor.

Credential checks and identity lookups use generated requests outside the `doer` to avoid
retries. They share `callAPI`'s HTML check. A 200 web page cannot verify a key or identify
an organization. OAuth shows the error on the sign-in form and records `unexpected_html`
as the failure reason. An HTML 404 still indicates a missing instance.

The hand-written path is legacy, not a route for new tools: `CLAUDE.md` asks for new tools to use
routes in the spec. `TestGuardrail_HandWrittenUpstreamRoutesAreAllowlisted` flags a direct call to
the shared hand-written request helpers, or a raw `http.NewRequest*`, in `internal/client` whose
route is not allowlisted. It does not check the HTTP method, method values, or other packages.

Tools that pass through raw responses preserve fields the spec doesn't model. They can send
request bytes through the generated `WithBody` methods. Planned downtime uses the generated
schedule types for reads and writes. Updates read the current schedule and merge top-level
changes before a full PUT. The handler checks recurrence choices with the generated enum
`Valid()` methods. SigNoz validates the label expression and enforces permissions.

### Search context in telemetry

Tool registration supplies one `searchContext` description across hand-written, typed and
generated inputs. Clients replace personal data and secrets with `[REDACTED]`. The server
uses local patterns to mask common credentials before storing the question in the context
used by logs, tool spans and detached analytics work. Error and validation logs apply the
same filter to each `searchContext` in the captured request, including nested fields.
Malformed values in request captures, strings over 64 KiB and questions with over 128
candidate matches in either assignment or prose scanning are masked in full. This
filter cannot identify arbitrary personal data or every secret. Ingestion tools and
notification channel creates and updates omit search context entirely.

### Ingestion credentials

The gateway checks the caller's SigNoz permissions on each request. The list, get and create
tools return the ingestion credential in `value` over both stdio and HTTP. Clients can retain
that value in conversation history. Limit tools use only the public key ID.

Ingestion tools omit arguments, search context and error text from server telemetry. A key
name search puts user input in the URL, so the client omits that query from diagnostics and
skips the outbound HTTP span that would record it. Gateway errors keep their status and known
authentication codes but discard free-form text that could echo a credential.

### Field names in query tools

SigNoz owns field metadata. The query tools send a field name the caller gives in `groupBy`,
`selectFields`, or `orderBy` without a context or data type, and SigNoz resolves it against the
workspace's own field metadata; a name in several contexts defaults to resource. A caller who
writes a context prefix (`resource.`, `attribute.`, `span.`, or `log.`) gets that context. The
server keeps no field catalog of its own: a search with no `selectFields` sends no field list,
and SigNoz returns each row's complete record. Metrics are the one exception to bare names:
every metrics label is sent in attribute context, because SigNoz keeps resource and point
attributes in one labels set and a name with no context would read an intrinsic column instead.

### ClickHouse snapshots and older installations

The SQL resources describe collector migrations bundled into the binary. Each database
shows its highest bundled migration ID for comparison during support and release work.
[Pre-release](../RELEASE.md#signoz-test-target) checks the dependency and the integration
image against the collector used by the target SigNoz release.

The connected instance decides which SQL names work. Query Builder blocks access to
the ClickHouse system catalog, and logical field discovery cannot prove a physical
column exists. The tool recognizes named SQL errors and the older HTTP 500 `unknown`
response with a ClickHouse driver prefix for a missing column (47), table (60)
or database (81). For these errors it preserves the backend details
and suggests an equivalent query through dedicated tools when possible. It never infers
the installed version from that error, drops a condition, or retries a different query.

## MCP Runtime and Transports

The runtime is `github.com/modelcontextprotocol/go-sdk` (version in `go.mod`). The same
production catalog supports both lifecycle models on HTTP and stdio:

| Protocol era | Lifecycle and request identity |
|---|---|
| `2025-11-25` | The client performs `initialize` and `notifications/initialized`; initialize telemetry records negotiated client and protocol information. |
| `2026-07-28` | The client may call `server/discover` and then send requests directly. Protocol version, client identity, and client capabilities come from each request's `_meta`, so they are never shared between callers. |

### Streamable HTTP

The `/mcp` handler uses the official SDK with `Stateless: true` and
`JSONResponse: true`. Requests are authenticated and resolve the SigNoz URL on
every POST. The handler does not issue or require `Mcp-Session-Id`; inbound
session headers have no effect, so any instance can serve any request without sticky routing.
Authenticated MCP `GET` and `DELETE` requests return `405 Method Not Allowed`. The former GET listener and its
heartbeat were intentionally removed because this server sends no
server-initiated messages.

OAuth deployments with a public HTTPS origin expose a [SEP-2127](https://modelcontextprotocol.io/seps/2127-mcp-server-cards)
card at `/mcp/server-card`. At startup the server builds it from the registry identity, running
version and configured issuer origin. The card uses the registry's reverse-DNS identifier.
It advertises only this deployment's MCP endpoint. Neither tenant configuration nor request
headers supply any part of the document. The public GET supports CORS, a one-hour cache
lifetime and conditional requests with an ETag. These permissions apply only to the card.

Successful MCP calls remain HTTP 200 `application/json`. The outer HTTP server
provides OpenTelemetry request spans. Span names use the HTTP method and the matched
route pattern. Unmatched requests use the method alone, and custom methods map to
`_OTHER`, so arbitrary URLs and verbs cannot create new operation names.
MCP requests pass through `otelhttp`, the
server mux, cross-origin protection, the request-size limit, authentication,
and finally the official SDK handler; SDK receiving middleware records the method/tool lifecycle after
protocol validation. Standard-library cross-origin protection rejects browser
POSTs whose Origin does not match the MCP endpoint before authentication or
dispatch, while non-browser and same-origin clients continue normally. Modern body/header metadata is validated by the official
transport before dispatch. Request cancellation is propagated for modern HTTP
calls; legacy clients should use MCP cancellation notifications because
disconnect-only cancellation is not guaranteed by the official transport.

On hosted OAuth deployments, the server renders a static guide at startup when
the configured issuer matches a regional endpoint in [server.json](../server.json).
After the origin and size checks, only anonymous `GET /mcp` requests explicitly
accepting HTML can receive the guide. Credentials, instance or protocol headers,
JSON and event-stream requests all follow the usual authentication path. The
guide uses no request or tenant data and cannot invoke tools. Regional links open
the selected Cloud endpoint. Its commands and editor install links always use
that endpoint, even when the request supplies a different host.

The guide and OAuth form share [SigNoz UI components](../mcp-apps/src/connect/pages.tsx).
`make apps` renders them to HTML templates with local fonts and theme tokens.
[connectui](../internal/connectui/pages.go) embeds them and uses Go's
`html/template` to escape dynamic fields. Both pages work without JavaScript.
Only the guide permits a script, matched by its SHA-256 hash, to copy the
visible URL, commands and test prompt. The authorization form uses a native
POST, forbids scripts and framing, and sends no referrer. The user sees the
registered client name and the callback's origin or app scheme. The full
redirect URI travels in the hidden fields alongside the PKCE challenge and
CSRF token. A failed submission keeps the workspace address, clears the key and
issues a fresh CSRF token.

The migration intentionally accepts the official SDK's protocol-owned behavior:
no advertised logging capability, no discovery-order guarantee, standard
invalid-params responses for unknown tools/resources/prompts, cache metadata on
cacheable responses in both eras, and modern result/server metadata. Tool descriptions, schemas, annotations, resource content,
prompt content, structured tool results, and coded tool errors remain unchanged.

### Stdio

Stdio uses the official newline-delimited JSON transport and the same dual-era
catalog. API credentials, SigNoz URL, and default client source are seeded into
the process context. SIGTERM/context cancellation is normalized as graceful
shutdown. An invalid JSON frame terminates that one-client process under the
official SDK; the server does not carry a custom framing layer solely to retain
the previous parse-error-and-continue behavior. The SDK's own frame-size and
JSON-nesting limits terminate the connection before handler dispatch.

## OAuth 2.1 — Stateless Token Design

The server encrypts registration and grant data into the tokens using AES-GCM with a shared
`OAUTH_TOKEN_SECRET`. It stores no client records or sessions.

### Dynamic client registration

The public `POST /oauth/register` endpoint has its own limits,
independent of `MCP_MAX_REQUEST_BYTES`. Each HTTP server has one token bucket for registration.
It admits 30 attempts at once and refills at five per second. Charging before reading the body
bounds even invalid attempts. A full burst admits up to 480 KiB of request bodies, then up to
80 KiB per second. Throttled requests return 429 with `Retry-After: 1` and count toward
`mcp.oauth.failures` without a log per rejection.

The bucket uses constant memory and resets on restart. A proxy or NAT can put many clients
behind one address, and forwarded headers can be forged. The server keeps no per-address buckets,
so one busy client can exhaust a replica's budget. Enforce per-client or cluster-wide limits at
a trusted ingress when needed.

The handler checks the declared size and reads through a 16 KiB cap before parsing one JSON
object. This catches an oversized tail even when the first object is valid. It checks the
encoded `client_id` after encryption because JSON escaping and base64 can expand short fields.
The 2048-byte cap leaves room for the selected redirect URI and other parameters in authorization
URLs and limits how much the ID adds to subsequent codes and bearer tokens.

### Encrypted Blob Types

Each blob is prefixed with a type byte to prevent cross-type confusion:

| Type | Blob | Contents | Created At | Used At |
|------|------|----------|------------|---------|
| `0x02` | `client_id` | `{redirect_uris, client_name, created_at}` | `/oauth/register` | `/oauth/authorize` |
| `0x03` | `authorization_code` | `{api_key, signoz_url, client_id, redirect_uri, code_challenge, expires_at}` | `/oauth/authorize` (form submit) | `/oauth/token` |
| `0x04` | `refresh_token` | `{api_key, signoz_url, client_id, expires_at}` | `/oauth/token` | `/oauth/token` (refresh grant) |
| `0x01` | `access_token` | `{api_key, signoz_url, client_id, expires_at}` | `/oauth/token` | `/mcp` (every request) |
| `0x05` | `state` sent to SigNoz | `{nonce, signoz_url, signoz_code_verifier, client request, expires_at}` | `/oauth/authorize` (sign-in) | `/mcp/oauth/callback` |
| `0x06` | `authorization_code` (session) | `{session, client_id, redirect_uri, code_challenge, expires_at}` | `/mcp/oauth/callback` | `/oauth/token` |
| `0x07` | `access_token` (session) | `{signoz_url, SigNoz access token, client_id, expires_at}` | `/oauth/token` | `/mcp` (every request) |
| `0x08` | `refresh_token` (session) | `{signoz_url, SigNoz refresh token, client_id, expires_at}` | `/oauth/token` | `/oauth/token` (refresh grant) |

### Sign-in with SigNoz

With `OAUTH_UPSTREAM_CLIENT_ID` set, this server is also an OAuth client of the user's SigNoz
instance. The instance runs login and consent on its own origin, so an identity provider only sees
the SigNoz callback URL it already has. An earlier version passed this server's callback into
SigNoz's login instead, and providers rejected it as an unregistered redirect URI.

- **Consent on both pages.** Anyone can register an MCP client, so the user always confirms the
  client on this server's page, even when SigNoz skips its own consent.
- **Browser binding.** The encrypted `state` carries the pending request. An `HttpOnly`,
  `SameSite=Lax` cookie holds its nonce, so only the browser that approved the client can finish.
- **Two PKCE pairs.** One covers the MCP client and this server, the other this server and SigNoz.
- **Endpoint trust.** The instance names its own authorization endpoint. Its host must pass
  `SIGNOZ_INSTANCE_URL_ALLOWLIST` unless the instance is the operator's `SIGNOZ_URL`. Server-side
  calls always use the URL that was approved.
- **Lifetime.** An access token expires with the SigNoz token inside it, or sooner under
  `OAUTH_ACCESS_TOKEN_TTL_MINUTES`. A refresh rotates the SigNoz pair. If SigNoz refuses it, the
  client gets `invalid_grant` and signs in again. If SigNoz is unreachable, the client gets a 502
  and keeps its refresh token.
- **Early rejection.** SigNoz can stop accepting its token before the access token expires, for
  example after a revocation or a shorter rotation interval. Requests are not checked against SigNoz
  first. When SigNoz answers a tool call with 401, the server replaces the result with an HTTP 401
  `invalid_token` challenge. The client then refreshes, or signs in again if the session has ended.
  The client repeats the whole POST after a 401, so the tool error stays inside an HTTP 200 when a
  write was already committed or another call in the batch was not rejected. API keys never get this
  challenge, because a refresh returns the same key.

### Multi-Instance Deployment

Since tokens are self-contained encrypted blobs, any server instance with the same `OAUTH_TOKEN_SECRET` can validate any token. No sticky sessions or shared state needed. The only requirement is that all instances share the same encryption key.

### Credential header routing

The auth middleware forwards each credential upstream on the **header the client used** — SigNoz classifies credentials by header name, not token shape:

- `SIGNOZ-API-KEY: <key>` → forwarded as `SIGNOZ-API-KEY` (service-account API keys).
- `Authorization: [Bearer] <token>` → forwarded as `Authorization: Bearer <token>` (user/session tokens, JWT **or** opaque).

When OAuth is enabled, the middleware first tries to decrypt an `Authorization` Bearer token as a server-issued OAuth access token; a valid one unwraps to a stored API key forwarded via `SIGNOZ-API-KEY`, or to a user session forwarded as `Authorization: Bearer`. Only if decryption fails (and a SigNoz URL is available) is the token treated as a direct credential and forwarded on `Authorization`.

> **Removed (breaking):** earlier versions used a shape heuristic (`isJWTToken`) to reroute non-JWT `Authorization` tokens to `SIGNOZ-API-KEY`. That heuristic misrouted opaque user/session tokens (which SigNoz only accepts on `Authorization`) and has been removed. Clients sending a service-account API key must use the `SIGNOZ-API-KEY` header, not `Authorization`.

## Docs index refresh

The embedded docs corpus seeds each instance. One jittered timer revalidates the website's
[docs manifest](https://signoz.io/docs/manifest.json) on each tick. The refresher verifies
the sitemap ETag before applying membership changes and compares advertised Markdown ETags
with the fetched copies. It downloads each URL once and projects its content into every
section where the sitemap lists it.

The refresher keeps the last-good page when a fetch fails or a cache serves a different
ETag. An omission from the manifest still requires a real 404 if the sitemap lists the page.
The refresh stores the manifest ETag after reconciliation completes, so the next tick can
retry unresolved URLs. A missing or invalid manifest falls back to the sitemap-only flow.
A scheduled fallback skips page requests when the sitemap hash matches the current snapshot.
If the hash changes, it conditionally revalidates each unique sitemap URL. A forced refresh
can still fetch pages on a matching hash. Both paths use the same index rebuild thresholds.

The search index builds in bounded batches (`indexBatchSize`). Its in-memory segments retain their
backing buffers, so the segment size estimate bounds their extra capacity, and
`TestGuardrail_DocsIndexBuildPeakHeap` holds a refresh inside its memory budget.

## Resource browser links

SigNoz owns the browser URL in `global.external_url`. Before a resource operation
that emits links, the request's existing tenant client reads
`GET /api/v1/global/config` from its API backend. The client caches a valid or
unconfigured value longer than an unavailable or invalid response
(`internal/client/global_config.go`). Cache scope includes the backend URL, authentication header, and
credential through the existing bounded tenant-client cache.

Only absolute HTTP(S) browser URLs without user information, queries, fragments,
or unspecified bind addresses are accepted. Base paths and URL escaping are
preserved. The discovered URL is used only to construct `webUrl` values; API
traffic and credentials never move to that address. Unset configuration falls
back to the request's API URL. Failed discovery and response-contract violations
produce a WARN log and the same fallback. Upstream 401/403 responses propagate
as coded errors before the resource request, so link discovery cannot fail after
a dashboard mutation has already committed.

## Ingestion destination

The organization overview reads `data.ingestion_url` from the same tenant's global
configuration on each call. Only a plain HTTP(S) origin is eligible. The server
never sends traffic or credentials to it. It reports the documented OTLP protocols
and ingestion key header only for SigNoz Cloud HTTPS ingress on port 443. An unset
or unreadable setting leaves the destination unknown. A failed lookup emits a WARN
without the configured value. A 401 or 403 fails the overview.

## MCP Skills

The server implements the [MCP Skills extension](https://github.com/modelcontextprotocol/ext-skills/blob/main/specification/beta/skills.mdx)
over stdio and stateless HTTP. The release process [pins and packages the skills](../RELEASE.md#skills).
The binary embeds the Markdown tree. At startup `internal/skills` parses each
`SKILL.md` frontmatter block, checks file types and extension limits, and builds
one read-only catalog. The release checks reject a broken snapshot. If a local
build has invalid assets, startup logs an error and keeps the other MCP features
available without advertising skills. No skill request contacts GitHub or SigNoz.

Both `initialize` and `server/discover` advertise
`capabilities.extensions["io.modelcontextprotocol/skills"] = {}` even when
the client has yet to declare support. The SDK handles authentication context,
wire framing and protocol validation. Its custom methods `skills/list` and
`skills/get` return the same entries, including complete frontmatter, byte
lengths and SHA-256 digests. The catalog fits in one response. The server
does not advertise optional directory reads.

An SDK receiving middleware resolves `resources/read` against the exact file
URIs in those manifests. Skill files stay out of `resources/list`.
`skill://signoz/<revision>/<name>/SKILL.md` and its supporting files share a
revision derived from the skill's sorted relative paths and content digests.
Changing a reference changes the whole skill's revision and leaves other
skills' URIs alone. During a rolling update a replica with another revision
returns invalid params (`-32602`). A client can refresh the listing to obtain
the current files. This exception to RES-3 keeps each advertised revision
immutable. A host that keys approvals or preferences by URI may ask for
approval again or reset a preference when the skill changes.

`MCP_SKILLS_ENABLED=false` skips registration. For authenticated HTTP POSTs,
`X-SigNoz-MCP-Skills: off` or `?skills=false` suppresses the capability and
prevents listing, lookup and file reads on that request. A disable wins over
an enable. The preference never enters the tenant cache. Discovery, manifests
and skill reads use private, zero-TTL responses. The server does not try to
identify plugin installations from the caller's name.

## MCP Apps views

The server implements the [MCP Apps](https://modelcontextprotocol.io/extensions/apps/overview)
extension (`io.modelcontextprotocol/ui`). A host that supports it draws an HTML page in a
sandboxed iframe beside a tool call. The server's part is three declarations and a resource for
each view:

- `initialize` and `server/discover` list the extension in `capabilities.extensions`.
- A tool with a view carries `_meta.ui.resourceUri`, and the flat `_meta["ui/resourceUri"]` that
  hosts from before the stable specification read.
- Each view is a `ui://` resource with MIME type `text/html;profile=mcp-app`: the chart view
  (`ui://signoz/chart-v1.html`), the trace view (`ui://signoz/trace-v1.html`), and the thread
  view (`ui://signoz/thread-v1.html`). Its listing and its read contents carry `_meta.ui.csp`
  with no origins. Each uses ChatGPT's
  [`_meta["openai/widgetDomain"]` alias](https://developers.openai.com/plugins/reference) for
  `https://signoz.io`. This keeps `ui.domain` unset for [Claude](https://claude.com/docs/connectors/building/mcp-apps/troubleshooting#ui-domain-validation-fails),
  which validates it against the connector URL and cannot use it on stdio.

Discovery follows what the client behind each request declared, read from
`capabilities.extensions["io.modelcontextprotocol/ui"].mimeTypes` by `mcpapps.DiscoveryFrom` and
applied by `appsDiscoveryMiddleware` in `internal/mcp-server/server.go`. A confirmed client (the
list holds `text/html;profile=mcp-app`) gets `instructions.AppsServerInstructions`, which adds a
routing line for `signoz_render_chart` and removes nothing. A client that declared
no support (capabilities without the extension, or a list of strings without the view type) does
not see
the three that only draw, `signoz_render_chart`, `signoz_render_trace`, and `signoz_render_thread`, in tools/list
(`tools.DrawsOnly`): the query tools and `signoz_get_trace_details` return the same data. It
keeps `signoz_query_dashboard_panel`, because no other tool runs a saved panel. Every other
client, including one whose request carries no capabilities, sees what it saw before. The
middleware shapes copies of the SDK's results and leaves tools/call untouched;
`mcpapps.SupportFrom` still decides the "no chart is shown" note on a result.

| Method | stdio, 2025-11-25 | stdio, 2026-07-28 | stateless HTTP, 2025-11-25 | stateless HTTP, 2026-07-28 |
| --- | --- | --- | --- | --- |
| `initialize` | its params | not allowed | its params | not allowed |
| `server/discover` | the request's `_meta` | the request's `_meta` | not allowed | the request's `_meta` |
| tools/list | the session's `initialize` | the request's `_meta` | none | the request's `_meta` |

The SDK fills the session's capabilities only when the `initialize` handler runs, so the
middleware reads `initialize`'s params. A stateless HTTP request before 2026-07-28 runs in a new
session with no capabilities, so its tools/list lists all tools. Because both results vary with
the request, `SetCacheable` marks tools/list and `server/discover` `cacheScope: "private"` and
leaves `ttlMs` at 0. The SDK pages before the middleware filters, and its cursor names the last
registered tool of a page, so a page left short or empty still continues correctly. Each of the
three methods records the state as `mcp.client.capability.apps` (`confirmed`, `unsupported`, or
`unknown`) on its span and on `mcp.method.calls`, and the client-initialized analytics event
carries it as `clientApps`.

`internal/mcpapps` holds these values and embeds the pages: a chart view, a trace waterfall
view, and a thread view. Only `signoz_render_chart`, `signoz_query_dashboard_panel`,
`signoz_render_trace`, and `signoz_render_thread` link a view, because a host mounts a view on every call of a linked tool. `signoz_render_chart`
(`internal/handler/tools/charts.go`) takes the name of a query tool and that tool's arguments,
checks that the request is a time series or a scalar, and calls the query tool's own handler from
behind its schema validation. The result is the query tool's result, so a client without MCP Apps
loses nothing and the view reads one envelope. The view runs in the user's browser and cannot
report a result it failed to read, so the tool logs a WARN when a successful result is not the
envelope of its request type.

Each page is built from `mcp-apps/` by `make apps` into `internal/mcpapps/assets/`, one
self-contained file with script and styles inlined. It gets the call's arguments and result
from the host over `postMessage`, calls no server tool, and loads nothing from the network, the
host's font CSS included. Beyond the handshake and its size reports, a page asks two things of
the host: the chart view's request to enter or leave full screen, made only when the host lists
that display mode, and the thread view's request to open the result's `webUrl` (`ui/open-link`),
made only when the reader presses its button, which it shows only when the host declares
`openLinks` and the address is absolute `http` or `https`. The page passes the server's address
unchanged and never builds one. The model that turns a result into what the page draws is plain
TypeScript tested with `node --test`: the chart's against results captured from SigNoz, the
trace's against synthetic span list items in the shape SigNoz returns, and the thread's against
synthetic thread spans in that shape. `make check-apps-browser`
loads the committed pages into a sandboxed iframe in headless Chrome through the ext-apps
`AppBridge`, as a host does, and checks what they draw and say, that they fit 360 px, and that
they make no request. A page says in words what it cannot draw (`mcp-apps/src/shared/fallbacks.ts`
holds what the pages share): a chart with no canvas, entries it cannot read, a result still missing
after 20 seconds, highlights the server could not read, and an uncaught error. `tests/e2e/tests/` has
`test_render_chart.py`, `test_query_dashboard_panel.py`, `test_render_trace.py`, and
`test_render_thread.py`, which check the fields the views read against the pinned release. For
these pages, `resources/read` sets `ttlMs` to 86,400,000 so hosts can reuse the HTML for 24
hours. A release that changes a page ships it under a new `chart-vN.html`, `trace-vN.html`, or
`thread-vN.html` URI. Tool results have no such cache hint.

`signoz_render_trace` (`internal/handler/tools/trace_render.go`) reads the trace detail routes
that `signoz_get_trace_details` reads, through the same client functions and helpers
(`fetchTrace`, `traceListTotal`, `cutLongValues`), so it shares that tool's 40,000-character
budget, its value cuts, and its errors. It reads the trace's summary first, so an unknown trace
is `NOT_FOUND` as there; then the first page of the span list in tree order, or with `spanId`
the span, its ancestors, and its descendants, where SigNoz's span-not-found 404 is the span and a
`VALIDATION_FAILED` error names `spanId`. Every listed span is compact: the fields the waterfall
draws and nothing else. The span named by `spanId` keeps those fields whatever happens and fills
its details into the room left (`fitFocusedSpan`). From the root, when the spans do not all fit,
it reads SigNoz's highlights of the whole trace once (`error_origins`, `unmarked_failures`, and
`time_spent`, three spans each, through the route the details overview reads) and returns them
compact in `highlights`, within the same budget; SigNoz's 401 and 403 there fail the call, and any
other failure draws the trace without them, with a note and a WARN. The finished result is
measured and gives up spans, from the end of the tree order, then highlights, until it fits. Each part that can be cut names the `signoz_get_trace_details` call that
continues it, with a cursor made by that tool's own list plan (`traceListPlan`); the drawing tool
takes no cursor of its own, because a host draws every call of it (OUT-3 in
`docs/mcp-best-practices.md`). A result missing a field the view reads is logged as a WARN. The
view (`mcp-apps/src/trace/model.ts`) draws the spans in SigNoz's tree order and levels;
`tests/e2e/tests/test_render_trace.py` checks the fields it reads against the pinned release.

`signoz_render_thread` (`internal/handler/tools/thread_render.go`) reads the trace's summary, so
an unknown trace is `NOT_FOUND`, then the first page of SigNoz's thread route (the trace's spans
with `gen_ai.request.model`, `gen_ai.tool.name`, or `gen_ai.agent.name`, in time order, each with
its messages formatted by SigNoz), the route `signoz_get_trace_details` reads for
`view: "thread"`. It keeps the fields the view reads of each span, the attributes the SigNoz UI
reads for model, tool, agent, tokens, and cost, and the messages whole, within the same
40,000-character budget measured on the finished result. A conversation that fits keeps its values
whole; otherwise values are cut (`cutLongValues`, a large tool payload as its JSON text) at the
longest of `threadValueLimits` that lets every span of the page fit, and at the shortest the result
gives up spans from the end. When the spans do not all fit, it asks SigNoz again for
only the ones kept (`shortThreadCursor`, shared with `signoz_get_trace_details`), so the
`nextCall` it names, `signoz_get_trace_details` with `view: "thread"`, starts at the first span
left out. Its `webUrl` is the trace page on its Thread tab (`util.ResourceWebURL` type
`"thread"`, `/trace/<id>?tab=thread`), counted in the size budget like the other trace links. The
view (`mcp-apps/src/thread/model.ts`) lays the conversation out by turn, folds the
conversation an LLM call sends again, and draws each tool call with its result, as a chat with the
agent's work on a timeline rail; it draws message text as text only and loads no part. When more
spans follow, a banner above the first turn says the conversation is partial and how to read the
rest.

`signoz_get_dashboard` and `signoz_query_dashboard_panel` share the reader in
`internal/handler/tools/dashboard_read.go`. A tenant id selects the ordinary v2 read. A bare
`systemName` selects the generated system dashboard read. System dashboards are read-only,
do not appear in the list, and omit their id. Both tools return the name for reuse. The AI
Observability overview links to its product page. Other system names have no inferred link.

`signoz_query_dashboard_panel` (`internal/handler/tools/panels.go`) runs one panel of either
kind of dashboard for any client, and links the chart view so a host with MCP Apps draws it.
It reads the dashboard, builds the `query_range` request the SigNoz UI sends for that panel, and
runs it through the handler of `signoz_execute_builder_query`, so the same result bounds, notes,
and error texts apply. The request follows the panel's kind (request type, table merging, gap
filling, the bar chart step, the top list limit) as `panelDrawings` records it from the UI's
panel definitions. Variables go to SigNoz in the request's `variables` field, which SigNoz
substitutes itself: each takes the caller's value, or else the selection the dashboard opens
with. SigNoz returns no rows, and no error, for a filter that names a variable the request does
not carry. So a variable the panel uses and nothing resolves is rejected, and a filter that names
an undeclared variable adds a note and a WARN log. The result wraps SigNoz's response with the
panel, its saved display options, and the request, which is what the view needs to title the
chart, pick the mark, and apply the unit. A list panel's raw rows are cut down to the panel's
saved columns and the fields that name each record, as the SigNoz UI applies the columns after the
query (the request asks for whole records), and are bounded with the helpers of
`signoz_get_trace_details` (`cutLongValues`, its 40,000-character budget, measured on the finished
result). The result's `pagination` says how many rows came back and the offset of the next ones.
`tests/e2e/tests/test_query_dashboard_panel.py` checks the request against the pinned release.

Over stateless HTTP a request carries the client's capabilities only on protocol version
`2026-07-28` and later. A client on an older version declared them in an `initialize` that later
requests cannot see, so the server cannot tell whether it renders views. The catalog is therefore
the same for every client. When a request or a session does declare capabilities without the
extension, the tools that link a view add a note that no chart or waterfall is shown.

No result says that a chart was shown: a declared extension does not prove that the host mounted
the view. The descriptions of the tools that link a view carry the rule instead. They tell the model to treat the
chart as shown, unless that note or the user says otherwise, and not to draw the same data with
another chart tool. Without the rule, a host that ships a chart tool of its own (Claude Desktop)
drew a second chart from the same result.
