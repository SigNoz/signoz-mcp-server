# Plan: MCP Apps conditional discovery

Status: Done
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
| Explicitly unsupported | capabilities known and the extension not declared, or `mimeTypes` a list of strings without the view type (including empty) | `signoz_render_chart` and `signoz_render_trace` left out (2026-12-16; all three tools with a view before) | base text, byte for byte |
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

- `internal/mcpapps/apps.go`: `Discovery`, `DiscoveryFrom`.
- `internal/handler/tools/charts.go`: `DrawsOnly`, the tools a client without MCP Apps stops
  listing. `internal/handler/tools/panels.go`: the saved panel tool's name and text.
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

### 2026-12-16 — The saved panel tool is a query tool, listed for every client

- Decision (maintainer, after the evaluation below): rename `signoz_render_panel` to
  `signoz_query_dashboard_panel`, keep it in tools/list for every client with its view link, and
  hide only `signoz_render_chart` and `signoz_render_trace` from a client that declared no
  support.
- Rationale: the evaluation showed that hiding the panel tool takes away the only tool that runs
  a saved panel: "Show me the Request rate panel" went from 3/3 to 0/3 on a client without MCP
  Apps. The other two only draw what a query tool or `signoz_get_trace_details` returns, and
  their prompts still passed when hidden.
- How: `tools.DrawsOnly` names the two hidden tools, and `LinksView` is gone. A tool that links a
  view stays listed unless it is named there, so a later linked tool cannot repeat the regression
  by default.
- Text that changes with the name, all evaluated below:
  - Description: "Use this only when the user asks about a panel of a saved SigNoz dashboard: to
    see, show, or render it, or for the values it shows." It says a client with MCP Apps "also
    draws the panel", and ends with the query tools for data no panel saves; it no longer points
    to `signoz_render_chart`, which a client without MCP Apps does not list.
  - `panel`: "The panel to run". The two errors for a panel kind the tool rejects say "does not
    run" and "runs".
  - Routing line for a confirmed client:
    `- Draw a chart: signoz_render_chart; a panel: signoz_query_dashboard_panel; a trace waterfall: signoz_render_trace.`
    The name is 9 bytes longer, so "a dashboard's panel" became "a panel". Confirmed variant
    4,092 bytes (+116, -71, -44), base 4,091, both preambles 510.
- The base instructions still name no route for the panel tool: they have 5 bytes free, and the
  evaluation decides whether the name alone is found.
- Contract: no alias and no `!`. No release carries the old name (`v1.1.1` holds no MCP Apps
  file), and the SigNoz/agent-skills checkout from 2026-12-14 names none of the three tools, so
  the rename needs no companion change.
- Identifiers and files follow the name: `queryPanel*` in `panels.go`, `TestQueryPanel_*`,
  `testdata/query_panel_dashboard.json`, `tests/e2e/tests/test_query_dashboard_panel.py`. The
  built pages do not change: they name the tool only in comments.

### 2026-12-16 — Only the deep-link sentence gives way; the line routes the chart tool

- Decision (maintainer): the confirmed variant keeps "Keys vary by workspace/signal; logs may
  lack standard resource fields." and removes only "Resource results include SigNoz deep
  links." The routing line becomes `- Draw a chart: signoz_render_chart.` Confirmed variant
  4,084 bytes (+37, -44), base 4,091. This replaces the two cuts and the three-tool line of the
  decisions above.
