# Plan: mcp-apps-rendering-reliability

Status: Done
Issue:
PR: https://github.com/SigNoz/signoz-mcp-server/pull/515

## Context

The chart and trace views had model tests (`node --test`), but their drawing code (`main.ts`) had
none, and nothing checked that the pages the binary embeds draw in a browser. Five failures were
reproduced in headless Chrome against the pages built at `672270b6`:

- (a) When `canvas.getContext("2d")` returned null, the chart page showed its title and a "Reset
  zoom" control and nothing else: no plot, no data table, no query, no message. When it threw for
  the first chart of a two-chart view, the second chart was never drawn.
- (b) A time series whose series' `values` field was renamed (`samples`) read "The query returned
  no data for this window.", the same as a query that matched nothing. Scalar sections dropped rows
  that were not arrays, and list panels dropped rows that were not records, without a word.
- (c) A drawing from the root that left spans out and carried no `highlights` (the server could
  not read them) showed the partial waterfall with nothing said about the highlights.
- (d) A host that completed the handshake and sent no result left "Running the query…" or
  "Reading the trace…" on screen forever.
- (e) The SDK runs each host message handler in a promise chain and drops what it throws, so an
  exception while building a view left a half-drawn page and no message; an exception in a chart's
  draw microtask left a blank plot.

## Approach

- Browser tests in `mcp-apps/browser/` load `internal/mcpapps/assets/*.html` into a sandboxed
  srcdoc iframe through the ext-apps `AppBridge` (bundled in memory by esbuild, served with
  `route.fulfill`, so nothing listens on a port), send fixtures as the tool input and result, and
  assert what a reader sees: plot pixels and series colors inside uPlot's plot area, bar and arc
  geometry, waterfall bars against the ruler lane, keyboard selection of a highlight, and the
  failure states. Every case runs at 700 px light and 360 px dark and fails on sideways scroll, a
  page or console error, any request, or an ask of the host.
- Each failure gets a visible fallback that leaves the rest of the page usable, with text set by
  `textContent`, both themes, 360 px, and `role="status"` or `role="alert"`. No telemetry, no
  `sendLog`, no request, no server tool call.
- The model decides what a view says of entries it cannot read and of missing highlights, so those
  words are pinned in `model.test.ts`; the browser tests check the page shows what the model and
  `src/shared/fallbacks.ts` decided.

## Files to Modify

- `mcp-apps/browser/{host.ts,harness.ts,chrome.ts,chart.test.ts,trace.test.ts}` — new browser tests
  and the host they run in.
- `mcp-apps/src/shared/fallbacks.ts` — new: the result wait, the late and fault messages, the fault
  listeners, and the handler guard both views share.
- `mcp-apps/src/chart/{main.ts,model.ts,model.test.ts}` — a chart with no canvas, unreadable series
  and rows, the late result, the fault guard.
- `mcp-apps/src/trace/{main.ts,model.ts,model.test.ts,fixtures.ts}` — `highlightsUnread`, the late
  result, the fault guard; the synthetic results the model tests and the browser tests share.
- `mcp-apps/{package.json,package-lock.json,tsconfig.json}` — `playwright-core`, `test:browser`,
  type-checking `browser/`.
- `Makefile`, `.github/workflows/checks.yaml` — `check-apps-browser`, in `make ci` and the `apps` job.
- `internal/mcpapps/apps.go`, `internal/mcpapps/assets/*`, the wire catalog's URI lines and derived
  values, `manifest.json`, `README.md`, `docs/architecture.md`, `mcp-apps/README.md`, `CLAUDE.md`,
  `CONTRIBUTING.md` — the page versions and the docs.

## Key Decisions

### 2026-12-15 — playwright-core 1.65.1 with the machine's Chrome

- Decision: drive Chrome with `playwright-core` 1.65.1, pinned exactly, using `CHROME_PATH`, else
  `CHROME_BIN`, else the usual install path; fail with how to name one when none is found.
