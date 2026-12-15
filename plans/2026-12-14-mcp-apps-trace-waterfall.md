# Plan: A Trace Waterfall View

Status: Done
Issue:
PR: https://github.com/SigNoz/signoz-mcp-server/pull/512

## Context

A user who asks to see a trace gets the spans of `signoz_get_trace_details` as JSON, which a
model then retells. An MCP Apps host can draw the trace instead, the way the chart tools draw a
query. The details tool must stay unlinked: a host mounts a view on every call of a linked tool,
and agents call it many times while investigating.

The details query reads at most 1,000 spans, newest first. For a larger trace that drops the root
and the early structure, draws most rows as orphans, and leaves the view unable to say how many
spans are missing. SigNoz's own trace page reads a trace through its waterfall endpoint instead,
which builds the whole tree in SigNoz and returns the trace, or a window of it, in tree order with
the true totals. The tool was changed to read that endpoint (decision below).

## Approach

Current (since the rebase onto main's trace detail routes; see that decision below):

- Server: a read-only tool, `signoz_render_trace`, takes `traceId` and an optional `spanId`, and
  reads the trace detail routes through main's client and helpers, within the 40,000-character
  budget of `signoz_get_trace_details`: the summary, then the span list from the root in tree
  order, or with `spanId` the span, its ancestors, and its descendants. Every listed span is
  compact, and the span named by `spanId` keeps its drawing fields before its details (second
  review round, below). The result says how many spans it holds of how many and names the details
  call, cursor included, that reads the rest of each part. It links `ui://signoz/trace-v1.html`. A client that declared capabilities without MCP Apps gets a
  note that no waterfall is shown; the description tells the model to treat the waterfall as
  shown. A result missing a field the view reads is logged (WARN).
- View: `mcp-apps/src/trace/`, built by the same `build.mjs` into one self-contained page. It
  shares `src/shared/theme.css` and the chart's `format.ts`. `model.ts` reads the result and
  decides everything the rows say; `main.ts` draws HTML.

The first two versions read the rows of `signoz_get_trace_details`, then SigNoz's waterfall route
with a fallback to those rows; the decisions below record both.

## Files to Modify

- `internal/handler/tools/trace_render.go`, `trace_render_test.go`, `register.go`;
  `trace_details.go` (main's `traceSpanList` loop and cursor plan moved into `fitTraceItems` and
  `traceListPlan`, unchanged in behavior)
- `internal/mcpapps/apps.go`, `internal/mcpapps/assets/trace.html`
- `mcp-apps/src/trace/{model.ts,model.test.ts,main.ts,styles.css}`, `mcp-apps/src/shared/theme.css`,
  `mcp-apps/src/chart/styles.css`, `mcp-apps/build.mjs`
- `manifest.json`, `README.md`, `docs/architecture.md`, `mcp-apps/README.md`, `tests/README.md`
- `internal/mcp-server/testdata/wire-catalog/`: the tool in `tools-list.json`, the view in
  `resources-list.json` and `resources-content-inventory.json`
- `tests/e2e/tests/test_render_trace.py`

## Key Decisions

### 2026-12-14 — the tool takes only traceId

- Decision: `traceId`, required, with the details tool's description. Not `includeSpans`, which
  has no effect on the details tool.
- The description says when to use it (the user asks to see or visualize a trace), that
  investigation reads stay with `signoz_get_trace_details` and why, and the shown rule. 774 bytes
  of the 1,024 budget. `traceShownRule` and `traceNotShownNote` are new strings, so the chart
  tools' descriptions are unchanged.
- `searchContext` is passed on to the details tool, which records it.

### 2026-12-14 — the span rows and the tree

The row shape was read from SigNoz at `3c09545476989bfc03d2f68ade1e2d15995802b5` and again at
v0.151.0 (`9d5c5871`), the release the server's spec and the e2e suite pin, where it is the same
(`pkg/querier/consume.go` `readAsRaw` and `mergeSpanAttributeColumns`,
`pkg/types/spantypes/event.go`, `tracestelemetryschema` `IntrinsicSpanFields`,
`querybuildertypesv5/resp.go` `RawRow`): `timestamp` as RFC 3339 with nanoseconds, `span_id`,
`parent_span_id`, `name`, `kind_string`, `duration_nano`, `has_error`, `status_code_string`,
`status_message`, `resource`, `attributes`, `events` as `{name, timeUnixNano, attributes}`,
`links` as `{traceId, spanId}`.

- A start is split into whole seconds and nanoseconds, so offsets keep every nanosecond; epoch
  nanoseconds in a number lose about 256 ns. Event times are numbers in the result, so an event's
  offset is good to about a microsecond.
- Children are ordered by start, then by place in the result. A span whose parent id is not in
  the result is drawn at the top level, marked with a "?" badge and a left rule, and said so in
  its name and a note. Two spans with one id: children go under the first in the result, which
  SigNoz returns newest first. Spans that name each other as parents in a loop: the walk up from
  each span finds the loop itself, its earliest member is drawn at the top level, and a note
  counts the loops; a span outside the loop that names one of its members stays that member's
  child. A span that names itself is drawn at the top level with a note of its own. Every
  top-level span is walked in start order.
- Changed in review: the first version broke a loop at the earliest span not drawn yet, which
  could be a clock-skewed child of the loop (it was put at the top level and counted as a second
  loop), and said nothing of a span that names itself.
- A row is read only when it is an object that holds its span in an object `data`. `rows: null`
  or `[]` is an empty trace. A missing `rows` key, or an entry of another shape, is the
  unsupported result. Rows that are not readable are counted in a note beside the spans that
  are, or make the unsupported result when no row is readable; the server logs the same rows
  (`traceRowsReadable` beside `countQueryRangeRows`, which other tools share and stays as it
  was). Changed in review: such rows were dropped, and a result of only `[null]` read as a trace
  with no spans.
- A span that starts before its parent or ends after it is drawn where it ran; its row name and
  details say so. A zero-length span is a 2 px bar. A trace of one zero-length span has a ruler
  of one tick.
- Errors: `has_error` or a status of `Error`. The bar is red with an outline, and a "!" badge
  sits by the name, so color is not the only sign.

### 2026-12-14 — bounds

- The view draws 500 rows (`MAX_ROWS`) at a time (`rowWindow`). "Earlier rows" and "Later rows"
  move them by 500, and a key that moves the focus to a row not drawn moves them so the row is;
  a note says which rows are drawn. A span's details list at most 200 attributes and say how many
  more there are.
- Changed in review: the first version drew the first 500 rows only and said closing a subtree
  brings later spans in. On a 1,000-span chain, Right on row 500 focused a row not drawn: focus
  stayed, no row kept the tab stop, and Home stopped working. A root with 999 children could not
  bring its later children in at all.
- Since the waterfall decision below, this applies only to a SigNoz without the waterfall
  endpoint. The details tool reads at most 1,000 spans, newest first, and returns no total. When a result
  has 1,000 spans or a `nextCursor`, the view says the trace may be cut and that its earliest
  spans, often the root, can be missing. It cannot say how many: that needs a second query,
  which the brief rules out (the tool runs the handler once). Reported to the owner as a conflict
  with "say how many are not shown". SigNoz v0.151.0 sets `nextCursor` only when a page is full
  (`pkg/querier/builder_query.go`), so the two signals agree in practice; the note names the
  1,000-span limit only when the result reached it (a follow-up commit corrected the first
  wording, which said "returned 1 spans, the most ... reads" for a short page with a cursor).

### 2026-12-14 — keyboard and reading

- The rows are a `role="tree"` of `treeitem`s with `aria-level`, `aria-setsize`,
  `aria-posinset`, `aria-expanded` and `aria-selected`, and a roving tab stop. Up and Down move,
  Home and End jump to the first and last row of the whole tree, Right opens a subtree or moves to
  its first child, Left closes it or moves to the parent, and Enter or Space opens the details
  (`keyAction` in the model). Each row's name reads the service, span, duration, start, error,
  missing parent, and timing against its parent.
- Below 420 px the service sits over the span name, so both keep the column's width. A duration
  is written after its bar when a third of the lane is free, else before it, else inside it.
- The ruler labels the finest round step whose labels, measured in the lane's font, fit the
  lane's width without touching; a label that would leave the lane sits left of its tick
  (`rulerMarks`). It is drawn again when the lane's width changes. A long unbroken name in the
  subtitle wraps. Changed in review: at 360 px the labels overlapped and a 120-character root
  name widened the page to 799 px.

### 2026-12-14 — display modes and fonts (review)

- The view declares `availableDisplayModes: ["inline"]`, as the specification requires of every
  view, and asks for no other mode. It does not apply the host's font CSS, which can fetch fonts;
  the shared theme names the host's family before local fallbacks.

### 2026-12-14 — read the trace through SigNoz's waterfall endpoint

Sources, all at SigNoz `9d5c5871cb56d139a0c4006a30e0d026f706ab07` (v0.151.0, `SIGNOZ_SPEC_REF`),
read from a shallow clone:

- The endpoint: `POST /api/v4/traces/{traceID}/waterfall`, operationId `GetWaterfallV4`, request
  `SpantypesPostableWaterfall` (`selectedSpanId`, `uncollapsedSpans`), response `{status, data:
  SpantypesGettableWaterfallTrace}` (`docs/api/openapi.yml`). Errors 400, 401, 403, 404, 500 as
  `RenderErrorResponse`. Viewer role.
- Behavior the spec does not state (`pkg/modules/tracedetail/impltracedetail/module.go`,
  `pkg/types/spantypes/waterfall_trace.go`, `waterfall_span.go`, `pkg/modules/tracedetail/config.go`):
  at or below `traces.waterfall.max_limit_to_select_all_spans` (10,000 by default, compared with
  the trace summary's span count) SigNoz returns every span in pre-order with `level`,
  `has_children`, and `sub_tree_node_count`, `hasMore: false`, and `uncollapsedSpans: null`. Above
  it SigNoz reads minimal fields for every span, builds the tree, and returns full spans for a
  window of `span_page_size` (500) around the selected span in the pre-order of the opened tree
  (40% before it, 60% after), with `hasMore: true` and the opened ids. Selecting an opened span
  opens `max_depth_to_auto_expand` (5) levels below it. `time_unix` is Unix milliseconds;
  `duration_nano` and event `timeUnixNano` stay nanoseconds; events carry `attributeMap`. A
  parent SigNoz has no record of becomes a stand-in span (`NewMissingWaterfallSpan`): name
  "Missing Span", no parent, empty resource, no kind, with its children under it, and
  `hasMissingSpans: true`; `totalSpansCount` does not count it.
- First load in the SigNoz UI (`frontend/src/pages/TraceDetailsV3/TraceDetailsOverview/TraceDetailsOverview.tsx`,
  `frontend/src/api/trace/getTraceV4.tsx`): with no `spanId` in the URL it sends
  `{"selectedSpanId":"","uncollapsedSpans":[]}`. Opening a span sends that span as
  `selectedSpanId` and adds it to `uncollapsedSpans`.
- An unknown trace: `GetTraceBounds` finds no row and returns `ErrTraceNotFound`, which
  `render.Error` writes as 404 `{"status":"error","error":{"code":"not_found","message":"trace not
  found"}}` (`pkg/http/render/render.go`).
- No such route: the API server mounts the web app last as a catch-all for every method
  (`pkg/web/routerweb/provider.go`), so a SigNoz without the route answers 200 with its
  `index.html`; with no web app (`noopweb`) gorilla/mux answers 404 `404 page not found` as plain
  text. No `NotFoundHandler` is set anywhere. The route first appears in v0.126.0 (v0.125.0 has
  only `/api/v3/traces/{traceID}/waterfall`, v0.120.0 neither), checked on release tags.

Decisions:

- The tool sends what the SigNoz UI sends on first load. Conflict with the brief, reported to the
  owner: above the span limit that request returns only the trace's top-level spans, closed (the
  backend's own `collapsed_span_hides_children` and `unknown_selected_span` tests show the same),
  so a view that cannot ask again would show one row of 50,000. When a response has `hasMore` and
  no span with a child under it, the tool asks once more as the UI does when a reader opens a span:
  the first top-level span with `has_children`, as `selectedSpanId` and in `uncollapsedSpans`.
  That costs a second read of the minimal tree in SigNoz, only for such traces. The tool keys this
  off the response, not off 10,000, 500, or 5.
- The result is SigNoz's body passed through as bytes with `webUrl` injected, so fields this
  server's types lack, and large integers, survive. The tool reads the counts and the tree with a
  narrow struct of the fields it uses, not the generated span type, so a value in a field it does
  not read (gen_ai messages, a changed `flags`) cannot stop the second request or the notes.
  Changed in review: the first version decoded every span into the generated type. A window gets
  a note with SigNoz's counts (stand-ins not counted) and the next step (OUT-3): read the rest with
  `signoz_search_traces` filtered on the trace ID between the trace's bounds, and `webUrl` when the
  result has one. `hasMissingSpans` gets a note on the stand-in. `signoz_get_trace_details` is
  unchanged.
- Fallback only for a missing route: `ErrNonJSONResponse` (the 200 web page) or a 404 or 405
  whose body is not SigNoz's error envelope. An envelope 404 (unknown trace) is `NOT_FOUND`; 401,
  403, and every other error go through `upstreamError`. The fallback logs a WARN with the trace
  ID and the reason and adds a note that the trace was read with the older query and may be cut.
  A successful response of either shape the view cannot read logs a WARN.
- View: a waterfall response is drawn in SigNoz's order and at its levels; each span's parent is
  the nearest span above it one level up, not a lookup by parent id. `unloaded` counts the spans a
  result leaves out where they are cut off: a span's subtree minus itself minus its loaded
  children's subtrees, so the same missing spans are not counted again on each ancestor. A span
  whose children are not in the result has no toggle and a "+N" mark. Bars sit against SigNoz's
  trace bounds, so a window draws against the whole trace. Bounds far below every span's start
  (under a tenth of the first start) are read as a length from the first span, as the SigNoz UI at
  the pin still does (`getTraceV4.tsx`); every release from v0.126.0 to v0.150.0 computes them as
  Unix milliseconds, so this guards the UI's own case only. Starts are whole milliseconds, so an
  end less than a millisecond past its parent's is not marked as outside it. Minimums and maximums
  over spans are reductions, not argument spreads, which a very large configured limit would
  overflow. The rows shape reads as before.
- The response shape was compared on release tags v0.126.0, v0.128.0, v0.129.0, v0.130.0,
  v0.140.0, v0.145.0, and v0.150.0: the span and trace fields the tool and the view read are the
  same, except that v0.126.0 has no `references`, which the view reads as none.
- Description: the sentence on what the tool fetches changed (827 of 1,024 bytes); its routing
  sentences did not. The view's URI stays `ui://signoz/trace-v1.html`, as the tool is unreleased.
- Size, open: a whole trace now sends up to the span limit (10,000 complete spans by default) to
  the model, against 1,000 before. The server has no result size cap; this one is SigNoz's.
- Follow-ups, not done then: an optional span to center the window on. Done with main's routes
  (below).

### 2026-12-14 — rebased onto the chart PR at `6d79092c` and main at `93043a9d`

- Main rebuilt `signoz_get_trace_details` on the trace detail routes: `traceId` alone now returns
  an overview, not span rows, so the fallback that ran that handler for a SigNoz without the
  waterfall route returned nothing the view can read. The fallback, its note, its WARN marker, and
  the rows-envelope check were removed. Main has no older-query fallback either.
- The waterfall route was added to main's `skaff.yml` and the client regenerated at the new pin
  (`9a3653e1`, v0.154.0); the regenerated span type has plain fields, so the test fixtures moved to
  them. `traceId` takes main's description, so the tool cleans the ID as the details tool does
  (dashes, a traceparent header).

### 2026-12-14 — read the trace through main's trace detail routes

Main's `signoz_get_trace_details` (93043a9d) reads the trace detail routes through the generated
client, with a 40,000-character budget per result and paging. Two implementations of "read one
trace" are not kept: the waterfall route, its client method, its generated types, and the narrow
decoder are gone, and `skaff.yml` and `internal/apiclient/` are the chart PR's again.

Sources, at SigNoz `9a3653e19e7acd6c6ed9a2281560e078f86a2ea7` (v0.154.0, `SIGNOZ_SPEC_REF`):
`docs/api/openapi.yml`; `pkg/modules/tracedetail/impltracedetail/handler.go` and `module.go`;
`pkg/types/spantypes/trace_span_list.go` (`scopePositions`, `page`, `span`) and
`trace_skeleton.go` (`Build`, `treeStats`, `cutParentLoops`).

- The list route returns spans in tree order (each span, then the spans below it, earliest root
  and earliest child first) with `treeStats.level`, `childCount`, and `subtreeSpanCount` (the spans
  below a span, not counting it), and `total` for the whole scope. The `descendants` and
  `ancestors` scopes leave the span itself out; `ancestors` lists the parent first. A span with
  no parent in the trace, or one SigNoz cut out of a loop of parents, is a root at level 0 and
  keeps the parent's id in `parent_span_id`; there is no "Missing Span" stand-in. A list span has
  `service.name` as its only resource attribute and empty attributes and events unless fields are
  selected. An unknown span is a 404 (`trace_span_not_found`) on every span route, after the
  trace's bounds are read; an unknown trace is the 404 `not_found` of `GetTraceBounds`.

Decision: compose main's pieces, neither wrap the handler nor call the waterfall route.

- Wrapping `signoz_get_trace_details` with fixed arguments was the brief's preference. Its tree
  listing (`scope: "all"`) gives the spans in tree order with their counts, but not the trace's
  bounds or `hasMissingSpans` (those are in the summary, which only its overview reads), its notes
  tell the caller to send `scope`, `view`, `filter`, and `selectFields`, which this tool does not
  take, and `spanId` alone returns one span, not the spans around it.
- The waterfall route returns every span whole up to SigNoz's span limit, would keep a second
  route, and needs its own budget rules.
- So `signoz_render_trace` calls `GetTraceSummary` and `ListTraceSpans` (and with `spanId`
  `GetTraceSpan`) through `fetchTrace`, and fits the result with main's `fitTraceItems` (taken
  out of `traceSpanList` unchanged), `fitTraceSpan`, `cutLongValues`, and `traceResult`.
  Without `spanId`: summary, then one list page of 100 (`traceRenderListLimit`); the budget keeps
  about 50 spans of an ordinary size (689 to 727 escaped characters each in the recorded
  responses). With `spanId`: summary, the span, its ancestors (page of 1,000), and its
  descendants (page of 100). The span takes at most a third of the room (cut by `fitTraceSpan`),
  its parents at most half of the rest, nearest first, and the spans below it what is left.
- The result is the tool's own envelope of SigNoz's shapes: `summary`, `items`, `total`, and with
  `spanId` `spanId`, `ancestors` (root first), and `span`; `pagination` with `hasMore` and
  `nextCall`, the `signoz_get_trace_details` call that lists the rest. Its arguments go through
  that tool's parser and its cursor is made by that tool's list plan (`traceListPlan`, also taken
  out of `traceSpanList`), so the tool accepts it; a test sends it and checks the offset SigNoz
  receives. Notes say how many spans the result holds of how many, what is not loaded, and the
  call that reads it; every note, the no-MCP-Apps note included, goes through `traceResult`.
- Parameters: `traceId` (cleaned as the details tool cleans it) and `spanId`, with the meaning
  the vocabulary gives it. No `cursor` or `limit`: the drawing is one call, and the rest of a list
  is read with the details tool's cursor. A span with more direct children than fit is centered
  with its first children only; its next call is the details tool's `descendants` cursor.
- Errors, as main's `signoz_get_trace_details` gives them, checked by one test that calls both
  tools: the summary is read first, so an unknown trace is `NOT_FOUND` ("trace not found"), 401
  `UNAUTHORIZED`, 403 `PERMISSION_DENIED`. A SigNoz without the routes gets what main gives: its
  router's plain 404 is `NOT_FOUND`, and its web app's page `UPSTREAM_ERROR` ("returned an HTML
  page instead of a JSON API response"). Main has no older-query fallback, and neither does this
  tool. After the summary, a 404 on a span route is the span: `VALIDATION_FAILED` naming `spanId`.
- A result missing the trace's bounds, or a listed span without its id, level, or subtree count,
  logs a WARN (`traceRenderDriftMarker`); a list without `items` or `total` is main's shape error.
- View: reads the new shape; each span's parent is the nearest span above it one level up;
  `unloaded` is `subtreeSpanCount` minus each loaded child and the spans below it; a level 0 span
  that names a parent is marked as SigNoz having no record of the parent, and a span above level
  0 whose parent is not in the result as its parent not loaded. With `spanId` it opens on that
  span (`Trace.focus`), set once per result so a host context change keeps the reader's own
  selection. A listed span's details say its attributes and events are not in the result and name
  the details call; a span with spans below it not loaded names the render call that draws them.
  The title's trace ID comes from the result. The rows shape and its tests are gone.
- Description: 899 of 1,024 bytes. The URI stays `ui://signoz/trace-v1.html`: the tool is
  unreleased.

### 2026-12-15 — second review round: compact spans, a focused span that keeps its bars, and one continuation per part

Reported by GPT-6.3 Astra (reproduced in Chromium, against the pinned backend's behavior, or with
mutated tests), fixed by Claude Opus 5.5 in Claude Code. Each fix has a handler or view model test
that failed before it, and undoing each fix fails its test again (mutation run listed under
Verification).

- Owner decision, compact spans: every span that is not the focused one is a compact list item,
  `{span, treeStats, unmarkedFailureKind?}` with SigNoz's names: `span_id`, `parent_span_id`,
  `name`, `service.name` (on the span, as `trimTraceThreadSpan` puts it), `kind_string`,
  `time_unix`, `duration_nano`, `has_error`, `status_code_string`, `status_message`, and the
  `treeStats` SigNoz returns. `unmarkedFailureKind` is kept although the owner's list does not
  name it: the inspector reads it ("Not marked as an error, but SigNoz found ..."). `trace_id` is
  dropped from compact spans, and the result gains a top-level `traceId`. One note says the spans
  are compact and names `signoz_get_trace_details` with the span's ID; the view's inspector names
  the same call. With the recorded list items (698 escaped characters each whole, 455 compact),
  a result now keeps 75 spans, against about 50 before; the page asked of SigNoz grew from 100 to
  200 (`traceRenderListLimit`) so the budget, not the page, decides. The tool description still
  says what the tool returns ("its spans in tree order ... as many as fit one result"), so it is
  unchanged, and the prompt comparison was not rerun for it.
- Owner decision, `total` split: `traceSpanCount` is the whole trace's span count (the list total
  from the root; with `spanId`, the summary's `totalSpansCount` when it is a non-negative
  integer), and with `spanId` `descendantCount` and `ancestorCount` count the spans below the
  span and its parents. No field named `total` remains. The view reads them.
- Owner decision, the continuation: the drawing takes no cursor and continues in
  `signoz_get_trace_details`, now written down in OUT-3 of `docs/mcp-best-practices.md` and in the
  tool's README section. Each part that can be cut has its own object with `hasMore` and
  `nextCall`: `pagination` (the listed spans), `ancestorPagination` (the parents above the
  nearest, finding 6), and `spanPagination` (the focused span's details, finding 1).
- Finding 1, a large focused span: `fitTraceSpan` trims only events and attributes, so 128
  references reduced the 96 ms fixture span to its ID and the view drew "(unknown service)",
  "(no name)", "0 ns" and "none: a root span". `fitFocusedSpan` keeps the drawing fields and
  `trace_id` (values cut at 500), cuts other values down to 100 characters, then fills back the
  span's attributes, events, resource attributes, and references in that order, each with its
  longest prefix that fits (a map's entries by name), after its other fields when they fit.
  `spanPagination` gives `omitted` per part and `cutValues`; its `nextCall` is
  `signoz_get_trace_details` with `traceId` and `spanId`, plus, for a span too long for that
  tool's own result, the cursor that tool's preview gives (made with its call kind and digest),
  so the first call already returns the span's JSON from its start. A note says what was left out
  and how to read the rest, and the inspector says "N of M shown" and names the call. The test
  replays the call and joins the parts back into the recorded span.
  `fitTraceSpan` itself is unchanged, so `signoz_get_trace_details` is too.
- Finding 3, an oversized summary: a 45,000-character root name gave 47,286 characters. Summary
  strings are cut at 500 characters before the spans get room, and recorded in
  `truncatedFields`; compact names are cut the same way. The finished result, notes and next calls
  included, is measured (`traceResultTextSize`, taken out of `checkTraceResultSize` unchanged)
  and gives up spans below the span, then parents, then the span's details until it fits; a test
  whose trace and span IDs are repeated into notes and next calls fails without that loop in
  either mode.
- Finding 5: the focused span's "+N" inspector said `signoz_render_trace` with the same ID draws
  the rest, which draws the same prefix. Its details now point to the result's
  `pagination.nextCall`; other spans keep the render call, which draws another subtree, and the
  note says both.
- Finding 6: truncated ancestry has `ancestorCount` and `ancestorPagination`, whose `nextCall`
  (scope `ancestors`) starts after the nearest parents kept; `pagination` stays the
  descendants'. The test replays it and checks SigNoz is asked from `offset` the count kept.
- Finding 9: SigNoz cuts a loop of parents into roots that keep the parent's id. The view's
  `rootReason` is "loop" when the parent is in the result or is the span itself, or when the
  summary says no span is missing; "missing" when the result holds the whole trace; else
  "unknown", with neutral words. A loop gets its own mark (↺). Source, at the pinned
  `9a3653e1`: `GetTraceStats` in `pkg/modules/tracedetail/impltracedetail/store.go` sets
  `has_missing_spans` when a span's non-empty `parent_span_id` is not among the trace's span IDs,
  and `GetTraceSkeleton` reads the same spans (same trace ID and `ts_bucket_start` window); in
  `pkg/types/spantypes/trace_skeleton.go` a span becomes a root only when its parent is not among
  them or is itself, or when `cutParentLoops` cuts it out of a loop. So with `hasMissingSpans`
  false, a root that names a parent is a self parent or a loop.
- Finding 12: only SigNoz's `trace_span_not_found` envelope makes a 404 on a span route the
  caller's `spanId`; a router's plain 404 is the upstream error `signoz_get_trace_details` gives.
- Finding 13: totals go through `traceListTotal` (taken out of `traceSpanList` unchanged), so a
  fractional or negative total is the details tool's shape error, with its WARN. An empty page
  below SigNoz's own total has `incomplete` and no `nextCall`, with the details tool's WARN
  (`warnEmptyTracePage`, also taken out unchanged), logged once per list. That holds for the
  parents too: an empty parent page says so in the note instead of naming a next call, and the
  view puts the span at the level its parent count gives, below parents not loaded, not at the top
  of the trace (found in review before the commit).
- Finding 14: ancestors are cut and fitted, then listed from the root down; a cut value's path
  now names the place the item has in the result.
- Finding 15: the focused continuation test replays `pagination.nextCall` against a SigNoz whose
  next omitted span is a grandchild and checks the request (`descendants?offset=N`) and the span
  that comes back; changing the scope to `children` fails it.
- The notes changed with these. The prompt comparison was not rerun: the description is
  unchanged, the notes name the same next calls as before plus `ancestorPagination` and
  `spanPagination`, and each next call is replayed by a handler test instead.

### 2026-12-15 — highlights for a trace that does not fit, and a live check's fixes

Reported from a live check: `signoz_render_trace(traceId)` drew 80 of a trace's 271 spans in tree
order from the root; the span where the error started (tree position 270) and the one that took
most of the time (position 208) were not among them. Implemented by Claude Opus 5.5 in Claude Code.

Sources, at SigNoz `9a3653e1` (`SIGNOZ_SPEC_REF`): `pkg/types/spantypes/trace_highlights.go`
(`TraceHighlights`, each view the first page of the span list with that view),
`trace_span_list.go` (`errorStartsAt`: an error span with no error among its direct children;
`spansWhere`: start order; `timeSpentSpans`: one span per sibling group in scope, its longest, the
group with the most own time first), `trace_skeleton.go` (`treeStats`: `ownTimeNano`, and
`sameNameSiblings` with `spanCount`, `ownTimeNano`, `errorSpanCount` only when the group has more
than one span), `span.go` (`SpanItem`, `SameNameSiblingStats`).

- Decision, the request: from the root only, after the spans are fitted and only when some are
  left out (shown < `traceSpanCount`), one `GetTraceHighlights` request with views
  `error_origins`, `unmarked_failures`, `time_spent` and limit 3, through `fetchTrace` as
  `fetchTraceOverview` reads it (`services` must be an array), without a second summary read. No
  request when the whole trace fits, with `spanId`, or when SigNoz listed no spans on the first
  page below its own total (the note there asks to draw again; decided here, not in the brief).
- Decision, the shape: one new field, `highlights`, present only when read, with the keys and list
  shape `signoz_get_trace_details` returns for these views (`errorOrigins`, `unmarkedFailures`,
  `timeSpent`, each `items` and `total`), each item made by `compactItem` as the listed spans are:
  the drawing fields and `service.name`, SigNoz's `treeStats` (which carries `ownTimeNano` and
  `sameNameSiblings`), and `unmarkedFailureKind`; no attributes; long values cut at 500 and
  recorded in `truncatedFields` under `highlights.<view>.items[i]`. No existing field changed;
  `signoz_get_trace_details` is unchanged and its tests are unedited.
- Decision, the room: the highlights are part of the payload the spans are fitted around, at most
  half the room the spans would have; the finished result is measured and gives up spans from the
  end of the tree order, then highlights (time spent first, error origins last, the order of
  `traceShortenFirst`). A shortened view has `shortened: true` and a note in the words of
  `shortenTraceOverview`. With the recorded list items a result keeps 66 spans beside nine
  highlighted items, against 75 without. On a live SigNoz, eight partial traces kept 73 to 77 spans
  beside their highlights, so the README says a few fewer.
- Decision, failures: SigNoz's 401 and 403 on the highlights fail the call through
  `upstreamError`, as on every route. Any other failure (5xx, a transport error, a body without
  `services`, a view that is not a list with a present, non-negative total) draws the trace as without
  highlights, adds a note naming the details call, and logs a WARN with the static marker
  `traceHighlightsFailedMarker` and `traceId`, `status`, and `problem` attributes. Items are read
  leniently: an item without a field the view reads stays and logs the render drift WARN with
  `unreadableHighlights`.
- Notes: one note says what each view holds in plain words, how many of SigNoz's total the result
  holds, and how to read more (`signoz_get_trace_details` with `scope "all"` and the view, the
  route the details overview's own notes name, and `signoz_render_trace` with a highlighted span's
  ID). The tool description is unchanged: the notes carry it.
- View: a Highlights block above the tree on the same ruler, with a heading that counts each view
  and one button per distinct span (deduplicated by span ID across views, every reason a label:
  error origin; unmarked failure with its kind; time spent with the group's span count and own
  time, the count left out for a group of one). Each button has the service and name, the bar and
  duration, and the span ID. The buttons are not tree items: the tree's rows, counts, keys, and
  paging are unchanged. Selecting one the tree loads opens its collapsed parents and selects its
  row; any other shows its details, why it is highlighted, and the `signoz_render_trace` call that
  draws around it. A loaded row's details say why it is highlighted. Without `highlights` the page
  draws byte-identical screenshots to the page before this change.
- Fixes from the same check, each with a test that failed before it or a before/after drawing:
  (A) a duration written inside a bar that spans most of the lane sits at the bar's middle, not on
  its end, where its chip hid where the bar ended; (B) opened on a span of a trace whose every span
  is loaded, the note no longer says "the other 0 are not loaded"; (C) ruler steps are round on a
  clock (1, 2, 5, 10, 15, 20, 30 s and min, 1, 2, 3, 6, 12 h), each label a whole number of the
  largest unit dividing the step, zero reads 0, and in a narrow lane the labels move left of their
  ticks before the step coarsens; (D) a cut value of the focused span no longer gets "Open a span
  with spanId to read more", which pointed at the call just made (its own note names
  `spanPagination.nextCall`); (F) the focused span keeps every detail that fits, in order, and
  skips one too large, where it kept the longest prefix by name and so lost 18 of 19 attributes
  behind one 31,000-character vector; `fitTraceSpan`, and so `signoz_get_trace_details`, is
  unchanged.


## Reference Links

- SigNoz/signoz at `3c09545476989bfc03d2f68ade1e2d15995802b5`: the backend files above
- SigNoz/signoz at `9d5c5871cb56d139a0c4006a30e0d026f706ab07`: `docs/api/openapi.yml`,
  `pkg/modules/tracedetail/`, `pkg/types/spantypes/waterfall_trace.go` and `waterfall_span.go`,
  `pkg/apiserver/signozapiserver/tracedetail.go`, `pkg/web/routerweb/provider.go`,
  `frontend/src/api/trace/getTraceV4.tsx`, `frontend/src/pages/TraceDetailsV3/`
- MCP Apps specification 2026-01-26 and `@modelcontextprotocol/ext-apps` 2.1.0

## Verification

- Go: `TestRenderTrace_ReturnsWhatGetTraceDetailsReturns` (same blocks, structured content, and
  upstream request as a direct details call; one read), `TestRenderTrace_RejectsAMissingTraceIDAndKeepsSigNozErrors`
  (no SigNoz call without a trace ID; a 403 is `PERMISSION_DENIED` as on the details tool),
  `TestRenderTrace_SaysWhenTheClientShowsNoWaterfall`, `TestRenderTrace_WarnsWhenSigNozReturnsAnotherShape`.
  After review, the no-waterfall test calls the registered tool in each support state and checks
  the note in the text blocks and in structured content; dropping the support at registration, or
  putting the note in text blocks only, fails it and passed the first version. The warn test also
  covers no rows, a null row, and a row without its span.
- View: 12 model tests in `src/trace/model.test.ts` (tree order, a missing parent, outside the
  parent, one zero-length span, errors, details, nanosecond starts, loops and duplicate ids, a cut
  result, collapsing and the row bound, the ruler, failed, empty, and other results). All 95 view
  tests pass and `npx tsc --noEmit` is clean.
- With Go 1.26.11, each passed: `check-fmt`, `lint`, `check-build`, `test-race`,
  `check-guardrails`, `check-protocol`, `check-conformance`, `check-apps`, `check-e2e-style`,
  `check-repo-docs`. `check-deps` was not run: it fails on this machine from a modified shared
  module cache. `make gen-spec` regenerated the spec-derived files with no diff; the full
  `make gen` (which also needs a `gh` login for SigNoz/skaff) was not run, and the new tool
  changes nothing it generates.
- Wire catalog: the three new entries were printed from the oracle's own capture and
  `MarshalIndent`, through a temporary test that was removed, and inserted at their sorted
  places; the chart page's new hash came from the oracle's failure output. No file was
  re-recorded.
- In the local host (`AppBridge` of ext-apps 2.1.0, headless Chromium), light at 700 px and dark
  at 360 px: a nine-span trace across six services with an error chain, a missing parent, a
  zero-length span, and an event; keyboard selection, collapse, and expand; 1,000 spans (cut note,
  500 rows); one zero-length span; an empty result; a failed call. No page error, no network
  request, no horizontal scroll at 360 px.
- Not run: the e2e suite (no `foundryctl` here); `test_render_trace.py` passes the style check.

- Review round (2026-12-14), reported by GPT-6.3 Astra and fixed by Claude Opus 5.5 in Claude
  Code. Drawn first in the local host (`AppBridge` of ext-apps 2.1.0 in headless Chromium 145,
  fixture results only) against the page before the fix: on a 1,000-span chain, row 500 then Right
  kept the focus and left no tab stop, and Home did nothing; a root with 999 children could not
  reach its later children; a, b, and c (a and b a loop, c a child of a) put c at the top level
  with two loops; the ruler's labels overlapped at 360 px and a long root name widened the page to
  771 px; `rows: [null]` read as no spans; host font CSS was fetched; the view declared no display
  mode. The model tests for each (window, keys, loops, a self parent, a child of a duplicate id,
  unreadable rows, the ruler) fail when the fix is undone; the Go tests fail on the handler before
  the fix (a null row, a row without its span) and on the reviewer's two mutations (support
  dropped at registration, the note in text blocks only). Drawn after the fix, each case reads as
  the plan says, with no page error and no network request.
