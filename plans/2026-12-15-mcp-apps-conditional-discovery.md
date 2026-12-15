# Plan: MCP Apps conditional discovery

Status: In Progress
Issue:
PR: https://github.com/SigNoz/signoz-mcp-server/pull/514

## Context

Three tools draw an MCP Apps view: `signoz_render_chart`, `signoz_render_panel`, and
`signoz_render_trace`. Before this change every client saw them in tools/list, and the server
instructions routed to none of them. The instructions were 4,091 of the 4,096 bytes
`guardrails.MaxServerInstructionsBytes` allows, and the preamble 510 of 512.

A survey of 15 MCP clients found:

- The reliable signal is the official capability: `capabilities.extensions["io.modelcontextprotocol/ui"]`
  whose `mimeTypes` contains `text/html;profile=mcp-app`.
- Client names are not a signal. Two clients share a name and differ in support.
- A declaration does not guarantee that a view is displayed.
- On stateless HTTP before protocol 2026-07-28, capabilities arrive only in `initialize`, so later
  requests cannot see them. Protocol 2026-07-28 sends them with every request.

Where capabilities are visible, read from SDK v1.8.0 (`mcp/shared.go` `ClientCapabilities`,
`mcp/server.go` `initialize` and `discover`, `mcp/streamable.go` `ephemeralConnectOpts`) and
confirmed by a probe middleware on both transports:

| Method | stdio, 2025-11-25 | stdio, 2026-07-28 | stateless HTTP, 2025-11-25 | stateless HTTP, 2026-07-28 |
| --- | --- | --- | --- | --- |
| `initialize` | params only | rejected: method not found | params only | rejected: method not found |
| `server/discover` | the request's `_meta` | the request's `_meta` | rejected: method not found | the request's `_meta` |
| tools/list | the session's `initialize` | the request's `_meta` | none | the request's `_meta` |

- On `initialize`, `ClientCapabilities()` is nil at middleware entry on both transports: the
  session takes the params only inside the handler. The middleware reads `InitializeParams`.
- A 2026-07-28 request without `io.modelcontextprotocol/clientCapabilities` is rejected by the SDK
  with -32602 before any server code runs, so "no capabilities" exists only on 2025-11-25.
- On stdio, a session initialized on 2025-11-25 also answers a `server/discover` that carries
  2026-07-28 `_meta`; that request reads its own `_meta`.

What each result carried for caching before this change: tools/list and `server/discover`
had `ttlMs: 0` and `cacheScope: "public"` (SDK default, on both eras for tools/list);
`initialize` carries no cache fields.

## Approach

Classify per request, from official capability signals only, into three states, and shape only
discovery:

| State | Rule | tools/list | Instructions in `initialize` and `server/discover` |
| --- | --- | --- | --- |
| Confirmed | extension declared, `mimeTypes` a list of strings containing the view type | all tools | base text plus the routing line |
| Explicitly unsupported | capabilities known and the extension not declared, or `mimeTypes` a list of strings without the view type (including empty) | the three render tools left out | base text, byte for byte |
| Unknown | no capabilities on the request, or the extension declared with `mimeTypes` missing or malformed | all tools | base text, byte for byte |

- `mcpapps.DiscoveryFrom` classifies. `mcpapps.SupportFrom` keeps deciding the result note of
  tools/call and is unchanged.
- `appsDiscoveryMiddleware` (inner receiving middleware) rewrites copies of
  `InitializeResult`, `DiscoverResult`, and `ListToolsResult`. It never touches the registered
  `*mcp.Tool` values or tools/call.
- `SetCacheable` marks tools/list and `server/discover` `cacheScope: "private"`.
- The confirmed instructions are derived in code from `instructions.ServerInstructions`; each
  edit must find exactly one match or the package panics at init.
- The declared state is recorded on the span and the `mcp.method.calls` metric of the three
  methods, and on the client-initialized analytics event.

## Files to Modify

- `internal/mcpapps/apps.go`: `Discovery`, `DiscoveryFrom`, `LinksView`.
- `pkg/instructions/instructions.go`: `AppsServerInstructions`, derived from the base text.
- `internal/mcp-server/server.go`: `appsDiscoveryMiddleware`, `clientAppsDiscovery`, private
  cache scope, `newSDKServerWithPageSize` (test seam for paging), telemetry attribute.
- `pkg/otel/attr.go`, `pkg/analytics/events.go`: `mcp.client.capability.apps`, `clientApps`.
- `internal/mcp-server/apps_discovery_test.go`: protocol matrix, invariant, isolation, paging,
  cache tests.