- Rationale: it downloads no browser (`npm ci --ignore-scripts` still works), `context.route`
  refuses every request, `addInitScript` reaches the view's frame, and `context.clock` moves timers
  inside the sandboxed srcdoc frame (checked before building on it). 1.65.1 was published
  2026-11-13; 1.65.2 (2026-12-01) was within hours of the two-week floor. The dependency is only in
  `browser/`, and `make check-apps` proves the pages build byte-identical.
- Alternatives rejected: Chrome's DevTools protocol by hand, which would rebuild clock control,
  frame targeting, and request routing.

### 2026-12-15 — 20 seconds before a result is called late

- Decision: `RESULT_WAIT_MS = 20_000`, started when the handshake completes and restarted on each
  tool input; a result, a cancellation, or teardown stops it.
- Rationale: a render tool's query takes seconds. The server lets an upstream read run for up to
  600 s (`DefaultQueryTimeout`), and the MCP TypeScript SDK times a request out after 60 s by
  default (`DEFAULT_REQUEST_TIMEOUT_MSEC` in `@modelcontextprotocol/core` 2.4.0), so a legitimate
  result can come later; the message says it may still come, and a late result is drawn and clears
  it. A slow query of more than 20 s shows the message first. Tests move Playwright's clock instead
  of waiting.

### 2026-12-15 — when the trace view says highlights could not be read

- Decision: `highlightsUnread` is set when the result has no `span` and no `spanId`, its `items`
  list is non-empty and shorter than `traceSpanCount`, and `highlights` is not an object.
- Rationale: it is `renderTraceFromRoot`'s own test (`int64(shown) < total && len(items) > 0`),
  read from the result's fields. `items` is counted as listed, readable or not, as the server counts
  it. A `highlights` object whose lists were shortened to nothing still counts as read. No note
  text is parsed and the result shape is unchanged, so no handler test was needed.

### 2026-12-15 — what counts as unreadable

- Decision: a series is unreadable when it is not an object, or its `values` is neither `null` nor
  `[]` and holds no point with a time; a scalar row when it is not an array, or every row of an
  entry with no columns; a list row when it is not a record.
- Rationale: SigNoz's `TimeSeries` declares `values` without `omitempty` at the pinned ref
  `9a3653e1` (`pkg/types/querybuildertypes/querybuildertypesv5/resp.go`; the generated client's
  `omitempty` comes from the spec marking it optional), and the query tools pass the body through
  as `json.RawMessage`, so an empty series always carries `null` or `[]`. A renamed or
  missing `series` or `aggregations` field, and a series whose points have times but no readable
  value, still read as empty or as gaps.

### 2026-12-15 — a chart with no canvas

- Decision: check `self.ctx` in uPlot's init callback, draw the first frame there with `batch()`
  (uPlot otherwise draws it in a microtask past any catch), catch a throwing constructor or first
  paint, and on any of them remove what the chart put on the page and show "Not drawn" in the
  plot's place, with `notDrawnText` saying how many series the data table shows. Remarks on how a
  plot is drawn (`drawingRemarks`) and the percent note show only under a drawn chart. The legend keys
  only drawn charts' series, and the zoom control hides when no chart is drawn. The color probe
  reads any failed step, a `SecurityError` from `getImageData` included, as no measurement; the
  trace ruler's measurer reads a throwing `getContext` as no canvas.
- Rationale: the data table, the query, the notes, and the other charts need no canvas.

### 2026-12-15 — the last-resort guard

- Decision: `render()` catches; every host message handler is wrapped by `guarded`; window `error`
  events that carry an error and `unhandledrejection` show one message per render under the title,
  over what was drawn. `app.onerror` is not used.
- Rationale: the SDK drops handler exceptions; a chart draws in a microtask. `app.onerror` also
  fires for malformed host messages, which are not drawing errors. A ResizeObserver loop notice
  has no error and is ignored.