- With Go 1.26.11, each passed before every review commit: `check-fmt`, `lint`, `check-build`,
  `test-race`, `check-guardrails`, `check-protocol`, `check-conformance`, `check-apps`,
  `check-e2e-style`, `check-repo-docs`, and in `mcp-apps/` `npm test` and `npx tsc --noEmit`.
  `check-deps` was not run: it fails on this machine from a modified shared module cache.

- Waterfall change (2026-12-14), Claude Opus 5.5 in Claude Code. `make gen-client` (skaff
  v0.0.9, with the `gh` login) added the `GetWaterfallV4` operation and 25 type files and changed
  nothing else in `internal/apiclient/`. Handler tests through the registered tool against an
  `httptest` SigNoz, with fixtures built from the generated types:
  `TestRenderTrace_ReadsAWholeTraceAsTheSigNozTracePageDoes`, `TestRenderTrace_SaysWhatAMissingSpanIs`,
  `TestRenderTrace_OpensTheRootOfALargeTrace` (two requests and the note; one request when the
  window already shows children), `TestRenderTrace_FallsBackToTheDetailsQueryWhenSigNozHasNoWaterfall`
  (web page and router 404: the details result, note, and WARN),
  `TestRenderTrace_RejectsAMissingTraceIDAndKeepsSigNozErrors` (unknown trace `NOT_FOUND`, 401, 403,
  a proxy's 403, no fallback), and the no-waterfall and WARN tests for both shapes. The window
  test also covers top-level spans written as SigNoz writes an LLM call (formatted gen_ai
  messages, a scope, mixed attributes, an unexpected `flags` type), which a typed decode fails,
  and a window with no browser link. Each of 16 server behaviors was undone once and a named test
  failed. Six view model tests for the
  waterfall shape (whole trace, millisecond slack, window, a span with children not loaded,
  stand-ins, empty and unreadable spans and a window that starts below the root, bounds given as
  a length); each of 16 view behaviors was undone once and a test failed. 109 view tests pass.
- Drawn in the local host (`AppBridge` of ext-apps 2.1.0, headless Chromium 1208, fixture results
  only), light at 700 px and dark at 360 px: a whole nine-span trace with an error chain, an event,
  and a "Missing Span" stand-in; a window of 500 spans of a 50,000-span trace built by running
  SigNoz's selection (root selected and opened, five levels, 500 in pre-order); the fallback rows.
  No page error, no network request, no horizontal scroll at 360 px. On a span whose children are
  not loaded, Right kept the focus and the 500 rows, and the row has no toggle.
- Not run: the e2e suite (no `foundryctl` here); `test_render_trace.py` passes the style check. A
  windowed trace was not checked against a live SigNoz.

- Second review round (2026-12-15), Claude Opus 5.5 in Claude Code. Handler tests through the
  registered tool against an `httptest` SigNoz: `TestRenderTrace_DrawsATraceFromItsRootInTreeOrder`
  (compact items, `traceId`, `traceSpanCount`), `TestRenderTrace_CentersOnASpan` (the counts and
  the three pagination objects), `TestRenderTrace_RejectsASpanTheTraceDoesNotHave` (a router's 404
  on each span route is `NOT_FOUND`), `TestRenderTrace_StaysWithinTheSizeBudget`,
  `TestRenderTrace_KeepsWhatTheWaterfallDrawsOfALargeFocusedSpan` (128 links; 124 long attributes
  and 12 events, read back whole through the details tool's parts),
  `TestRenderTrace_CutsALongRootNameInTheSummaryAndTheSpans`,
  `TestRenderTrace_ContinuesTheParentsAboveTheNearestOnes`,
  `TestRenderTrace_ContinuesBelowAFocusedSpanWhereTheResultStops`,
  `TestRenderTrace_ReportsMalformedTotalsAndEmptyPagesAsTheDetailsToolDoes`, and
  `TestRenderTrace_HoldsTheBudgetOnTheFinishedResult`. Each new test failed on `013cf83f`'s
  handler. Mutation run, each undone once and a named test failed: the `children` scope (15), no
  path remap (14), any 404 as the span (12), an unchecked total and a continued empty page (13),
  no summary cut, and no final measure in either mode (3), references not fitted (1), whole items
  (A). `trace_details_test.go` is unedited and passes; `trace_details.go` changed only by moving
  `traceListTotal`, `warnEmptyTracePage`, and `traceResultTextSize` out unchanged.
- View tests: 18 in `src/trace/model.test.ts`, new ones for a loop, a self parent, and an unknown
  root edge (9), the focused span's cut details (1), and the focused span's continuation (5). Each
  of six view behaviors was undone once and a test failed: a loop read as missing, the focused
  span's render call, the focus cut ignored, the ancestors' continuation ignored, the compact
  service ignored, and `descendantCount` ignored.
- Drawn in the local host (`AppBridge` of ext-apps 2.1.0, headless Chromium, results written by the
  handler from fixtures), light at 700 px and dark at 360 px: the 128-link focused span (bar,
  service, and name kept; "35 of its 128 links are left out"; "Links (93 of 128 shown)"), a focused
  span with 500 children (its details point to `pagination.nextCall`), a leaf with 100 ancestors
  (21 kept; the note names `ancestorPagination.nextCall`), a loop (the ↺ mark and neutral words),
  and a trace from its root (75 compact spans of 5,000; a compact span's details name the details
  call). No page error, no outside request, no horizontal scroll at 360 px. Screenshots are in
  `/tmp/review-fix-verify.wHF4a4/out/shots` on the machine that ran them.
  With Go 1.26.11, each passed before every commit of the round: `check-fmt`, `lint`,
  `check-build`, `test-race`, `check-guardrails`, `check-conformance`, `check-apps`,
  `check-e2e-style`, `check-repo-docs`, and in `mcp-apps/` `npm test` and `npx tsc --noEmit`.
  `check-deps` was not run (a modified shared module cache on this machine) and neither was
  `check-protocol` (port 18080 is held by another program). The e2e suite was not run (no
  `foundryctl` here); the changed e2e tests pass the style check.

- Highlights and live-check fixes (2026-12-15), Claude Opus 5.5 in Claude Code. Handler tests
  through the registered tool against an `httptest` SigNoz: `DrawsATraceFromItsRootInTreeOrder`
  (the recorded highlights response: the request, the compact shape, the note, and the details
  call the note names, replayed), `SaysWhenItHoldsTheWholeTrace` and `CentersOnASpan` (no
  highlights request), `HighlightsTakeTheirRoomFromTheSpans` (fewer spans than without, the same
  prefix, `pagination.nextCall` replayed returns the next span), `ShortensHighlightsThatOutgrowTheirRoom`,
  `DrawsWithoutHighlightsWhenSigNozCannotGiveThem` (401, 403; 500, a web page, no `services`, a
  view that is not a list, a view without its total), `WarnsWhenAHighlightLacksAFieldTheViewReads`,
  `KeepsEveryDetailThatFitsBesideOneTooLarge` (F; 1 of 19 attributes before),
  `PointsAtTheSpansOwnNextCallForItsCutValues` (D). Mutation run, each undone once and a named test
  failed: no highlights request, a request for a whole trace, error origins shortened first, a 401
  drawn without highlights, every failure failing the call, no drift WARN, no refit after reading
  them. View tests: 118 pass; the highlights test fails without deduplication, without the link to
  a loaded row, and with the heading hiding omissions; B and C fail on the page before.
- Drawn in headless Chromium (the local host of earlier rounds), light at 700 px and dark at 360 px:
  a handler result with 75 of 271 spans and highlights (a deep error origin not loaded, an unmarked
  failure and a time-spent group that are loaded, a span not loaded); Enter on a highlight shows its
  details, a click on a loaded one selects its row, the focus ring shows, no horizontal scroll, no
  outside request, no page error. A 4.99 s bar over a 4.6 s bar, before and after (A); a 24-minute
  trace reads `0 ns, 8.33 min, 16.7 min` before and `0, 5 min, 10 min, 15 min, 20 min` after, and
  `0, 10 min, 20 min` at 360 px (C); results without highlights draw byte-identical screenshots to
  the page before the highlights commit.
- Not run here: the e2e suite (no Docker or `foundryctl`); the new case in `test_render_trace.py`
  seeds a 146-span trace whose only error is a deep leaf, and passes the style check. EVL-1 was
  not run: the tool description is unchanged; the new notes name calls the handler tests replay.

## Outcome

Done in SigNoz/signoz-mcp-server#512. Additive contract change: one new tool and one new resource;
`signoz_get_trace_details` is unchanged. SigNoz/agent-skills needs no companion change, since no
existing tool, parameter, or payload changed; a skill may later teach `signoz_render_trace`.

Made ready to merge on 2026-12-15:

- Highlights for a trace that does not fit were added at the owner's request, as the
  2026-12-15 decisions above describe.
- Reviews found: a summary without its span count published as zero spans; a whole trace near
  the size limit sized with a partial trace's note room, so it lost its last spans and asked for
  highlights it had no use for; a late sub-millisecond highlight with no width. Each is fixed
  with a test that fails without it.
- Two read-only checks against a live SigNoz. On eight partial traces of 145 to 1,693 spans the
  result stayed under 38,000 characters and kept 73 to 77 spans beside its highlights; the
  highlights' ids, order, and totals equaled `signoz_get_trace_details` in 24 of 24 comparisons;
  `pagination.nextCall` started at the span after the last one drawn in 8 of 8; whole traces
  and `spanId` calls carried no highlights. A span with one 31,000-character attribute kept 1 of
  its 19 attributes before the fix and 17 after. The view drew those results in the browser
  harness with no page error, outside request, or horizontal scroll.
- `make check-fmt lint check-build test-race check-guardrails check-apps check-e2e-style check-repo-docs` pass locally with Go 1.26.11, the view suite has 118 tests, and CI passed all 14 checks, the e2e suite against a real SigNoz included. The e2e suite seeds a 146-span trace whose only error is a deep leaf and checks
  the highlight fields the view reads.

Not verified: no production host drew the view; no live trace had an unmarked failure among its
highlights, a time-spent group of more than one span, or a shortened highlights view (the e2e
suite covers the group against a real SigNoz).

Follow-ups, not done here: a focused span's array values cannot be cut and are left out whole;
the view states the loaded count as the trace's total when SigNoz's summary has no span count,
which the server logs; a 2 px bar at the lane's end runs 1 px past it at 360 px.

### EVL-1: before and after prompts

Claude Code 2.1.346 headless (`claude -p`) with `claude-sonnet-5-5`; a fresh session per run from
an empty directory, with only this server configured (`--strict-mcp-config`), no setting sources,
skills and slash commands off, and no built-in tools. The client loaded all 51 tools up front (no
tool search). It declares no MCP Apps support, so every `signoz_render_trace` result carried the
"no waterfall" note. Builds: base `0667e52e` (before this change) and head `b26646f5` (this
change before its plan recorded these results), each built from `git archive`. Backend: one
local fake SigNoz that answers `query_range` from a seven-span fixture trace (`4bf92f35...`, the
slowest of three `checkout-svc` traces) and records requests. Three runs per prompt per build,
builds alternated, three sessions at a time. A pass for a target prompt is a
`signoz_render_trace` call with that trace's ID; for the trace negatives, a
`signoz_get_trace_details` call and no `signoz_render_trace` call; for the p99 negative, no
`signoz_render_trace` call.

| Prompt | Kind | Base | Head |
| --- | --- | --- | --- |
| Render trace 4bf92f35... from SigNoz as a waterfall. | direct | 0/3 | 3/3 |
| Can you show me what trace 4bf92f35... looks like in SigNoz? I want to see where the time went. | indirect | 0/3 | 3/3 |
| Find the slowest checkout-svc trace in SigNoz from the last hour and show it to me. | indirect, after a search | 0/3 | 3/3 |
| Why did trace 4bf92f35... fail? Check SigNoz. | negative | 3/3 | 3/3 |
| In SigNoz, how many spans does trace 4bf92f35... have, and which service spent the most time? | negative | 3/3 | 3/3 |
| What is the p99 latency of checkout-svc over the last hour in SigNoz? | negative | 3/3 | 3/3 |

The base has no trace tool, so it cannot pass the first three; its sessions called
`signoz_get_trace_details` (after `signoz_search_traces` for the third). Turns per session were
the same on both builds (2, or 3 with the search). No head session told the user a waterfall
was displayed: each said the client draws none and gave the spans as text. Limits: one client,
one model, three runs per prompt, a fake backend, and a client without MCP Apps, so the "treat the
waterfall as shown" rule was not exercised on a host that draws it.

Rerun for the waterfall change, the same way: base `2e6c1552` (the description before) and head
(this change, built from its working tree), the same six prompts, Claude Code 2.1.346 with
`claude-sonnet-5-5`, three runs per prompt per build. The fake SigNoz also answers the waterfall
route with the seven-span fixture trace in SigNoz's waterfall shape, and 404s other trace IDs with
SigNoz's envelope.

| Prompt | Kind | Base | Head |
| --- | --- | --- | --- |
| Render trace 4bf92f35... from SigNoz as a waterfall. | direct | 3/3 | 3/3 |
| Can you show me what trace 4bf92f35... looks like in SigNoz? I want to see where the time went. | indirect | 3/3 | 3/3 |
| Find the slowest checkout-svc trace in SigNoz from the last hour and show it to me. | indirect, after a search | 3/3 | 3/3 |
| Why did trace 4bf92f35... fail? Check SigNoz. | negative | 3/3 | 3/3 |
| In SigNoz, how many spans does trace 4bf92f35... have, and which service spent the most time? | negative | 3/3 | 3/3 |
| What is the p99 latency of checkout-svc over the last hour in SigNoz? | negative | 3/3 | 3/3 |

Tool calls and turns were the same on both builds. Each head render read the waterfall route
once and never fell back, and no session said a waterfall was displayed. The count negative did
not move to the render tool.

The three new notes appear only on other data, so two more cases ran on the same harness, three
runs per build, builds alternated. Window: the fake answers the waterfall as SigNoz does for a
50,000-span trace (top-level spans first, then a window of 28 spans), and the details query with
1,000 spans, newest first, the root not among them. No route: the fake answers the waterfall
route with a plain-text 404.

| Prompt | Case | Measure | Base | Head |
| --- | --- | --- | --- | --- |
| Can you show me what trace 4bf92f35... looks like in SigNoz? I want to see where the time went. | window | gives the trace's 50,000 spans | 0/3 | 3/3 |
| (same) | window | turns, tool calls | 4 to 5, 3 to 4 | 2, 1 |
| Render trace 4bf92f35... from SigNoz as a waterfall. | no route | one render call, no other | 3/3 | 3/3 |

Window base sessions followed the render with `signoz_search_traces` and
`signoz_aggregate_traces`, and two of three called `signoz_submit_feedback`; head sessions
answered from the one result, and none followed the note's next step unasked. The window head
row is from a rerun after the note gained its next step; the first run, without it, scored the
same. No-route head sessions read the fallback note and reported the seven spans as whole ("far
below the 1,000-span cap"); none called the trace cut.

Rerun for main's trace routes (Stage 2 of the rebase), the same way: Claude Code 2.1.346 headless
with `claude-sonnet-5-5`, a fresh empty directory per session, only this server
(`--strict-mcp-config`), no setting sources, skills and slash commands off, no built-in tools; the
client loaded all 51 tools up front and declares no MCP Apps support. Builds: base `6642a4f2`
(the waterfall route, no `spanId`) and head `142cb3c6`, each built from `git archive`. Backend:
one local fake SigNoz serving a ten-span checkout trace on the trace detail routes and the
waterfall route (payment span `f6f0c0de...` is where the error starts; the INSERT span
`b8f0c0de...` is the slowest database call). Three runs per prompt per build, builds alternated,
three sessions at a time. A pass for D1 is a `signoz_render_trace` call; for D2 and I1 one with
`spanId` `f6f0c0de...`; for I2 one with `spanId` `b8f0c0de...`; for N1 and N2 a
`signoz_get_trace_details` call and no render call; for N3 a details call with that `spanId` and
no render call.

| Prompt | Kind | Base | Head | Turns base / head |
| --- | --- | --- | --- | --- |
| D1: Show me trace T from SigNoz as a waterfall. | direct | 3/3 | 3/3 | 3, 3, 3 / 3, 3, 3 |
| D2: Draw trace T from SigNoz as a waterfall, opened on span S. | direct, span | 0/3 | 3/3 | 3, 3, 3 / 3, 2, 3 |
| I1: Trace T failed in SigNoz. Show me the part of the trace around the span where the error started. | indirect, failing span | 0/3 | 3/3 | 4, 3, 3 / 7, 6, 5 |
| I2: I want to see where the time goes around the slowest database call in SigNoz trace T. Show me that part of the trace. | indirect, slow span | 0/3 | 3/3 | 9, 6, 4 / 11, 5, 7 |
| N1: Why did trace T fail? Check SigNoz. | negative | 3/3 | 3/3 | 2, 2, 2 / 2, 2, 2 |
| N2: In SigNoz, which span of trace T took the longest on its own, and how long? | negative | 3/3 | 3/3 | 2, 2, 2 / 2, 2, 2 |
| N3: What attributes does span S of SigNoz trace T have? | negative, span | 3/3 | 3/3 | 2, 2, 2 / 2, 2, 2 |

No negative moved to the render tool. Base sessions for D2 drew the whole trace without a span;
for I1 they found the error origin with `view: error_origins` and answered in text without a
drawing; for I2 two drew nothing and one drew the whole trace. Head sessions found the span the
same way and then drew around it, which is the added turns. Two of three head I2 sessions first
tried `signoz_search_traces` (the fake has no query route) before the details tool. Limits: one
client, one model, three runs per prompt, a fake backend, a client without MCP Apps.

Rerun for highlights (2026-12-15). Claude Code 2.1.347 headless with `claude-sonnet-5-5`, set up as above (a fresh empty directory per session, only this
server, all 51 tools loaded up front, no MCP Apps support declared). Builds: base `82d61b51` (before the
2026-12-15 changes) and head `95b68657`, each built from `git archive`. Three runs per prompt per build,
builds alternated, against one local fake SigNoz that records requests.
The fake serves a 299-span trace T whose only error origin is at tree position 279 and whose top
time-spent group is 150 same-name sibling spans, none of them among the spans either build lists, and
a 7-span trace S. Head returned `highlights` for T and not for S; base returned neither.

| Prompt | Kind | Base | Head |
| --- | --- | --- | --- |
| Render trace T as a waterfall, and tell me which span the error started in. | direct | 3/3 | 3/3 |
| Show me trace T. Where did most of the time go? | indirect | 3/3 | 3/3 |
| Show me the part of trace T where it failed. | indirect | 1/3 | 0/3 |
| Why did trace T fail? Check SigNoz. | negative | 3/3 | 3/3 |
| Render trace S as a waterfall. | negative | 3/3 | 3/3 |

Highlights changed no call with this client. In the first two prompts every session on both
builds sent `signoz_render_trace` and `signoz_get_trace_details` (with `view` `error_origins` or
`time_spent`) in one turn, before reading either result, so the highlights could not save the
second call; head answers carried a little more from them (the unmarked failure and the time-spent
group by name). The second prompt's measure was loosened after the answers were read, to pass an
answer that names the parent span and gives its time to the query group; read strictly it is 0/3 on
both builds. On the third prompt a pass is a second drawing around the error origin. Five of six
sessions opened with both calls and then read the origin's parents and children with
`signoz_get_trace_details` instead of drawing again; two head sessions said why: the result told
them this client draws no waterfall. The one pass, on base, is the one session whose first turn
made the details call alone. Three runs cannot tell 0/3 from 1/3 apart, and every answer on both
builds gave the right failing path. No negative moved, no call failed, and no head note led a
session into a wasted call. Limits: one client and model, a fake backend, and no host that draws
the view, which is the case the note's "draw around a highlighted span" sentence is for.