- `internal/mcp-server/telemetry_safety_test.go`: telemetry attribute test.
- `internal/mcp-server/integration_test.go`: the in-process client declares MCP Apps.
- `internal/mcp-server/contract_budget_test.go`: instruction budgets measure both variants.
- `internal/mcp-server/protocol_matrix_test.go`: discover cache scope; a raw stdio session
  served under a context.
- `internal/mcp-server/testdata/wire-catalog/tools-list.json`: `cacheScope` line.
- `README.md`, `docs/architecture.md`: who sees the tools and the routing line.

## Key Decisions

### 2026-12-15 — Three states from official signals only

- Decision: classify per request into confirmed, explicitly unsupported, and unknown, from the
  UI extension's `mimeTypes` alone. No client-name or user-agent matching and no state beyond
  the stdio session's negotiated `initialize`.
- Rationale: names are not reliable (two clients share one), and unknown must keep today's
  behavior because an old stateless HTTP client that draws views cannot be told apart from one
  that does not.
- Alternatives rejected: remembering a client's `initialize` across stateless requests (state
  the transport does not have, and no key ties the requests together).

### 2026-12-15 — MIME edge cases

- Decision, as `DiscoveryFrom` implements it:
  - extension not declared: unsupported;
  - settings not an object, or no `mimeTypes` key: unknown;
  - `mimeTypes` null, a string, a number, or an object: unknown;
  - `mimeTypes` an array with any non-string entry: unknown, even when the view type is also in it;
  - `mimeTypes` strings holding the view type exactly: confirmed;
  - `mimeTypes` strings without it, or empty: unsupported.
- Rationale: entries are validated before the view type is looked for, so a malformed list never
  confirms and never hides. Capabilities arrive decoded from JSON, so a list is always `[]any`; a
  Go-typed `[]string` built in-process reads as unknown. Matching is exact, as the MCP Apps specification defines one MIME type
  and hosts compare it as a string; `TEXT/HTML;PROFILE=MCP-APP` or `text/html; profile=mcp-app`
  counts as a list without the view type (unsupported).
- Alternatives rejected: counting a missing `mimeTypes` as support, which `SupportFrom` does for
  the result note; for discovery it would add routing text for a client that never named the view
  type.

### 2026-12-15 — Instruction text and its two cuts

- Decision: the confirmed variant adds, before "- If the question names no signal", the line
  `- Draw a chart: signoz_render_chart; a dashboard's panel: signoz_render_panel; a trace waterfall: signoz_render_trace.`
  and removes `Keys vary by workspace/signal; logs may lack standard resource fields. ` from
  rule 2 and `Resource results include SigNoz deep links. ` from rule 6. Base 4,091 bytes,
  confirmed 4,095 (+119, -71, -44); both preambles 510 bytes.
- Rationale: the base text must not change for unsupported and unknown clients, and the variant
  must fit 4,096 bytes without raising the limit. Deriving it from the base keeps one source.

### 2026-12-15 — SUR-11 exception: the routing line is not in the preamble

- Decision: the routing line goes in "## Which tool answers what", not the preamble.
- Rationale: SUR-11 puts tool routing in the preamble, but the preamble is 510 of
  `MaxServerPreambleBytes` 512 (measured trimmed, as the guardrail does), and the line is 118
  bytes plus a separator. The limit stays.

### 2026-12-15 — Results that vary by request are cached privately

- Decision: tools/list (every page) and `server/discover` carry `cacheScope: "private"` for
  every client; `ttlMs` stays 0. `resources/list`, `prompts/list`, and templates stay public.
- Rationale: the caching spec says public results may be shared across callers and private ones
  only within one authorization context. A public result shaped for one client could be served
  to a client in another state, and the scope must be the same on all pages of a list. Private
  is scoped by authorization, not by capabilities, so `ttlMs: 0` is what keeps one token's
  clients from reusing each other's result.

### 2026-12-15 — The tools/list set varies by per-request input, not by connection

- Decision: accept that tools/list differs by client.
- Rationale: the 2026-07-28 tools page says the set "MUST NOT vary per-connection or as a side
  effect of other requests on the connection" and may vary by per-request input. On 2026-07-28
  the set follows the request's own `_meta`. Only on stdio 2025-11-25 does it follow the session's
  `initialize`, and that version has no such rule. The server declares no `listChanged`; nothing
  changes within a session.

### 2026-12-15 — Paging

- Decision: filter after the SDK pages.
- Rationale: the SDK cursor encodes the last registered tool of a page, so a filtered page,
  even an empty one, keeps a correct `nextCursor`, which the pagination spec allows. The page
  size is 128 and the catalog has 51 tools, so production lists fit on one page;
  `newSDKServerWithPageSize` lets the test page through the real middleware.

