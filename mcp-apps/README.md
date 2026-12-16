# MCP Apps views

Sources of the HTML views the SigNoz MCP server ships for [MCP Apps](https://modelcontextprotocol.io/extensions/apps/overview) hosts. `docs/architecture.md` ("MCP Apps views") says how the server links a view to a tool.

| View | Resource | Drawn for |
|---|---|---|
| Chart | `ui://signoz/chart-v1.html` | `signoz_render_chart`, `signoz_query_dashboard_panel` |
| Trace | `ui://signoz/trace-v1.html` | `signoz_render_trace` |

## Build

```sh
make apps                # rebuild internal/mcpapps/assets/ from these sources
make check-apps          # type-check, test, and fail if the committed build is stale
make check-apps-browser  # draw the committed pages in headless Chrome and check what they show
```

`build.mjs` bundles each view with esbuild into one HTML file with script and styles inlined. A view runs in a sandboxed iframe with no origin of its own and declares no origins in `_meta.ui.csp`, so it must not load anything from the network. That includes the font CSS a host can send (`styles.css.fonts`): a view does not apply it, and names the host's `--font-sans` family before local fallbacks instead. A host's style variables are painted with `background-color`, never the `background` shorthand, so a `url()` in one loads nothing. The output is deterministic: the same sources and lockfile give the same bytes on every platform.

The built file is committed because `go build` embeds it. After `make apps` changes it, three derived values in `internal/mcp-server/testdata/wire-catalog/` change with it: `size` in `resources-list.json`, and `serializedLength` and `sha256` in `resources-content-inventory.json`. Run `go test ./internal/mcp-server -run TestGuardrail_WireCatalogGoldens`; it names the stale line and the server's value. Edit only those values.

## Layout

- `src/chart/model.ts` turns the call's arguments and result into what the page draws: panels and series for a time series, sections of rows for a scalar result. For a `signoz_query_dashboard_panel` result it also reads the saved panel: its title, unit, stacking, legends, colors, and thresholds. A panel saves a series' color under the name the SigNoz UI shows for it, so `signozBaseLabel` and `signozSeriesLabel` follow `getLabelName` and `resolveSeriesLabelV5` of the SigNoz frontend; change them only with those. `plotPanel` decides what uPlot draws for a panel: each height in a stack, where a line breaks or is drawn across a gap, and each series' path, fill, and points. For a pie chart panel, `pieSlices` names and orders the slices as `preparePieData` of the SigNoz UI does, and `donut` decides what is drawn as `Pie` and `groupPieSlices` do: which slices fold into Other, the arcs' order and angles, their paths, the labels outside them, and each legend entry's share. For a list panel, `buildListView` lays out the rows as `prepareRawTable` and the list panel's columns do, and `listCellText` writes each cell. No DOM, so `node --test` runs it.
- `src/chart/format.ts` formats numbers, times, and values in the units a panel saves.
- `src/chart/main.ts` talks to the host through the `App` client of `@modelcontextprotocol/ext-apps`. It draws a time series with uPlot, as lines, areas, or bars, and a scalar result as plain HTML: headline numbers, bars, or a table. A drag across a time chart zooms every chart of the view; the model decides the range (`zoomTo`), which bucket the pointer or an arrow key reads (`cursorBucket`, `nextBucket`), and the accessible name and notes of what a chart shows after a zoom or a legend change (`chartLabel`, `partialNote`, `bridgeNote`). It declares the `inline` and `fullscreen` display modes, and shows a control to enter or leave full screen only when the host lists the mode it would ask for (`screenControl`). It moves between modes on the host's answer to a request and on a host context change that names a mode, never on one that does not.
- `src/shared/theme.css` holds what both views share: the host's style variables for surface, text, and type, with SigNoz fallbacks, the page chrome, and the eight series colors. The series colors are the views' own; their order keeps adjacent series apart for colorblind readers on both the light and the dark surface, so check a change with a palette validator. None is red, which SigNoz keeps for thresholds and errors. In `src/chart/styles.css`, the grid, the mark on a partial bucket, and the threshold line follow the SigNoz UI (`lib/uPlotV2` in the SigNoz frontend).
- `src/trace/model.ts` turns a `signoz_render_trace` result into the rows of a waterfall: the compact span list items of SigNoz's trace detail routes, drawn in SigNoz's tree order and at its levels, and with `spanId` the span's parents and the span itself. It decides each bar's place against the trace's bounds, for each span how many spans below it the result leaves out (`unloaded`, from `treeStats.subtreeSpanCount`), counted where they are cut off, the span the view opens on (`focus`) and what it gave up to fit (`focusCut`, `partCount`), why a span that names a parent is at the top level (`rootReason`: a parent SigNoz has no record of, a loop of parents, or not known from this result), the ruler's labels for the lane's width (`rulerMarks`: steps round on a clock, each label a whole number of one unit), the highlights above the tree (`highlights`, one per span with every reason SigNoz gives, and the tree row it selects), the 500 rows drawn at a time (`rowWindow`), what each key does (`keyAction`), what a row reads aloud, the details of a span and the call that reads what the result leaves out, and the notes for what is not loaded. `src/trace/main.ts` draws it as HTML; it reuses the chart view's `format.ts`, and declares only the `inline` display mode. The view calls no server tool, so it cannot load the spans the result leaves out; it says so and names the call that does.
- `src/chart/fixtures/` holds results captured from SigNoz through the query tools, with names replaced by synthetic ones. The `panel-*` files are `signoz_query_dashboard_panel` results for the dashboard in `internal/handler/tools/testdata/query_panel_dashboard.json`, with a synthetic SigNoz answer in the captured shape. `src/trace/fixtures.ts` builds synthetic `signoz_render_trace` results for the trace model's tests and the browser tests.
- `src/shared/fallbacks.ts` holds what both views do when a drawing cannot go ahead: how long a view waits for the result before it says it has not arrived (`RESULT_WAIT_MS`, 20 seconds; a result that comes later is drawn), and the last-resort message for an uncaught error. The model decides what a view says of entries it cannot read (`unreadNote`, `emptyMessage`) and of highlights a partial trace should hold and does not (`highlightsUnread`). A chart whose canvas this client does not give, or whose first paint fails, says so in its place, and the data table, the query, and the view's other charts stay; the legend and the zoom control follow only the charts drawn. A view announces a late result, or entries of the result it cannot read, once, in its one live region, and a redraw does not announce it again.
- `browser/` holds the browser tests, below. No view imports from it.

## Browser tests

`make check-apps-browser` (`npm run test:browser` here) loads the committed `internal/mcpapps/assets/*.html`, the bytes the binary embeds, into a sandboxed iframe in headless Chrome, as a host does: `browser/host.ts` is a host page built on the `AppBridge` of `@modelcontextprotocol/ext-apps`, and sends each page a call's arguments and result from the fixtures above. Each case runs in a 700 px frame in the light theme and a 360 px frame in the dark one, and checks what a reader sees:

- that content is drawn: a chart's plot area holds painted pixels and each series' color, bars and fills cover the plot, a number, a top list, a table, a donut, and a list panel show their values, and the waterfall's bars sit on the ruler at their spans' start and length, in tree order; a highlight chosen with the keyboard opens its details;
- the failure states: a failed call, an empty result, a result of another shape, and every fallback above, each with what the page says;
- that the page does not scroll sideways at 360 px, hits no error, makes no request and opens no WebSocket (each is refused, and fails the case), and asks the host for nothing, a display mode included, unless the case does so on purpose.

Counts and geometry are asserted, never a stored image: the cases do not depend on fonts or on Chrome's antialiasing. A case waits for what it checks, never for a fixed time, and for a final state, not the pending message; the late-result cases move Playwright's clock instead of waiting 20 seconds. A view that never completes the handshake fails its case after 10 seconds.

The tests drive Chrome with `playwright-core`, which downloads no browser. They use `CHROME_PATH`, else `CHROME_BIN`, else Chrome where it is usually installed (`/usr/bin/google-chrome` on Linux, `/Applications/Google Chrome.app` on macOS); without one they fail and say so. Any Chrome, Chromium, or chrome-headless-shell works. `MCP_APPS_PAGES` names another directory of built pages, such as an earlier build to compare against.

## Where the drawing differs from the SigNoz UI

- A stacked band is painted from the axis up, over the band under it, so its fill is the series color mixed with the surface at the saved opacity, and opaque. The SigNoz UI fills only between two bands, with the translucent color. The colors look alike on the surface, but the grid does not show through a stacked band here. A stacked gradient ends in the surface color, where the UI's ends transparent.
- A dashed line's dashes are 8 CSS pixels on every display. The SigNoz UI's are 10 canvas pixels, so they are half as long on a 2x display.
- A pie chart panel's donut: a slice the panel saves no color for takes the view's own series colors in the UI's order, the ninth and later share one gray, and Other is a neutral; the UI hashes each slice's name into its palette. A label that would overlap a larger slice's label is left out, and the radius leaves room for the labels' width as well as their height, so they stay inside a 360 px frame; the UI draws every label over 3% wherever it falls. The arcs have square corners and gaps of the same angle at both radii, where the UI rounds corners by 3 px. A slice names its value and share in its title, not a pinned tooltip, and a click on it does nothing; the UI opens a drilldown. When no value is above zero the view keeps the data table and says so, where the UI shows "No data".
- A list panel's duration reads as the whole duration in milliseconds. The UI's `getMs` keeps only the milliseconds part, so it reads a 1.5 s span as 500.00ms. The view draws one page of rows with no pager, no search over them, and no detail drawer, and an HTTP method or status reads as text, not a tag.
- A traces list panel's column saved under a name SigNoz has since renamed (`serviceName`, `durationNano`, `httpMethod`, `responseStatusCode`) shows the value of the current name, which the server fills in under the saved name. The UI reads only the saved name, which a raw row no longer has, so by its code it shows N/A.
- A list panel's column reads the record's own field before a map's child of the same name. The UI's `prepareRawTable` lets the child win, so by its code a span's `name` column reads the instrumentation scope's name when the record carries one.

## Changing a view

- A view draws only what the tool result holds. It does not call the server.
- Text from arguments and results goes into the page with `textContent`, never as markup.
- A host may cache a view by its URI for 24 hours, so a page a release shipped never changes under its URI. The first change to a page after a release that carried it raises its version (`chart-v2.html` after `chart-v1.html`): raise `ChartResourceURI` or `TraceResourceURI` in `internal/mcpapps/apps.go` in that change. Later changes before the next release keep that version, so a release raises a page's version once at most. A change to `src/shared/` or `src/chart/format.ts` changes both pages. While you develop, a host that drew an earlier build may keep its copy until its cache clears.
- When a view reads a new field of the result, add it to `tests/e2e/tests/test_render_chart.py`, to `test_query_dashboard_panel.py` for a field of a saved panel, or to `test_render_trace.py` for a field of a span. The view cannot report a field SigNoz renamed; those suites are what fail.

## Preview in a host

The [basic-host](https://github.com/modelcontextprotocol/ext-apps/tree/main/examples/basic-host) example of the `ext-apps` repository is a reference host.

1. Run the server over HTTP against a SigNoz instance: `TRANSPORT_MODE=http MCP_SERVER_PORT=8000 SIGNOZ_URL=... SIGNOZ_API_KEY=... go run ./cmd/server`.
2. basic-host connects from the browser, and the server refuses browser cross-origin requests. Put a local proxy in front of the server that adds CORS headers and drops the `Sec-Fetch-*` request headers, and give basic-host the proxy's URL in `SERVERS`.
3. Pick `signoz_render_chart`, `signoz_query_dashboard_panel`, or `signoz_render_trace`, enter its arguments as JSON, and call it.

Claude, ChatGPT, and VS Code connect from their own backends and need no proxy; [Testing MCP Apps](https://github.com/modelcontextprotocol/ext-apps/blob/main/docs/testing-mcp-apps.md) describes connecting them to a local server through a tunnel.
