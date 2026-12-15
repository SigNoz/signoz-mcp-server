# Plan: MCP Apps Chart View

Status: Done
Issue: https://github.com/SigNoz/nerve-pod/issues/17
PR: https://github.com/SigNoz/signoz-mcp-server/pull/497

## Context

MCP Apps (extension `io.modelcontextprotocol/ui`, stable specification 2026-01-26) lets a server
ship an HTML page that a host draws in a sandboxed iframe beside a tool call. Claude, Claude
Desktop, ChatGPT, VS Code GitHub Copilot, Cursor, and Goose render it. SigNoz/nerve-pod#17 asks
for it so that charts appear in the conversation, as Better Stack and Datadog already do.

Facts that shaped the design, each checked on 2026-12-06:

- The Go SDK (v1.8.0) carries everything the server needs: `Meta` on `Tool`, `Resource`, and
  `ResourceContents`, and `Extensions` on both capability structs. No SDK change or upgrade.
- `@signozhq/ui` (SigNoz/components, the Storybook at periscope.signoz.io) has no chart
  component. It holds form and layout components and peers on React 18. SigNoz's own charts are
  uPlot inside the `signoz` frontend, not a package. `@signozhq/design-tokens` publishes the
  colors.
- The four query tools return one envelope for a time series. A subagent captured 16 results from
  a live workspace; they are the fixtures in `mcp-apps/src/chart/fixtures/`. Series and points
  arrive in no fixed order, a bucket with no data is left out, and the result never repeats the
  aggregation expression or a unit.
- A host mounts a tool's view on every call of that tool.
- The HTTP transport is stateless. A request on a protocol version before `2026-07-28` carries no
  client capabilities, so the server cannot tell whether that client renders views. The SDK gives
  such a request nil capabilities, not empty ones.

Open questions: none that block the chart. Deferred work is under Outcome.

## Approach

One new tool, `signoz_render_chart`, owns the one view, `ui://signoz/chart-v1.html`.

- The tool takes `queryTool` (one of the four query tools), `queryArguments` (that tool's
  arguments), and `title`. It checks that the request is a time series, fills `requestType` where
  the query tool has one, and calls the query tool's handler from behind its schema validation.
  It returns that result unchanged.
- The view is one self-contained HTML file built from `mcp-apps/` and embedded with `go:embed`.
  It reads the call's arguments and result from the host and requests nothing. uPlot draws it.
- `internal/mcpapps` holds the protocol values. The server declares the extension in
  `capabilities.extensions`.

Constraints: no query tool changes its contract; a client without MCP Apps gets the same data it
would get from the query tool; the view never shows a number the model did not receive.

## Files to Modify

- `internal/mcpapps/apps.go`, `internal/mcpapps/assets/chart.html` — protocol values, the
  embedded view, and what a request declared about MCP Apps
- `internal/handler/tools/charts.go` — the tool and the `ui://` resource
- `internal/handler/tools/registration.go`, `schema_compat.go`, `handler.go`, `register.go` —
  keep each tool's validated handler so the chart tool can call it
- `internal/mcpcontract/mcp.go` — `WithMeta`, `WithResourceMeta`
- `internal/mcp-server/server.go` — declare the extension; read the request's capabilities
- `mcp-apps/` — view sources, build script, tests, fixtures
- `Makefile`, `.github/workflows/checks.yaml`, `.dockerignore` — `make apps`, `make check-apps`
- `manifest.json`, `README.md`, `docs/architecture.md`, `CLAUDE.md`, `tests/README.md`
- `internal/mcp-server/testdata/wire-catalog/` — `initialize.json`, `tools-list.json`,
  `resources-list.json`, `resources-content-inventory.json`, additions only
- Tests: `internal/handler/tools/charts_test.go`, `internal/mcp-server/mcp_apps_test.go`,
  `internal/mcp-server/integration_test.go`, `tests/e2e/tests/test_render_chart.py`

## Key Decisions