### 2026-12-15 — Transport limitation on stateless HTTP before 2026-07-28

- Decision: such a client that does not support MCP Apps still sees the three tools.
- Rationale: its tools/list carries no capabilities, so the request is unknown. Its
  `initialize` does carry them, so it gets the base instructions; it never gets the routing line
  unless it declared the view type.

### 2026-12-15 — Existing test clients

- Decision:
  - The in-process SDK client in `integration_test.go` declared `capabilities: {}`, which is now
    explicitly unsupported. It now declares the extension with the view type, so the catalog
    checks (manifest parity, schemas, `searchContext`, budgets, vocabulary, resource pointers,
    the views test) keep reading all tools. The budget guardrail now also initializes a client
    without the extension and measures both texts.
  - The wire-catalog oracle is unchanged: `initialize.json` sends `capabilities: {}` and keeps
    pinning the base instructions; `tools-list.json` is a stateless 2025-11-25 tools/list
    with no capabilities, so it pins the unknown client's listing, which is every stateless
    HTTP client before 2026-07-28. Only its `cacheScope` line changed.
  - `protocol_matrix_test.go` and `scripts/test-mcp-protocol.sh` send `capabilities: {}` and now
    list 48 tools on stdio and on modern HTTP; they assert only that the catalog is usable and
    that `signoz_search_docs` is listed, so they still pass and lose no coverage the new matrix
    lacks. The script's Inspector HTTP calls speak 2025-11-25, so their tools/list carries no
    capabilities and lists all tools.
  - The conformance client sends `{sampling, elicitation, roots}`, so its 2026-07-28 `tools-list`
    scenario runs as an unsupported client; it checks the shape of the list, not its contents.
  - The e2e Python client (mcp 2.2.0) initializes on 2025-11-25 over stateless HTTP and then
    sends no capabilities, so its tools/list (used to validate output schemas) lists all
    tools; its direct render-tool calls are unaffected. No e2e test asserts a listing.

### 2026-12-15 — Contract note

- Decision: ship without a compatibility path.
- Rationale: clients that declare capabilities without the UI extension stop seeing three tools
  in tools/list. No released version has them: no tag contains 389d190c, the commit that added
  them. The SigNoz/agent-skills checkout from 2026-12-14 names none of them, so no companion
  change is needed.

### 2026-12-15 — Review: capabilities are read from the request's own era

- Decision: an `initialize` reads its params. A `server/discover` or tools/list request that names
  protocol 2026-07-28 or later in its `_meta` reads the capabilities beside it. An older one reads
  only what its session negotiated in `initialize`; capabilities in its `_meta` are ignored.
- Rationale: the SDK's `ClientCapabilities()` returns `_meta` capabilities whatever the request's
  version. GPT-6.3 Astra showed a session that negotiated support losing its three tools after one
  tools/list with an empty `_meta` capabilities object, and a stateless 2025-11-25 request listing
  48 tools. Nothing in the older protocol sends capabilities there, so they are not a declaration,
  and what is not a declaration must not hide a tool.
- Decision: the guarantee that the routing line never reaches a client the tools are hidden from
  holds for one declaration. From 2026-07-28 each request declares for itself, so a client that
  changes its declaration between requests gets each request's own answer, and nothing is kept
  from one request to the next.
- Declined: `newSDKServerWithPageSize` stays as the seam the paging test uses; registering more
  than 128 tools in a test to reach a second page costs more than the five lines do. The log of a
  failed tool call that includes a 2026-07-28 request's capabilities predates this change and is
  left for its own fix.

## Reference Links