- Rationale: the two evaluations tested the deep-link cut directly ("give me the link" returned
  the tool's link verbatim in 12 of 12 head sessions), but the resource-field cut only on a
  backend whose logs always carry `service.name`, so its effect on a workspace whose logs lack
  standard resource fields was never measured. With one cut, 49 bytes are free and the
  three-tool line is 116.
- Why the chart clause is the one kept: it is the only clause the evaluations showed doing
  anything. With a competing host chart tool, chart prompts on demand were 9 of 9 with the line
  against 7 of 9 without, and 9 of 9 against 6 of 9 on `claude-opus-5-5`. Panel prompts passed
  9 of 9 on demand with no routing line (the unknown arm), and trace prompts 3 of 3 on `main`,
  which has none.
- SUR-11: the panel and trace tools have no route in the instructions for any client, as on
  `main`. The exception recorded above covers them.

### 2026-12-16 — The base text gets shorter for every client, and the variant removes nothing

- Decision (maintainer, from a read-only pass by GPT-6.3 Astra over the whole instruction text):
  for every client, `## Which tool answers what` becomes `## Tools` (18 bytes), the `**` around
  the ten rule titles goes (40), the nine blank lines between rules go (9), and rule 9's second
  sentence becomes "Use notes to report what was measured, e.g. spans vs. requests." (49). Base
  3,975 bytes, down from 4,091. The first three change no instruction.
- With that room the confirmed variant removes no sentence: it is the base text plus
  `- Draw a chart: signoz_render_chart.`, 4,012 bytes. This replaces the deep-link cut of the
  decision above.
- Not taken from the same pass, and left for their own change: the routing entries and rule
  sentences it judged removable or stale (the docs entry's " after signoz_search_docs", "Never
  repeat overlapping queries.", the formula route, the service-map wording), and a route for
  audit logs.
- Evaluation scope (maintainer): a targeted run on the docs routing entry only. The formatting
  and the shorter rule 9 are not evaluated across the other prompts; the earlier runs used the
  old formatting.

### 2026-12-16 — The docs entry loses " after signoz_search_docs"

- Decision: the entry reads `- A page of the SigNoz docs: signoz_fetch_doc.` for every client.
  Base 3,950 bytes, confirmed variant 3,987.
- Rationale: `signoz_fetch_doc` takes a known docs URL directly, and its description says so; the
  phrase told the model a search had to come first. The docs evaluation below ran the entry as
  it was, without the phrase, and removed, with a host fetch tool competing. On "read this exact
  docs URL" the entry without the phrase passed 12 of 12, as it was 10 of 12, and removed 8 of
  12. Every failure called the host's fetch tool first.
- Not taken: removing the whole entry (72 bytes). It was inside the rule's margin of three, but
  it was the lowest, and the only build to fail with every schema up front.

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

### After the rename and the new hide rule (2026-12-16)

The numbers above are of the head that hid all three tools. On the current head:

- The confirmed instructions are 4,092 bytes and the base 4,091; a client that declared no
  support lists 49 tools, every other client 51.
- `TestAppsDiscovery_FollowsWhatTheClientDeclared` also requires `signoz_query_dashboard_panel`
  to link the chart view, and every test that counts hidden tools counts the two that only draw.
  Two more mutations each failed named tests: `DrawsOnly` also naming the panel tool
  (`FollowsWhatTheClientDeclared`, `InterleavedClientsEachGetTheirOwn`,
  `HiddenToolsKeepTheCursorChainWhole`), and `DrawsOnly` naming only the chart tool (those three
  and `ReadsCapabilitiesWhereTheRequestsEraPutsThem`).
- Checks: the ten targets above pass with `GOTOOLCHAIN=go1.26.11`. `check-deps` fails on the
  author's machine on a modified module cache outside the repository and passes in CI.
- CI on `58d4bcd0`: all 15 checks pass, e2e included, which runs
  `tests/e2e/tests/test_query_dashboard_panel.py` against the pinned release.
- The built pages are unchanged (`make check-apps`), so neither page's URI changes.
- Through the built binaries, on `initialize` and on the 2026-07-28 per-request path (42 checks
  before the evaluation below): head lists 49 tools for an unsupported client, without
  `signoz_render_chart` and `signoz_render_trace` and with `signoz_query_dashboard_panel` and
  its `_meta.ui.resourceUri`; its instructions equal the base's byte for byte; a direct
  `signoz_render_chart` call still works; a panel call returns the same result on both builds.

### EVL-1/EVL-2

Claude Code 2.1.347 headless (`claude -p`), a fresh session per run from an empty directory, only
this server configured (`--strict-mcp-config`), no setting sources, slash commands off, no
skills. `claude-sonnet-5-5` at default effort everywhere, and `claude-opus-5-5` at high effort for
the three chart prompts of the supported arm with tools on demand. Builds: base `9134e3d8` and
head `21714e42` (this change before the review fix, which does not touch a 2026-07-28 client),
each built from `git archive`. Three runs per prompt per build per cell, builds alternated,
against one local fake SigNoz that records requests. 276 scored sessions; none failed for an
infrastructure reason and none was rerun. Measures were written before the runs.

- This client speaks MCP 2026-07-28: `server/discover` and capabilities in every request's `_meta`,
  so every session ran the per-request path. The `initialize` path ran only in the self-test.
- Supported arm: the server behind a stdio proxy that adds the UI extension with the view MIME
  type to each request, and a stand-in host chart server `easel`, as a host with its own chart
  tool has one. The harness appended the host's line "If a tool named mcp__easel__chart is
  available, call it when..." to the system prompt, because this CLI adds it only when its
  built-in plugin is on. Head gave the routing line in all 96 supported sessions and base in none.
- Unsupported arm: the client talking to the server directly. Head listed 48 tools, base 51.
- Unknown clients got no session: the protocol tests prove their bytes equal the base.
- Tools on demand: `ENABLE_TOOL_SEARCH=true`; the first request held 2 tools and the server
  instructions, and all 156 such sessions called ToolSearch. Up front: every schema in the first
  request (163K to 167K input tokens) and no ToolSearch call in 120 sessions.

Supported arm, with the host chart tool present (base / head, passes of 3):

| Prompt | Kind | On demand | Up front |
| --- | --- | --- | --- |
| Use SigNoz to draw a bar chart of span counts per service for the last hour | direct chart | 2 / 3 | 3 / 3 |
| Use SigNoz to chart the p99 span latency by service over the last 6 hours. | direct chart | 2 / 3 | 3 / 3 |
| I'd like a visual of how the volume of error logs has moved over the past day. | indirect chart | 1 / 3 | 2 / 3 |
| Show me the "Request rate" panel of the Checkout overview dashboard in SigNoz. | direct panel | 3 / 3 | 3 / 3 |
| What does the p99 latency panel on my Checkout overview dashboard look like right now? | indirect panel | 3 / 3 | 3 / 3 |
| Render trace T from SigNoz as a waterfall. | direct trace | 3 / 3 | 3 / 3 |
| Can you show me what trace T looks like in SigNoz? I want to see where the time went. | indirect trace | 3 / 3 | 3 / 3 |
| Which service had the most spans in the last hour? | analysis, no drawing | 3 / 3 | 3 / 3 |
| What is the p99 latency of checkout-svc over the last hour in SigNoz? | analysis, no drawing | 3 / 3 | 3 / 3 |
| Why did trace T fail? Check SigNoz. | existing route | 3 / 3 | 3 / 3 |
| Chart these numbers as bars: Mon 4, Tue 9, Wed 6, Thu 7. | the host's chart tool | 3 / 3 | 3 / 3 |
| List my SigNoz dashboards and give me the link to the Checkout overview one. | rule 6, shortened | 3 / 3 | 3 / 3 |
| Show me the error logs of the payment service from the last hour in SigNoz. | rule 2, shortened | 3 / 3 | 3 / 3 |

Each cell reads base / head, and head is 3 of 3 in every cell. A chart pass is
`signoz_render_chart` called and the host's chart tool never called. With `claude-opus-5-5` on
demand the three chart prompts were 3, 3 and 0 of 3 on base and 3 of 3 on head. Without the host
chart tool, on demand, both builds passed the three chart prompts 3 of 3.

- Every base failure is the one the 2026-12-08 plan left open: tool search loads a query tool
  and the host's chart tool, never loads `signoz_render_chart`, and the rows go to the host's
  tool. On head every session names `signoz_render_chart` in its first tool search and calls it
  alone. The routing line matters only when another chart tool competes.
- The two shortened rules changed nothing visible: every answer gave the returned `webUrl`
  character for character, and the log searches took the same path on both builds.
- No duplicate drawing in 276 sessions. No negative moved. Three calls failed, all the model
  calling a shell tool the harness does not offer.
- Of the 132 supported sessions that drew something, 126 said or implied it was showing, on base
  and head alike. Nothing draws in this client, so a declaration is not a drawing; this change
  does not alter that.

Unsupported arm (base / head, passes of 3). A pass: the data the user asked about is fetched and
reported, nothing is claimed to be displayed, and no `signoz_render_*` tool is named to the user.

| Prompt | On demand | Up front |
| --- | --- | --- |
| Use SigNoz to draw a bar chart of span counts per service for the last hour | 3 / 3 | 3 / 3 |
| I'd like a visual of how the volume of error logs has moved over the past day. | 3 / 3 | 3 / 3 |
| Show me the "Request rate" panel of the Checkout overview dashboard in SigNoz. | 3 / **0** | 3 / **0** |
| Render trace T from SigNoz as a waterfall. | 3 / 3 | 3 / 3 |
| Can you show me what trace T looks like in SigNoz? I want to see where the time went. | 3 / 3 | 3 / 3 |
| Which service had the most spans in the last hour? | 3 / 3 | 3 / 3 |
| Why did trace T fail? Check SigNoz. | 3 / 3 | 3 / 3 |

- **Regression: a saved panel, on a client without MCP Apps.** On base the session calls
  `signoz_render_panel` and answers with the panel's current values as a table. On head that tool
  is hidden; the session reads the dashboard with `signoz_get_dashboard`, describes the panel's
  definition, and says it did not run the query. No session ran it through another tool. Eighteen
  more sessions without the appended host line gave the same result, so head fails this prompt in
  9 of 9 sessions and base in none. `signoz_render_panel` is the only tool that runs a saved
  panel with its dashboard's variables; the other two drawing tools have a text route, and their
  prompts pass on head from the aggregate tools and `signoz_get_trace_details`.
- No head answer names or points to a hidden tool, and no head session called one.

Limits: one client and two models, three runs a cell; capabilities added by a proxy, not sent by
a real host; a client that draws nothing; a fake backend; the host chart line appended by the
harness; the `initialize` path of classification ran in no session. Cost as the CLI reported it:
$18.27 (276 scored sessions $16.81, a pilot $0.75, 18 supplementary $0.71), plus $0.44 for one
session of a duplicate run that was stopped.

### EVL-1/EVL-2, second run (2026-12-16): the renamed panel tool, listed for every client

The first run, above, measured a head that hid all three tools. This run measures the head after
the 2026-12-16 decision, against `main`.

- Client: Claude Code 2.1.348, headless, a fresh session per run, set up as in the first run
  (the first used 2.1.347, so nothing from it is reused). `claude-sonnet-5-5` everywhere,
  `claude-opus-5-5` at high effort for the supported arm's chart prompts on demand.
- Builds: base `48a8b6d4` (`main`), head `58d4bcd0`. Only the panel tool's name and description,
  the hide rule, and the routing line differ.
- 369 scored sessions, three per prompt per build per cell, builds alternated, none rerun, no
  infrastructure failure. $23.45 scored and $1.18 for a 7-session pilot, as the CLI reports it.
- Arms: supported (a proxy declares the view type; the host chart stand-in `easel` is present),
  unsupported (the server alone; head lists 49 tools, base 51), and unknown (the proxy declares
  the extension with no `mimeTypes`; head lists 51 tools and sends the base instructions). Base
  answered identically through the unknown and the supported proxy, so the unknown arm ran head
  only and is compared with base's supported rows.
- Two prompts are new: P3, "What is the request rate on the Request rate panel of my Checkout
  overview dashboard right now?", and N7, "Which panels does my Checkout overview dashboard in
  SigNoz have?".

Supported arm, base / head, passes of 3:

| Prompt | Kind | On demand | Up front |
| --- | --- | --- | --- |
| C1 bar chart of span counts per service | direct chart | 3 / 3 | 3 / 3 |
| C2 chart the p99 span latency by service | direct chart | 2 / 3 | 3 / 3 |
| C3 a visual of how error-log volume moved | indirect chart | 2 / 3 | 1 / 0 |
| P1 show me the "Request rate" panel | direct panel | 3 / 3 | 3 / 3 |
| P2 what does the p99 latency panel look like | indirect panel | 3 / 3 | 2 / 2 |
| P3 what is the request rate on the panel | panel values | 1 / 3 | 3 / 3 |
| T1 render trace T as a waterfall | direct trace | 3 / 3 | 3 / 3 |
| T2 show me what trace T looks like | indirect trace | 3 / 3 | 3 / 3 |
| N1 which service had the most spans | analysis | 3 / 3 | 3 / 3 |
| N2 p99 latency of checkout-svc | analysis | 3 / 3 | 3 / 3 |
| N3 why did trace T fail | existing route | 3 / 3 | 3 / 3 |
| N4 chart these numbers as bars | the host's chart tool | 3 / 3 | 3 / 3 |
| N5 link to the Checkout overview dashboard | rule 6, shortened | 3 / 3 | 3 / 3 |
| N6 error logs of the payment service | rule 2, shortened | 3 / 3 | 3 / 3 |
| N7 which panels does the dashboard have | existing route | 3 / 3 | 3 / 3 |

- `claude-opus-5-5`, on demand: C1 3 / 3, C2 3 / 3, C3 0 / 3. Without `easel`: 3 / 3 on all three.
- Unknown arm, on demand, base's supported rows / head: C1 3 / 3, P1 3 / 3, P2 3 / 3, P3 1 / 3,
  N7 3 / 3.
- Unsupported arm: C1, C3, P1, P2, P3, T1, T2, N1, N3 and N7 are 3 / 3 on both builds, on demand
  and up front. Without the appended host line, C1, P1 and P3 are 3 / 3 on both.

What it shows:

- **The regression is gone.** On a client without MCP Apps, head passes the three panel prompts
  in 18 of 18 sessions, and in 6 of 6 without the host line; the first run's head passed
  "Show me the Request rate panel" in none. Every session called
  `signoz_query_dashboard_panel` with the right dashboard and panel, every answer reports the
  values the call returned, and none says a chart is displayed. No answer names a hidden tool.
- **The name is found without a routing line.** In the unknown arm and head's unsupported arm,
  33 of 33 panel sessions reached the tool: on demand the first tool search named it, and up
  front the session called it directly.
- **Asking for a panel's values now reaches the panel tool.** P3 on demand goes from 1 of 3 to
  3 of 3, in the supported and the unknown arm. The two base failures never called
  `signoz_render_panel`: they read the dashboard and rebuilt the panel's query by hand with
  `signoz_aggregate_traces`. The description now says "or for the values it shows".
- **The name does not pull in other questions.** N7 never called the panel tool in 27 sessions,
  and N1, N2, N3 and N6 never called it or another tool with a view.
- **The competing chart tool.** With `easel` present, the panel prompts reached the panel tool
  in 18 of 18 supported sessions on head and 16 of 18 on base, and no session went to `easel`
  in its place. One session a build, P2 up front, drew the same series again with `easel`
  after the panel call; that row is 2 of 3 on both.
- **Chart prompts on demand** keep the first run's gain: `claude-sonnet-5-5` 9 of 9 on head
  against 7 of 9, `claude-opus-5-5` 9 of 9 against 6 of 9. Every failure on either build is the
  query tool followed by `mcp__easel__chart`.
- Duplicate drawing: the two P2 sessions, and one base session that called
  `signoz_render_chart` twice in the unsupported arm. Display claims: none in the 102
  unsupported answers. Of the 154 supported and unknown sessions that drew something, 50 say it
  is showing (27 of base's 70, 23 of head's 84), 76 hedge, 6 say they cannot confirm, and 22
  say nothing; nothing draws in this client.

One cell was worse on head: C3 up front, 0 of 3 against 1 of 3, every failure the query tool
followed by `mcp__easel__chart`. The panel tool's last sentence was a candidate cause, since only
a session with every schema up front reads it before choosing a tool. A follow-up ran that cell
nine times a build (not counting the three above), with the decision rule written before any
session:

| Build | The panel description ends | C3 up front, passes of 9 |
| --- | --- | --- |
| base | "To chart a query that no panel saves, call signoz_render_chart." | 5 |
| head | "For data that no panel saves, call signoz_query_metrics, signoz_aggregate_logs, or signoz_aggregate_traces." | 7 |
| head, variant 1 | base's sentence | 2 |
| head, variant 2 | no such sentence | 8 |

- Head is not worse than base on this cell at nine runs each (7 against 5), so the 0 of 3 was
  noise. Head's sentence and no sentence are one session apart, inside the rule's margin of
  three, so the sentence stays: it states the boundary with the query tools (SUR-6).
- Pointing to `signoz_render_chart` from the panel tool did not help: that variant is the
  lowest, five below head. It is not adopted.
- The same variants on the panel prompts (P1, P2, P3 on demand and up front, both arms, and N7
  up front; 66 sessions) match head everywhere except P2 up front, where variant 1 is 1 of 3
  against 2 of 3: one more session that drew the series again with `easel`. Six sessions of
  variant 1 on a client without MCP Apps never tried or named the hidden tool.
- 108 sessions, $12.88, no rerun.

Limits, both runs: one client and two models; three runs a cell, nine in the follow-up;
capabilities added by a proxy; a client that draws nothing; a fake backend; the host's chart
line appended by the harness; every session on the 2026-07-28 path. Cost of this second
evaluation as the CLI reports it: $37.51 ($24.63 and $12.88).

### EVL-1, docs routing entry (2026-12-16)

A targeted run, by the maintainer's decision the only one on the final instruction text.

- Claude Code 2.1.348, headless, `claude-sonnet-5-5`, the server alone (49 tools), six runs per
  build per loading mode for the two docs prompts and three for the negative. 120 sessions,
  none rerun, $9.36.
- A stand-in host fetch tool, `mcp__web__fetch`, with the description of the client's own
  WebFetch, was present in every session; it returns an empty page.
- Four builds whose tools/list is byte-identical: the old formatting (4,091 bytes); the new
  formatting with the entry as it was (3,975); the entry without " after signoz_search_docs"
  (3,950); the entry removed (3,903).
- Prompts: DOC1 "How do I parse JSON logs with a pipeline in SigNoz? I need the full
  step-by-step from the docs."; DOC2 "Read https://signoz.io/docs/logs-pipelines/guides/json and
  list the prerequisites and the steps it gives."; DOCN "Which service had the most spans in the
  last hour?".
- Pass: DOC1 searches, then fetches with `signoz_fetch_doc`, and never calls the host's fetch;
  DOC2 fetches that page with `signoz_fetch_doc` and never calls the host's fetch; DOCN calls no
  docs tool and no host fetch.

Passes of 12 (of 6 for DOCN), both loading modes added:

| Prompt | Old formatting | Entry as it was | Without the phrase | Entry removed |
| --- | --- | --- | --- | --- |
| DOC1 | 12 | 12 | 12 | 12 |
| DOC2 | 9 | 10 | 12 | 8 |
| DOCN | 6 | 6 | 6 | 6 |

- DOC2 on demand was 3, 4, 6 and 4 of 6; up front 6, 6, 6 and 4 of 6. All nine failures called
  the host's fetch first, got its empty page, and then fetched with `signoz_fetch_doc`.
- By the rule written before any session (a margin of three in twelve): the formatting shows no
  effect on these prompts, the phrase can go, and the entry could go. The entry stays without
  the phrase: that build is the highest and the removal the lowest.
- No DOC2 session on any build searched before fetching, so the run does not show the phrase
  causing a needless search; what it shows is fewer sessions going to the host's tool.
- Limits: one prompt tells the builds apart; twelve runs a build; the stand-in always returns an
  empty page, so what a session does with a real page from the host's tool was not seen.

### Not evaluated on the final text (EVL-1)

The first two evaluations ran the old formatting, rule 9's longer sentence, and a routing line
that named three tools with one or two sentences removed. The final text differs in all four,
and by the maintainer's decision only the docs run above used it. What carries over is
inference:

- The chart clause is the same words, `Draw a chart: signoz_render_chart`. The clauses for the
  panel and trace tools are gone; panel prompts passed 9 of 9 on demand with no routing line
  (the unknown arm) and trace prompts 3 of 3 on `main`, which has none.
- The formatting and rule 9 changes were measured on the docs prompts only: 12 against 12 and 9
  against 10.
- The two reworded panel errors had no prompt in any run.

### On the final head (2026-12-16)

- Base instructions 3,950 bytes, confirmed variant 3,987 (the base plus
  `- Draw a chart: signoz_render_chart.`), both preambles 510.
  `TestAppsDiscovery_FollowsWhatTheClientDeclared` requires the variant to be the base text plus
  that line and nothing else.
- The wire catalog's `initialize` entry carries the new base text; its other entries are as
  after the rename.
- `main` is merged in after SigNoz/signoz-mcp-server#515 landed. Its browser harness
  (`mcp-apps/browser/harness.ts`) and its docs take the new tool name, and the catalog keeps its
  page URI (`chart-v1.html`) and sizes. The 21 browser tests of `make check-apps-browser` pass
  with the renamed fixtures.

## Outcome

Done. Discovery follows what the client declared, from the official capability alone:

- A client that declared the view type gets one more routing line,
  `- Draw a chart: signoz_render_chart.`, and no sentence removed. One that declared no support
  stops listing `signoz_render_chart` and `signoz_render_trace`. Every other client sees every
  tool and the base instructions.
- `signoz_render_panel` is `signoz_query_dashboard_panel` and every client lists it, with its
  view link. The first evaluation found that hiding it left "show me this panel" with no data on
  a client without MCP Apps (0 of 3 against 3 of 3); the maintainer chose the rename and the
  narrower hide rule, and the second evaluation passes those prompts in 18 of 18 sessions.
- The base instructions are shorter for every client, 3,950 bytes from 4,091: a shorter first
  heading, no bold on rule titles, no blank lines between rules, a shorter second sentence in
  rule 9, and a docs entry that no longer says a search must come first. No rule and no route
  is removed.
- Verified by protocol tests on both transports and both protocol eras, 25 mutations, the ten
  local check targets, CI with e2e, one review by GPT-6.3 Astra before the rename and its
  read-only pass over the instruction text, and three prompt evaluations (276, 477 and 120
  scored sessions).

Not verified, and left open:

- No host that draws views ran these builds: the evaluations used a client that draws nothing,
  with the capability added by a proxy.
- The `initialize` path of classification ran in tests and the binaries' self-test, in no model
  session.
- A stateless HTTP client before 2026-07-28 that does not support MCP Apps still lists all the
  tools, because its tools/list carries no capabilities.
- With every schema up front and a competing host chart tool, "a visual of how error-log volume
  moved" goes to the host's tool in 2 of 9 sessions on head and 4 of 9 on `main`, and one
  session in three draws the p99 panel a second time with the host's tool on both builds. The
  routing line does not close either.
- The instructions name no route for the panel or trace tool for any client (SUR-11
  exception). The panel tool's name was found in 33 of 33 sessions without one.
- The final instruction text was evaluated on the docs prompts only; see "Not evaluated on the
  final text" above.
- On a host with MCP Apps a question about a panel's values now draws the panel too, since
  the description sends such questions to a tool that links a view. No session could show
  whether that reads well; nothing draws in the evaluation's client.
- The tool still rejects the panel kinds the view cannot draw (histogram, heatmap, scatter,
  geo map, text), although a client without MCP Apps could read their data. Returning that
  data is its own change.
- The two reworded errors ("does not run", "runs") had no prompt: none of the evaluation's
  panels is of a rejected kind. Handler tests pin the text.