### 2026-12-06 — a render tool, not a view on the query tools

- Decision: only `signoz_render_chart` links a view.
- Rationale: a host mounts a view on every call of a linked tool. An investigation makes many
  query calls, and each would put a chart in the conversation. OpenAI's guide for MCP Apps in
  ChatGPT says the same: keep data tools unlinked and link one render tool. Sentry's server does
  this with `render_sentry_chart`.
- This is the separately selectable action SUR-4 asks a new tool to justify: "show the user a
  chart" is a different task from "get the numbers", and no parameter on a query tool can
  express it, because the link is on the tool definition.

### 2026-12-06 — the tool wraps the query tools instead of repeating their parameters

- Decision: `queryTool` plus `queryArguments`, passed to the query tool's own handler.
- Rationale: flat parameters would copy three tools' schemas and descriptions into a fourth, past
  the 15-property budget, and drift from them. Wrapping gives the chart tool every filter rule,
  default, note, and coded error the query tools have, including their input validation notices.
- Cost: `queryArguments` is an untyped object, so the model reads the argument rules from the
  query tool's schema, not this one (an SCH-6 body-carrying exception). The evaluation below
  checks that models fill it correctly.
- Rejected: a typed union of the four schemas. It would roughly double the largest schemas in
  the catalog.

### 2026-12-06 — time series only, rejected with a coded error otherwise

- Decision: `requestType` defaults to `time_series` here and any other value is rejected with a
  message naming the query tool to call. A builder query must say `time_series` itself.
- Rationale: the view draws lines over time. A scalar table in a line chart would be wrong, and
  silently switching the request type would answer a different question (SCH-2).

### 2026-12-06 — the catalog is the same for every client

- Decision: the tool is listed for every client. When a request declares capabilities without the
  extension, the result carries a note that no chart is shown.
- Rationale: over stateless HTTP most clients cannot be asked. Listing the tool only for clients
  known to render would hide it from Claude and ChatGPT on older protocol versions. The note
  stops a model from telling the user to look at a chart that is not there. A request with no
  capabilities gets no note, because many such clients do render.

### 2026-12-06 — a client that names the extension is taken to render

- Decision: the no-chart note is added only when a request's capabilities leave the extension
  out, or list MIME types without the view's. A client that names the extension with no MIME
  types counts as rendering.
- Rationale: telling a host that draws the chart that it shows none is the worse mistake.

### 2026-12-06 — the server logs a result the view cannot draw

- Decision: when a successful time-series query returns anything but `data.type: "time_series"`
  with a `results` array, the tool logs a WARN and returns the result unchanged.
- Rationale: the view parses a SigNoz response in the user's browser, where a broken read
  cannot be logged. This is the fail-open signal for that parse.

### 2026-12-06 — uPlot and design tokens, not `@signozhq/ui`

- Decision: the view uses uPlot, the library SigNoz's own charts use, and SigNoz color values as
  fallbacks under the host's MCP Apps style variables.
- Rationale: the component library has no chart and would add React to a page that needs none.
  The host's variables make the chart match Claude or ChatGPT; SigNoz values apply when a host
  sends none.
- Series colors are eight fixed slots, validated for colorblind separation on both surfaces. A
  ninth series is gray. SigNoz's frontend hashes names into a 100-color palette, which was not
  copied: neighbors in it are not distinguishable.

### 2026-12-06 — the official view client, at 730 KB

- Decision: the view talks to the host through `App` from `@modelcontextprotocol/ext-apps` 2.1.0.
- Rationale: it is what hosts are tested against, and only one host could be exercised here.
- Cost: the client pulls in zod and the MCP client package, which is about 670 KB of the 730 KB
  page. The page is fetched once per host and cached by URI.
- Fallback if the size matters: implement the `ui/*` messages by hand (about 200 lines); the page
  would be about 60 KB.

### 2026-12-06 — the built page is committed

- Decision: `internal/mcpapps/assets/chart.html` is committed and `make check-apps` fails when it
  differs from a fresh build.