- [MCP tools, 2026-07-28](https://modelcontextprotocol.io/specification/2026-07-28/server/tools)
- [MCP caching, 2026-07-28](https://modelcontextprotocol.io/specification/2026-07-28/server/utilities/caching)
- [MCP pagination, 2026-07-28](https://modelcontextprotocol.io/specification/2026-07-28/server/utilities/pagination)
- [MCP Apps overview](https://modelcontextprotocol.io/extensions/apps/overview)

## Verification

Tests (all through the real server, asserting what a client receives):

- `TestAppsDiscovery_FollowsWhatTheClientDeclared`: stdio and stateless HTTP, 2025-11-25 and
  2026-07-28, 18 declarations (no capabilities object only on 2025-11-25). Checks the
  instructions (the base text byte for byte, or the routing line and the three names), the tool
  list and each listed tool's JSON against the unfiltered listing, and a `signoz_render_chart`
  call.
- `TestAppsDiscovery_RoutingLineOnlyReachesClientsThatListTheTools`: the invariant over the
  declarations of the table on stdio 2025-11-25 and stateless HTTP 2026-07-28; fails if no
  declaration reached the routing line.
- `TestAppsDiscovery_ReadsCapabilitiesWhereTheRequestsEraPutsThem`: `_meta` capabilities on a
  2025-11-25 request change nothing for a session that negotiated support, one that negotiated
  none, or a stateless request. It fails on all three when `_meta` capabilities are trusted there.
- `TestAppsDiscovery_AModernRequestIsReadOnItsOwnDeclaration`: a 2026-07-28 client that alternates
  its declaration gets each request's own listing.
- `TestAppsDiscovery_InterleavedClientsEachGetTheirOwn`: two stdio sessions on one server,
  interleaved, and 40 concurrent stateless requests; the catalog is unchanged afterwards.
- `TestAppsDiscovery_HiddenToolsKeepTheCursorChainWhole`: page sizes 1, 2, 3, 5, and 128; with
  one tool per page an unsupported client gets empty pages that still continue.
- `TestAppsDiscovery_ShapedResultsAreNotPubliclyCacheable`, `TestDiscoveryTelemetryRecordsTheDeclaredAppsState`.
- Changed: `TestGuardrail_WireContractBudgets` measures both texts (4,095 and 4,091 bytes,
  preambles 510).

Each behavior was undone once and a named test failed:

| Mutation | Failing test |
| --- | --- |
| missing or non-list `mimeTypes` read as confirmed or as an empty list | `FollowsWhatTheClientDeclared` |
| non-string entries skipped | `FollowsWhatTheClientDeclared` |
| undeclared extension read as unknown | `FollowsWhatTheClientDeclared`, `HiddenToolsKeepTheCursorChainWhole`, `InterleavedClientsEachGetTheirOwn` |
| view type matched case-insensitively, or ignoring spaces | `FollowsWhatTheClientDeclared` |
| unknown clients lose the tools | `FollowsWhatTheClientDeclared`, `InterleavedClientsEachGetTheirOwn`, `TestGuardrail_WireCatalogGoldens` |
| unknown clients get the routing line | `FollowsWhatTheClientDeclared` |
| unsupported clients get the routing line | `FollowsWhatTheClientDeclared`, `InterleavedClientsEachGetTheirOwn`, `RoutingLineOnlyReachesClientsThatListTheTools` |
| confirmed clients lose the tools | `RoutingLineOnlyReachesClientsThatListTheTools` |
| `initialize` read from the session instead of its params | `FollowsWhatTheClientDeclared`, `InterleavedClientsEachGetTheirOwn` |
| the variant without the routing line | `FollowsWhatTheClientDeclared`, `InterleavedClientsEachGetTheirOwn`, `RoutingLineOnlyReachesClientsThatListTheTools` |
| the variant keeps both sentences (4,210 bytes) | `TestGuardrail_WireContractBudgets` |
| the base text loses a sentence the variant removes | package init panics, so every test of `internal/mcp-server` fails |
| public cache scope | `ShapedResultsAreNotPubliclyCacheable`, `HiddenToolsKeepTheCursorChainWhole`, `TestGuardrail_WireCatalogGoldens`, `TestProductionHTTPProtocolLifecycleMatrix` |
| a filtered page drops its `nextCursor` | `HiddenToolsKeepTheCursorChainWhole` |
| tools/call refused for an unsupported client | `FollowsWhatTheClientDeclared` |
| one shaped tools/list shared across requests | `InterleavedClientsEachGetTheirOwn` |
| the filter writes to a registered tool | `FollowsWhatTheClientDeclared` |
| no state on the span, on `mcp.method.calls`, or on the initialize event | `TestDiscoveryTelemetryRecordsTheDeclaredAppsState` |

Checks: `make check-fmt lint check-build test-race check-guardrails check-apps check-e2e-style
check-repo-docs check-protocol check-conformance` pass with `GOTOOLCHAIN=go1.26.11`. The
conformance `caching` scenario (2026-07-28) accepts `cacheScope: "private"`. Its client sends
`{sampling, elicitation, roots}` without the UI extension, so its 2026-07-28 `tools-list`
scenario runs as an unsupported client and passes with 48 tools. The Inspector speaks
2025-11-25, so its stateless tools/list is unknown and lists all 51.

A stdio smoke of the built binary: a confirmed client gets 4,095 bytes of instructions with the
routing line and 51 tools; a client that sent `capabilities: {}` gets 4,091 bytes and 48 tools;
both lists carry `cacheScope: "private"`. The base build gives both 4,091 bytes, 51 tools, and
`public`.

The e2e suite was not run here (no Docker).

### EVL-1/EVL-2

The evaluation of the confirmed instructions and the hidden tools is recorded here.

## Outcome
