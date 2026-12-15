# MCP Apps views

Sources of the HTML views the SigNoz MCP server ships for [MCP Apps](https://modelcontextprotocol.io/extensions/apps/overview) hosts. `docs/architecture.md` ("MCP Apps views") says how the server links a view to a tool.

| View | Resource | Drawn for |
|---|---|---|
| Chart | `ui://signoz/chart-v4.html` | `signoz_render_chart`, `signoz_render_panel` |

## Build

```sh
make apps        # rebuild internal/mcpapps/assets/ from these sources
make check-apps  # type-check, test, and fail if the committed build is stale
```

`build.mjs` bundles each view with esbuild into one HTML file with script and styles inlined. A view runs in a sandboxed iframe with no origin of its own and declares no origins in `_meta.ui.csp`, so it must not load anything from the network. That includes the font CSS a host can send (`styles.css.fonts`): the view does not apply it, and names the host's `--font-sans` family before local fallbacks instead. A host's style variables are painted with `background-color`, never the `background` shorthand, so a `url()` in one loads nothing. The output is deterministic: the same sources and lockfile give the same bytes on every platform.

The built file is committed because `go build` embeds it. After `make apps` changes it, three derived values in `internal/mcp-server/testdata/wire-catalog/` change with it: `size` in `resources-list.json`, and `serializedLength` and `sha256` in `resources-content-inventory.json`. Run `go test ./internal/mcp-server -run TestGuardrail_WireCatalogGoldens`; it names the stale line and the server's value. Edit only those values.

## Layout

- `src/chart/model.ts` turns the call's arguments and result into what the page draws: panels and series for a time series, sections of rows for a scalar result. For a `signoz_render_panel` result it also reads the saved panel: its title, unit, stacking, legends, colors, and thresholds. A panel saves a series' color under the name the SigNoz UI shows for it, so `signozBaseLabel` and `signozSeriesLabel` follow `getLabelName` and `resolveSeriesLabelV5` of the SigNoz frontend; change them only with those. No DOM, so `node --test` runs it.
- `src/chart/format.ts` formats numbers, times, and values in the units a panel saves.
- `src/chart/main.ts` talks to the host through the `App` client of `@modelcontextprotocol/ext-apps`. It draws a time series with uPlot, as lines, areas, or bars, and a scalar result as plain HTML: headline numbers, bars, or a table.
- `src/chart/styles.css` reads the host's style variables for surface, text, and type, with SigNoz fallbacks. The eight series colors are the view's own; their order keeps adjacent series apart for colorblind readers on both the light and the dark surface, so check a change with a palette validator. None is red, which SigNoz keeps for thresholds and errors. The grid, the mark on a partial bucket, and the threshold line follow the SigNoz UI (`lib/uPlotV2` in the SigNoz frontend).
- `src/chart/fixtures/` holds results captured from SigNoz through the query tools, with names replaced by synthetic ones. The `panel-*` files are `signoz_render_panel` results for the dashboard in `internal/handler/tools/testdata/render_panel_dashboard.json`, with a synthetic SigNoz answer in the captured shape.

## Changing a view

- A view draws only what the tool result holds. It does not call the server.
- Text from arguments and results goes into the page with `textContent`, never as markup.
- A host may cache a view by its URI. Every change to the page ships under the next version (`chart-v5.html` after `chart-v4.html`): raise `ChartResourceURI` in `internal/mcpapps/apps.go` in the same change.
- When the view reads a new field of the result, add it to `tests/e2e/tests/test_render_chart.py`, or to `test_render_panel.py` for a field of a saved panel. The view cannot report a field SigNoz renamed; those suites are what fail.

## Preview in a host

The [basic-host](https://github.com/modelcontextprotocol/ext-apps/tree/main/examples/basic-host) example of the `ext-apps` repository is a reference host.

1. Run the server over HTTP against a SigNoz instance: `TRANSPORT_MODE=http MCP_SERVER_PORT=8000 SIGNOZ_URL=... SIGNOZ_API_KEY=... go run ./cmd/server`.
2. basic-host connects from the browser, and the server refuses browser cross-origin requests. Put a local proxy in front of the server that adds CORS headers and drops the `Sec-Fetch-*` request headers, and give basic-host the proxy's URL in `SERVERS`.
3. Pick `signoz_render_chart` or `signoz_render_panel`, enter its arguments as JSON, and call it.

Claude, ChatGPT, and VS Code connect from their own backends and need no proxy; [Testing MCP Apps](https://github.com/modelcontextprotocol/ext-apps/blob/main/docs/testing-mcp-apps.md) describes connecting them to a local server through a tunnel.