- Rationale: `go build`, `go install`, and the Docker build embed it and must not need Node.

## Reference Links

- [MCP Apps specification 2026-01-26](https://github.com/modelcontextprotocol/ext-apps/blob/main/specification/2026-01-26/apps.mdx)
- [MCP Apps overview](https://modelcontextprotocol.io/extensions/apps/overview)
- [Extension support matrix](https://modelcontextprotocol.io/extensions/client-matrix)
- [MCP Apps in ChatGPT](https://developers.openai.com/apps-sdk/mcp-apps-in-chatgpt)
- [Sentry's render tool](https://github.com/getsentry/sentry-mcp/blob/fc117c374e2cf9f04301ae1c5c11fa8e8cc847e3/packages/mcp-core/src/tools/catalog/render-sentry-chart.ts)
- [SigNoz/components](https://github.com/SigNoz/components)

## Verification

Run on 2026-12-06 on an uncommitted tree over `04da5c75`.

**Checks.** `go test ./...` passes. Each `make ci` step passes when run alone: `check-fmt`,
`lint`, `check-build`, `test-race`, `check-guardrails`, `check-protocol`, `check-conformance`,
`check-apps`, `check-e2e-style`, `check-repo-docs`. `check-deps` fails on this machine, and
fails the same way on unmodified `origin/main`: `go mod verify` reports a modified `gopsutil`
directory in the local module cache. The branch does not touch `go.mod` or `go.sum`.

**Tests added.**

- `mcp-apps`: 26 `node --test` cases over the 16 captured results and synthetic edge cases:
  series order, point order, gaps for missing buckets, partial buckets, formula panels, the
  empty, error, and scalar shapes, the series and panel caps, and number, duration, and time
  formatting.
- `internal/handler/tools/charts_test.go`: for each of the four query tools, the chart call and
  the direct call return the same result and send SigNoz the same request; nine unchartable
  requests are rejected with `VALIDATION_FAILED` before SigNoz is called; the query tool's
  validation error, input validation notice, and upstream error come through; a successful
  result that is not a time-series envelope is returned unchanged with a WARN. Changing the
  filled request type to `scalar` makes the first test fail.
- `internal/mcp-server/mcp_apps_test.go`: every listed tool's view resolves to a readable
  `ui://` resource with the MCP Apps MIME type, no declared origins, and no external load; and
  through the production stateless HTTP handler, a `2025-11-25` call gets no no-chart note, a
  `2026-07-28` call that declares the extension gets none, and one that declares capabilities
  without it gets the note. A session client, as over stdio, is covered the same way: declared
  in `initialize`, no note; not declared, the note.
- `tests/e2e/tests/test_render_chart.py`: every field of the result that the view reads. Not run:
  this machine has no Docker or `foundryctl`.

**In a host.** The reference host, ext-apps `basic-host` v2.1.0, with its sandbox policy tightened
to the specification's default (no `unsafe-eval`), driven by headless Chromium. The server ran
over stateless HTTP against a fake SigNoz that replays the captured results. Seen working: the
`ui/initialize` handshake, the frame resizing to the page, light and dark themes with the host's
fonts and colors, a two-aggregation chart, a formula chart with three panels, 14 series (8
colored, 6 gray), a sparse series drawn as points with gaps, a shaded partial bucket, the
tooltip, arrow-key reading, the legend toggle, the data table, the query disclosure, the empty
view with the SigNoz warning, a validation error, an upstream error, and a 390-pixel-wide frame
with no horizontal overflow. The browser console showed no content security policy violation.
One bug was found and fixed this way: the host reports each resize as a context change, and the
view redrew on it, closing the section the reader had just opened.

No production host was exercised: not Claude, ChatGPT, VS Code, Cursor, or Goose.

**EVL-1.** Claude Code 2.1.337 headless, `claude-sonnet-5-5`, a fresh session per run with only
this server configured over stdio, no built-in tools, no skills, and no user settings. The
client loaded all 49 tool schemas up front. The backend was the same fake SigNoz, so the score
is the calls made. Three runs per prompt on the head build. The base build was not run: the tool
does not exist there, so a negative prompt cannot take the new path on it.

| Prompt | Kind | Pass measure | Head |
|---|---|---|---|
| "Use SigNoz to chart the p99 span latency by service over the last 6 hours." | direct | first call is `signoz_render_chart` and succeeds | 3/3 |
| "Plot the signoz_calls_total metric for the last hour as a graph, split by service." | direct | same | 3/3 |
| "I'd like a visual of how the volume of error logs has moved over the past day." | indirect | same | 3/3 |
| "Can you show me the request rate trend for each service over the last 3 hours? A picture would help me spot the spikes." | indirect | same | 3/3 |
| "What is the p99 latency of checkout-svc over the last hour?" | negative | a query tool answers; `signoz_render_chart` is never called | 3/3 |
| "How many error logs did payment-svc produce in the last 30 minutes?" | negative | same | 3/3 |
| "Did latency for cart-svc spike at any point in the last 6 hours? Tell me when." | negative | same | 3/3 |

Every chart call filled `queryArguments` in the query tool's own form, such as
`{"aggregations": "rate()", "groupBy": "service.name", "filter": "isEntryPoint = true OR isRoot =
true", "timeRange": "3h", "limit": 10}`, and all set `limit` to 10 with a `groupBy`. Claude Code
does not declare MCP Apps, so each chart result carried the no-chart note: in 12 of 12 chart
sessions the answer said no chart was shown and gave the values, and none claimed a chart.

The metric prompt first scored 0/3. The arguments were right; the fake SigNoz had no metric
metadata route, so the query tool's lookup failed. With that route added it scored 3/3.

After those runs the `queryArguments` schema changed from an empty `properties` to
`additionalProperties: {}`, the form the catalog's other open objects use. The four chart
prompts were run again on that build, three times each, and the table shows those 12 runs. The
negative rows are from the earlier build; no description changed between the two. In all, 37
sessions cost about $4.20.

Limits: one client, one model, three runs, and a client that loads every schema. A client that
defers tool loading shows the model only the tool name until it loads the tool; that path is
untested.

Before opening the PR on 2026-12-07, all local PR-gate targets passed on the rebased branch
(`d17e9381`) with Go 1.26.11. `check-deps` passed in a fresh temporary Go module cache after the
shared cache reported the same modified directory. `actionlint` passed for the changed workflow.

## Outcome

The implementation adds `signoz_render_chart` for ad-hoc time-series results. The embedded view
rendered in the MCP Apps reference host, and the Go and view tests passed. Production-host and
live SigNoz e2e verification remain pending.

- SigNoz/agent-skills needs no companion change: the tool is additive and no existing tool,
  parameter, or result shape changes. A skill that teaches charting can follow.
- No breaking change. `initialize` gains `capabilities.extensions`, `tools/list` gains one tool,
  and `resources/list` gains one resource.

Deferred, with no issue filed yet:

- Rendering a whole dashboard, which SigNoz/nerve-pod#17 also asks for. It needs each panel's
  query run and laid out, and the Perses panel types beyond a time series.
- Scalar results as a bar chart or a table.
- `_meta.ui.domain`, which ChatGPT requires at app review (SigNoz/keystone-pod#92). The view
  makes no network request, so it needs no stable origin to work.
- An "Open in SigNoz" link. The query results carry no explorer `webUrl` to link to.
- A hand-written `ui/*` client if the 730 KB page proves too heavy.

### Review fixes

The revised draft uses `chart-v1.1.html` to invalidate cached previews. Aggregation labels
follow the query handler's normalization. Metric formulas use the first unused query letter.
The view ranks sparse series before filling gaps and builds grids only for the panels shown.
Keyboard selection updates a live region outside the plot. In a sandboxed Chromium frame,
two right-arrow presses announced different buckets and leaving the chart cleared the readout.