### 2026-12-15 — one live region announces a late result and unreadable entries

- Decision: each view's persistent readout is the only live region that reports its state: a
  late result, or the entries of the result it cannot read. `stateReadout` writes the readout only
  when that state changes, and it remembers the last state rather than reading it back, because
  tooltips and zoom also write the readout. The visible copies are for the eye: the late message
  has no role, and the unreadable lines are `role="note"`.
- Rationale: the late text was in two live regions, and both were rewritten on every redraw, so a
  theme change announced it again. A `role="status"` line that every redraw rebuilds is a new live
  region each time. The warning callouts (SigNoz warnings, the trace's "No highlights") keep their
  `role="status"` as before.

### 2026-12-15 — page versions

- Decision: `ui://signoz/chart-v6.html` and `ui://signoz/trace-v2.html`.
- Rationale: a host may cache a page by URI for 24 hours; both pages changed.

### 2026-12-16 — page versions count from a release

- Decision: both pages are `ui://signoz/chart-v1.html` and `ui://signoz/trace-v1.html`, replacing
  the decision above, and `main`'s `chart-v5.html`. A page's version now rises once per release
  that changes it, not once per change (`mcp-apps/README.md`, `internal/mcpapps/apps.go`).
- Rationale: maintainer review. No release has carried a page (`v1.1.1` holds none), so no host
  outside development has cached one and five chart versions named nothing a user could have.
- Cost: a host that drew a development build under `chart-v1.html` or `trace-v1.html` may draw
  that copy for up to 24 hours.

## Reference Links

- `plans/2026-12-14-mcp-apps-trace-waterfall.md` (2026-12-15 highlights decision)
- `internal/handler/tools/trace_render.go` (`renderTraceFromRoot`, `fetchRenderHighlights`)
- `mcp-apps/README.md` (Browser tests)

## Verification

Before and after, the final browser tests against the pages built at `672270b6`
(`MCP_APPS_PAGES`) and at HEAD:

| Fallback | Test | `672270b6` pages | HEAD |
|---|---|---|---|
| a | a chart this client gives no canvas says so in place of the plot, and the rest of the page still works | fails: no data table or query appear (waits for `.extras`) | passes |
| a | a chart whose canvas fails leaves the view's other charts drawn | fails: the second chart is never drawn | passes |
| b | series and rows the view cannot read are counted on the page, never shown as no data | fails: "The query returned no data for this window." | passes |
| c | a partial trace without highlights says they could not be read; a whole trace and one with them do not | fails: no line | passes |
| d | a result that does not come is called late, not pending forever, and draws when it does come | fails: still "Running the query…" after 21 s | passes |
| d | a host that connects and sends no result gets a late message, and the trace draws when it comes | fails: still "Reading the trace…" | passes |
| e | an error while a chart draws ends in a visible message, and what was drawn stays | fails: no message | passes |
| e | an error while the waterfall is built ends in a visible message, and what was drawn stays | fails: no message | passes |
| e | an error in a host message the chart handles ends in a visible message, and the chart stays | fails: no message | passes |
| e | an error in a host message the waterfall handles ends in a visible message, and the waterfall stays | fails: no message | passes |

The pages of the intermediate commit `62c4136b` also failed the first (every `getContext` throwing
sent the chart to the last-resort message) and the two host-message tests; `fd0c1476` fixed them.
The other eight tests pass on both builds.

Mutations of the drawing code, each built into a scratch copy and run against the browser tests:

| Mutation | Caught by |
|---|---|
| chart lines stroked transparent | a time series draws each series… (54 of 100,167 plot pixels painted) |
| every series in the first slot's color | a time series draws each series… (series 2 has 0 pixels of its color) |
| bar and area fills transparent | a stacked bar panel and a percent area panel… (4,980 of 100,167 painted) |
| top list bars of zero length | a number, a top list, … (bar widths 0,0,0) |
| donut arcs with no path | a number, a top list, … (arcs 0×0) |
| waterfall bars of zero width | the waterfall draws each span… (root is 2 px wide) |
| waterfall bars all at the trace's start | the waterfall draws each span… (auth starts at 0 px) |
| waterfall rows reversed | the waterfall draws each span… (row order) |
| ruler with no marks | the waterfall draws each span… (0 ruler marks) |
| a highlight's button does nothing | the highlights block lists… (details never open) |

The problem detectors were each made to fire once in a scratch script: a `fetch` and an image
request from inside the view's frame were refused and reported, `#app` at `min-width: 2000px` read
as sideways scroll at 360 px, and a `tools/call` posted to the host was reported. Every case that
does not cause an error on purpose also fails when the page shows its last-resort message.

Stability: the 18 browser tests ran 10 times in a row, all passing, 5.81 to 6.00 s a run including
Chrome's launch; the slowest test took 1.24 s. Run locally on macOS with Playwright's
chrome-headless-shell build 1200, not on Linux or full Chrome.

Checks at `fd0c1476` (`GOTOOLCHAIN=go1.26.11`): `make check-fmt lint check-build test-race
check-guardrails check-apps check-apps-browser check-e2e-style check-repo-docs` pass (lint 0 issues,
19 guarded tests, 18 browser tests), and `npm --prefix mcp-apps test` passes 120 tests. The last
commit changes only the browser tests, a comment, and this plan; `make check-apps
check-apps-browser check-repo-docs` and `npm --prefix mcp-apps test` pass on it.

Not run: CI for this stacked branch, so the `apps` job has not run on an Ubuntu runner's Chrome.

### 2026-12-15 — review fixes

A review reproduced these at `0c91af3c`, and each was reproduced again before it was fixed:

- A failing first paint of one chart (its `measureText` throwing) left a blank, focusable plot
  with a normal description, and showed the last-resort message. The first paint now runs inside
  the chart's own boundary.
- A `SecurityError` from the color probe's `getImageData` removed a stacked chart's data table and
  query and a number panel's value. The probe now reads it as no measurement.
- The legend listed series that only a failed chart had, and a redraw that lost every canvas kept
  the zoom control. Both now follow the charts drawn.
- The late-result text was in two live regions and was announced again on every redraw, and
  nothing announced the entries the view could not read. See the decision above.
- "Not drawn" said the data table had the chart's values, but the table shows at most 12 series.
  A percent panel's footnote described a tooltip on a plot that was not there, and remarks such as
  "drawn as lines" stayed under a chart that was not drawn.
- Test gaps: a broken handshake hung the suite. WebSockets were seen but not blocked. A
  display-mode request passed as no ask. Waits for `.message` matched the pending text. The
  stacked colors test checked only coverage. The empty-result wording was pinned twice.

| Test | `0c91af3c` pages | HEAD |
|---|---|---|
| a chart whose first paint fails says so in its place, and the view's other charts stay drawn | fails: the first chart's blank plot stays (times out waiting for its ink) | passes |
| a client that will not read canvas pixels back still draws every chart and value | fails: the stacked chart never draws | passes |
| a chart whose canvas fails leaves the view's other charts drawn | fails: six legend entries for three drawn series | passes |
| a redraw that loses every canvas leaves no zoom control or legend behind | fails: "Zoomed to …Reset zoom" stays | passes |
| a chart this client gives no canvas says so in place of the plot, … | fails: the percent footnote about the tooltip (at `7e226206`: an unstacked bar panel's "drawn as lines" remark) | passes |
| series and rows the view cannot read are counted on the page, … | fails: no live region holds the unread text (at `7e226206`: a theme change adds its `role="status"` line again) | passes |
| a result that does not come is called late, … (chart) and a host that connects and sends no result … (trace) | fail: the late text is in two live regions; a theme or locale change rewrites the readout twice and adds a live region | pass |

`notDrawnText` is pinned in `model.test.ts`. The browser tests take the not-drawn, empty, and
other-shape text from the model. The last-resort drawing test now breaks a later paint (after a
legend click), because a failing first paint is now the chart's own fallback.

Scratch proofs, not committed:

- With `MCP_APPS_PAGES` pointing at a page that never connects, the case fails after 10.2 s with
  "the chart view's MCP Apps handshake did not finish within 10 s". The old harness hung until it
  was killed at 45 s.
- A `new WebSocket` from the view's frame to a local server got close code 1008 and was reported,
  and the server saw 0 connections. Under the old harness the server saw 2.
- A `ui/request-display-mode` posted from the view is reported as an ask of the host.
- With every result reaching the host 300 ms after the test sent it, the 21 browser tests pass.
  The old tests fail 3 cases: two chart cases assert against "Running the query…", and one trace
  case against "Reading the trace…".
- Every stacked fill forced to black, built into a scratch copy, leaves 0 band-colored pixels in
  both frames and both panels. The new test fails; the old one passed.

Each ordinary series is now parsed once (`readListed`). The model tests cover the unread
counts.

Checks at `36dc3c41` (`GOTOOLCHAIN=go1.26.11`): `make check-fmt lint check-build test-race
check-guardrails check-apps check-apps-browser check-e2e-style check-repo-docs` pass (lint 0 issues,
19 guarded tests, 21 browser tests), and `npm --prefix mcp-apps test` passes 121 tests. The 21
browser tests ran 5 times in a row, all passing, 11.36 to 12.18 s a run including Chrome's launch;
the slowest test (the no-canvas one, which now draws 4 more pages) took 2.83 s. Other apps kept the
machine's load average near 6 and every test ran about 1.5 times slower than before. At `7e226206`,
on a quieter machine, 5 runs took 7.23 to 7.35 s and the slowest test 1.42 s.

## Outcome

Done in SigNoz/signoz-mcp-server#515. The four failures reproduced against the pages of
SigNoz/signoz-mcp-server#512 each end in a visible message, an uncaught error ends in the
last-resort message, and 21 browser tests draw the committed pages. No tool, parameter, result,
or description changed; SigNoz/agent-skills needs no companion change. Nothing is sent anywhere.

- CI: the `checks / apps` job ran the suite on the Ubuntu runner's Chrome, 18 of 18 on the first
  head and 21 of 21 in 38 s on the head with the review fixes, against about 11 s locally. The PR
  was opened against `main` for those runs, because PR checks run only there, and was then
  retargeted to the branch of SigNoz/signoz-mcp-server#512.
- Review: GPT-6.3 Astra on xhigh, two passes. The first found twelve problems, all real and all
  fixed (the section above). The second found the fixes sound for the first paint, the color
  probe, the handshake bound, the waits, WebSockets, display-mode asks, and the late notice, and
  raised eight more cases. They are left as follow-ups, because each needs a second failure on
  top of the first or a fault injected after the chart has drawn, and the last-resort message
  already covers an error in a later repaint:
  - a canvas method that starts throwing after the first paint leaves that chart blank under the
    last-resort message, and does not recover;
  - a series hidden in one chart, then another chart losing its canvas on a theme change, leaves
    the first with no legend button to show it again;
  - with one chart failed and another on wider buckets, a drag over only the failed chart's
    buckets zooms the other to an empty range;
  - a result that arrives after the late notice clears the announcement without saying it came;
  - a second, different result in one view can leave the first's keyboard readout in place;
  - the stacked-fill test does not catch two bands swapping colors;
  - with more series than the chart draws and no canvas, the "12 of its N series" count is of the
    drawn series, not of all returned, and a color caption counts a failed chart's colors.

Not verified: no production host drew these pages, and the test host applies no content security
policy.
