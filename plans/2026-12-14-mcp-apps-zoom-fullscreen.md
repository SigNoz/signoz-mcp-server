# Plan: Zoom and Full Screen in the Chart View

Status: Done
Issue:
PR: https://github.com/SigNoz/signoz-mcp-server/pull/512

## Context

A reader of a chart drawn by `signoz_render_chart` or `signoz_render_panel` could not look closer
at part of the window or give the chart more room. Both are view-only: the view has the whole
result and draws a part of it; the host can show the view full screen.

## Approach

In the chart view only (`mcp-apps/src/chart`), still `chart-v5` (the URI was raised once, by the
change before this one).

- Zoom: uPlot's drag selection (`cursor.drag` with `setScale: false`) reports a time range; the
  model's `zoomTo` snaps it to buckets over every panel; each plot's x scale is set to it. The
  zoom lives at module level beside the legend's hidden set, so a redraw keeps it and a new tool
  input clears it. No query runs.
- Full screen: the `App` declares `availableDisplayModes: ["inline", "fullscreen"]`, as the
  MCP Apps specification (2026-01-26, "Display Modes") requires of a view before it asks. A
  control shows only when the host context lists the mode it would ask for, in either direction,
  and it asks with `app.requestDisplayMode`. The view moves on the request's answer and on a host
  context change that names `displayMode`, so the host can leave full screen by itself.

## Files to Modify

- `mcp-apps/src/chart/model.ts` — `bucketsWithin`, `zoomTo`, and their tests; after review also
  `shownBuckets`, `cursorBucket`, `nextBucket`, `emptyNote`, `partialNote`, `bridgeNote`,
  `chartLabel`, `zoomText`, `screenControl`, `modeAnswered`, `modeAfterChange`
- `mcp-apps/src/chart/format.ts` — `formatWindow` to the second when asked
- `mcp-apps/src/shared/theme.css` — local fallbacks after the host's font family
- `mcp-apps/src/chart/main.ts` — selection, the zoom bar, reset by button and double-click, the
  keyboard walk over the shown buckets, partial marks only on shown buckets, the time axis ticks
  of a zoom, the display mode, plot heights
- `mcp-apps/src/chart/styles.css` — the header control, the zoom bar, the selection
- `README.md`, `mcp-apps/README.md` — what the view does

## Key Decisions

### 2026-12-14 — what a zoom is

- Decision: a drag of at least 6 px selects a range; the zoom shows the buckets inside it, on
  every chart of the view. It needs two buckets on some chart and must leave one out; otherwise
  nothing changes. "Reset zoom" (a button, so it is in the tab order) and a double-click on a
  plot show the whole range again; when the button had focus, focus goes to the first chart.
- Rationale: one zoom for the view matches the shared legend and the shared value axis width.
- The data table keeps every row. The tooltip, legend toggles, thresholds, partial marks and the
  arrow keys work on the zoomed plot; the arrow keys walk only the shown buckets, and a partial
  mark outside the range is not drawn in the margin.
- uPlot calls a scale's `range` function on every `setScale`, and the bar chart's adds half a
  bucket at each end, so the plots get the snapped range from the zoom state, never another
  plot's scale. `setData` resets the x scale, so a stacked chart puts its zoom back after a
  legend toggle.
- Ticks finer than a bucket are dropped unless they fall on a bucket's time, and labels take the
  bucket's precision: a zoom to three one-minute buckets read "17:01:00, 17:01:15, ..." before.
- Announced in the live region: "Zoomed to <range>, N of M buckets. The data table still has
  every bucket." and "Zoom reset: every bucket is shown." The range is to the second when the
  buckets are shorter than a minute or it does not start or end on one; the count is said when
  every chart shows as many buckets.
- Changed in review: the range is the first to the last bucket inside the drag over every chart,
  also one with a single bucket inside it (the first version left that bucket out). The tooltip
  and the arrow keys read only buckets the zoom shows: a chart the zoom shows nothing of reads
  nothing, says so under the plot, and announces it to the arrow keys, where the first version
  showed the nearest bucket off the plot or walked every bucket. A chart's accessible name, its
  partial-bucket note, and its crossed-bucket note now follow the zoom and the legend: the name
  gives the buckets and series shown and says the averages cover every bucket of the result.

### 2026-12-14 — full screen

- Decision: the control is in the header of a chart or scalar result. Its label says what it
  does ("Full screen", "Exit full screen"). In full screen a plot is 480 px tall (320 px each when
  a view stacks several), and back to 240 or 180 px inline. Heights change with `setSize`, not a
  redraw, so hover, focus, zoom and open sections stay.
- A host that does not list `fullscreen` gets no control. A host that answers a request with
  another mode, or rejects it, gets the control hidden and a line in the live region, so no
  control stays that does nothing. The refusal is kept for the life of the page: the first
  version showed the control again on the next host context change, which hosts send on every
  resize (found in review, fixed in a follow-up commit, and drawn: refused, then a context
  change, and the control stays hidden).
- Heights are fixed numbers, not derived from the iframe or the viewport: with `autoResize` the
  view reports its own height to the host, and a height read back from the container could feed
  that loop.
- Changed in review: the control checks that the host lists the mode it would ask for in both
  directions, so a host that offers only full screen gets no request to leave it. The view moved
  on every host context change to the SDK's merged `displayMode`, which the SDK does not update
  from a request's answer: a host that granted full screen in its answer and then sent a size
  change put the chart back inline. Only a change that names `displayMode` moves it now. A host
  that refuses to leave full screen is announced ("The host kept the chart in full screen.") and
  the control is hidden; a refused mode is never asked for again. A size change also no longer
  redraws the charts: the redraw check reads the merged styles, not the change's.

### 2026-12-14 — fonts

- Decision (review): the views do not apply the host's `styles.css.fonts`. The SDK's
  `applyHostFonts` injects it as a style element, and an `@import` or `@font-face` URL in it was
  fetched (drawn in Chromium). The host's `--font-sans` and `--font-mono` still name the family,
  with local fallbacks after them in `theme.css` and the views' styles.
- Found while fixing that, beyond the review: a host style variable such as
  `--color-background-primary` holding a `url()` was fetched too, through the `background`
  shorthand. The views now paint every variable with `background-color`, which takes no image
  (drawn in Chromium before and after, both views).

### 2026-12-14 — rebased onto the chart PR at `6d79092c`

- The chart PR gave a chart of one bucket an axis one bucket wide (`singleBucketRange`) as a
  constant range. uPlot calls a scale's range on every `setScale`, so a constant would undo a zoom.
  It became `timeAxisRange`, the x range of every chart: the zoom's range when zoomed, else the
  chart's first to last bucket, with half a bucket each side for a chart of one bucket or of bars.
  `zoomTo` needs two buckets inside the drag on some chart, so a zoom never spans one bucket; a
  chart with coarser buckets can show one bucket of a zoom, and it spans the zoom's range.
- Corrected after drawing it: the first version read the shown range from uPlot's `min` and
  `max`, but uPlot widens a lone time by 86,400 / 0.001 seconds (about 2.7 years) before it calls
  the range, so a one-bucket chart still had an axis years wide (drawn in headless Chromium).
  `timeAxisRange` now takes the panel's buckets and the zoom, never uPlot's arguments.
- The chart PR's font and style-variable fix is the same fix as this plan's: the chrome is in
  `src/shared/theme.css`, so the base's edits to `chart/styles.css` were taken there, and both
  views apply no host font CSS and paint host variables with `background-color`.

## Reference Links

- MCP Apps specification 2026-01-26, `specification/2026-01-26/apps.mdx`, "Display Modes", in
  modelcontextprotocol/ext-apps
- `@modelcontextprotocol/ext-apps` 2.1.0: `App.requestDisplayMode`, `McpUiHostContext`
  (`displayMode`, `availableDisplayModes`), and the SDK's merge of host context changes in
  `getHostContext`
- uPlot 1.6.32 `dist/uPlot.esm.js`: `setScales`, `setData`, `mouseUp`, `dblClick`

## Verification

- View tests: 83 pass; `zoomTo` and `bucketsWithin` have a test of their own.
- In the local host (`AppBridge` of ext-apps 2.1.0 in headless Chromium), with the result of two
  aggregations (two stacked plots), a stacked percent area chart, and a stacked bar chart:
  a drag zoomed both plots; ArrowRight then read the first shown bucket; Enter on "Reset zoom"
  reset and moved focus to the chart; a double-click reset; a 1 px drag did nothing; a legend
  toggle on a zoomed stacked area and on zoomed stacked bars kept the zoom. Full screen: offered
  and granted (plots 180 to 320 px), left by the host through a host context change (back to
  180 px), refused (control hidden, announced), not offered (no control). Light at 700 px and dark
  at 360 px. No page error and no network request.
- With Go 1.26.11, each passed: `check-fmt`, `lint`, `check-build`, `test-race`,
  `check-guardrails`, `check-protocol`, `check-conformance`, `check-apps`, `check-e2e-style`,
  `check-repo-docs`; `npx tsc --noEmit` and `npm test` in `mcp-apps/`. `check-deps` was not run:
  it fails on this machine from a modified shared module cache.
- Not verified: a production host (Claude, ChatGPT, VS Code), touch input, and a host that sends
  `containerDimensions` with a fixed height in full screen.

- Review round (2026-12-14), reported by GPT-6.3 Astra and fixed by Claude Opus 5.5 in Claude
  Code. Each finding was drawn first in the local host (`AppBridge` of ext-apps 2.1.0 in headless
  Chromium 145, fixture results only) against the page before the fix: the empty plot's tooltip
  and arrow key read 16:54 and 30 ns; notes and the accessible name kept ten buckets, the partial
  ends, and the crossed gap after a zoom and a legend change; a ten-second zoom read "16:53 –
  16:54"; a host that offered only full screen got an `inline` request; a size-only change after a
  granted request took the plots from 480 to 240 px; a refused exit said nothing; host font CSS
  was fetched. The decisions moved to the model, where tests cover them; undoing each fails its
  test. The same cases drawn after the fix show none of these.
- With Go 1.26.11, each passed before every review commit: `check-fmt`, `lint`, `check-build`,
  `test-race`, `check-guardrails`, `check-protocol`, `check-conformance`, `check-apps`,
  `check-e2e-style`, `check-repo-docs`, and in `mcp-apps/` `npm test` and `npx tsc --noEmit`.
  `check-deps` was not run: it fails on this machine from a modified shared module cache.

## Outcome

Done in SigNoz/signoz-mcp-server#512. No server change and no breaking change; SigNoz/agent-skills needs no companion
change. Made ready to merge on 2026-12-15 with no change to this part. `make check-fmt lint check-build test-race check-guardrails check-apps check-e2e-style check-repo-docs` pass locally with Go 1.26.11, the view suite has 118 tests, and CI passed all 14 checks, the e2e suite against a real SigNoz included. Not verified:
no production host has offered the full-screen display mode to the view; the control was drawn
in the local MCP Apps host only.
