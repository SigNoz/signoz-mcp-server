// The fixtures are results captured from a live SigNoz through the query tools
// and then sanitized: structure and values are as returned, names are synthetic.
// Each holds the query tool, the arguments sent to it, the JSON of the first
// result block, and the text of the blocks after it.
//
// The panel-* fixtures are results of signoz_query_dashboard_panel for the dashboard in
// internal/handler/tools/testdata/query_panel_dashboard.json. The tool built
// each one; the SigNoz answer inside it is synthetic, in the captured shape.

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

import { DEFAULT_FILL_OPACITY, MAX_PANELS, MAX_ROWS, MAX_SERIES_PER_PANEL, bridgeNote, bucketsWithin, buildView, chartLabel, cursorBucket, donut, donutTotalSize, durationSeconds, emptyMessage, listCellText, listRowsNote, emptyNote, modeAfterChange, modeAnswered, nextBucket, notDrawnText, partialNote, plotPanel, ruleText, screenControl, shareText, timeAxisRange, unitForExpression, unreadNote, verdictText, zoomText, zoomTo } from "./model.ts";
import type { DonutArc, Paint, Panel, PieSlice, ToolInput, ToolResult, View } from "./model.ts";

interface Fixture {
	tool: string;
	arguments: Record<string, unknown>;
	isError: boolean;
	payload: unknown;
	notes: string[];
}

function load(name: string): { input: ToolInput; result: ToolResult } {
	const fixture = JSON.parse(readFileSync(new URL(`./fixtures/${name}.json`, import.meta.url), "utf8")) as Fixture;
	const first = typeof fixture.payload === "string" ? fixture.payload : JSON.stringify(fixture.payload);
	return {
		input: fixture.tool === "signoz_query_dashboard_panel" ? (fixture.arguments as ToolInput) : { queryTool: fixture.tool, queryArguments: fixture.arguments },
		result: {
			content: [first, ...fixture.notes].map((text) => ({ type: "text", text })),
			isError: fixture.isError,
		},
	};
}

function chart(view: View): Extract<View, { kind: "chart" }> {
	assert.equal(view.kind, "chart");
	return view as Extract<View, { kind: "chart" }>;
}

function scalar(view: View): Extract<View, { kind: "scalar" }> {
	assert.equal(view.kind, "scalar");
	return view as Extract<View, { kind: "scalar" }>;
}

function ascending(values: number[]): boolean {
	return values.every((value, index) => index === 0 || values[index - 1] < value);
}

test("an ungrouped metric is one panel with one series named after the metric", () => {
	const { input, result } = load("01-metrics-time-series-single");
	const view = chart(buildView(input, result));

	assert.equal(view.title, "signoz_calls_total");
	assert.equal(view.panels.length, 1);
	const [panel] = view.panels;
	assert.equal(panel.series.length, 1);
	assert.equal(panel.series[0].label, "signoz_calls_total");
	assert.deepEqual(panel.groupKeys, []);
	assert.equal(panel.stepSeconds, 60);
	assert.equal(panel.unit, "");
	assert.ok(ascending(panel.times));
	assert.equal(panel.series[0].values.length, panel.times.length);
});

test("a grouped metric draws one series per group, highest average first", () => {
	const { input, result } = load("02-metrics-time-series-grouped");
	const [panel] = chart(buildView(input, result)).panels;

	assert.deepEqual(panel.groupKeys, ["service.name"]);
	assert.equal(panel.series.length, 3);
	const means = panel.series.map((series) => series.mean);
	assert.deepEqual(means, [...means].sort((a, b) => b - a));
	for (const series of panel.series) {
		assert.match(series.label, /-svc$/);
	}
});

test("two aggregations become two panels that share series colors and durations read as time", () => {
	const { input, result } = load("05-traces-time-series-grouped-two-aggregations");
	const view = chart(buildView(input, result));

	assert.deepEqual(
		view.panels.map((panel) => panel.title),
		["count()", "p99(duration_nano)"],
	);
	assert.deepEqual(
		view.panels.map((panel) => panel.unit),
		["", "ns"],
	);
	const expressions = ["", " count() ", "p99(duration_nano)"];
	for (const aggregations of [expressions, JSON.stringify(expressions)]) {
		const normalized = chart(buildView({ ...input, queryArguments: { aggregations } }, result));
		assert.deepEqual(normalized.panels, view.panels);
	}
	// Each service is one entity: it keeps one color slot in both panels.
	assert.equal(view.colorOrder.length, 3);
	for (const panel of view.panels) {
		assert.deepEqual([...panel.series.map((series) => series.key)].sort(), [...view.colorOrder].sort());
	}
});

test("points that arrive newest first are drawn oldest first", () => {
	const { input, result } = load("06-logs-time-series-count");
	const [panel] = chart(buildView(input, result)).panels;

	assert.ok(ascending(panel.times));
	assert.equal(panel.series[0].label, "count()");
});

test("a bucket SigNoz marked partial stays marked at its place on the time axis", () => {
	const { input, result } = load("02-metrics-time-series-grouped");
	const [panel] = chart(buildView(input, result)).panels;

	// query_metrics flags the bucket that starts before the window.
	assert.equal(panel.partial[0], true);
	assert.equal(panel.partial.filter(Boolean).length, 1);
});

test("a formula call draws its inputs and the formula, each named from the request", () => {
	const { input, result } = load("09-builder-formula-time-series");
	const view = chart(buildView(input, result));

	// The result lists B, F1, A; the view orders them by query name.
	assert.deepEqual(
		view.panels.map((panel) => `${panel.id} ${panel.title}`),
		["A:0 countIf(has_error = true)", "B:0 count()", "F1:0 A / B"],
	);
	for (const panel of view.panels) {
		assert.ok(ascending(panel.times));
	}
});

test("a metric named F is an input when the server assigns the formula to B", () => {
	const results = [["A", 1], ["F", 4], ["B", 0.25]].map(([queryName, value]) => ({
		queryName,
		aggregations: [{ index: 0, series: [{ values: [{ timestamp: 1000, value }] }] }],
	}));
	const result = { structuredContent: { data: { type: "time_series", data: { results } } } };
	const inputs = [{ name: "F", metricName: "requests" }];
	for (const formulaQueries of [inputs, JSON.stringify(inputs)]) {
		const queryArguments = { metricName: "errors", formula: "A / F", formulaQueries };
		const { panels } = chart(buildView({ queryTool: "signoz_query_metrics", queryArguments }, result));
		assert.deepEqual(panels.map((panel) => [panel.title, panel.series[0].values[0]]), [
			["A · errors", 1], ["A / F", 0.25], ["F · requests", 4],
		]);
	}
});

test("the caller's title wins over the derived one", () => {
	const { input, result } = load("01-metrics-time-series-single");
	const view = buildView({ ...input, title: "  Checkout calls  " }, result);

	assert.equal(view.title, "Checkout calls");
});

test("a query that matched nothing is an empty view that keeps the SigNoz warning", () => {
	const { input, result } = load("07-empty-logs-time-series-warning");
	const view = buildView(input, result);

	assert.equal(view.kind, "empty");
	assert.ok(view.kind === "empty" && view.warnings.some((warning) => warning.includes("not found in metadata")));

	for (const name of ["07-empty-traces-time-series", "07-empty-metrics-time-series"]) {
		const empty = load(name);
		assert.equal(buildView(empty.input, empty.result).kind, "empty", name);
	}
});

test("the blocks after the result are kept as notes", () => {
	const { input, result } = load("10-metrics-time-series-with-note");
	const view = chart(buildView(input, result));

	assert.ok(view.notes.some((note) => note.startsWith("note: signoz_calls_total counts every span")));
	assert.ok(view.notes.some((note) => note.startsWith("[Decisions applied]")));
});

test("a failed call shows the error text instead of a chart", () => {
	const { input, result } = load("08-error-traces-bogus-request-type");
	const view = buildView(input, result);

	assert.equal(view.kind, "error");
	assert.ok(view.kind === "error" && view.message.includes('"requestType" "bogus" is invalid'));
});

test("one ungrouped value is a headline number over the window the tool queried", () => {
	const { input, result } = load("11-logs-scalar-single");
	const view = scalar(buildView(input, result));

	assert.equal(view.title, "count()");
	assert.deepEqual(view.window, { startMs: 1796678976457, endMs: 1796679876457 });
	assert.equal(view.sections.length, 1);
	const [section] = view.sections;
	assert.equal(section.form, "stat");
	assert.deepEqual(section.columns, [{ label: "count()", role: "value", unit: "", decimals: null }]);
	assert.deepEqual(section.rows, [[58195253]]);
});

test("one value per group is a bar per row, in the order SigNoz returned the rows", () => {
	const traces = load("04-traces-scalar-grouped");
	const [byService] = scalar(buildView(traces.input, traces.result)).sections;

	assert.equal(byService.form, "bars");
	assert.equal(byService.title, "count() by service.name");
	assert.deepEqual(
		byService.columns.map((column) => `${column.role} ${column.label}`),
		["group service.name", "value count()"],
	);
	assert.deepEqual(
		byService.rows.map((row) => row[0]),
		["checkout-svc", "cart-svc", "payment-svc"],
	);
	assert.ok(byService.rows.every((row) => typeof row[1] === "number"));

	const metrics = load("03-metrics-scalar-grouped");
	const [byMetric] = scalar(buildView(metrics.input, metrics.result)).sections;
	assert.equal(byMetric.form, "bars");
	assert.equal(byMetric.title, "signoz_calls_total by service.name");
});

test("a scalar formula call is one section per query, named from the request", () => {
	const { input, result } = load("09-builder-formula-scalar");
	const view = scalar(buildView(input, result));

	assert.deepEqual(
		view.sections.map((section) => `${section.id} ${section.form} ${section.title}`),
		["A bars countIf(has_error = true) by service.name", "B bars count() by service.name", "F1 bars A / B by service.name"],
	);
	// The builder request carries its own bounds, and its result has no window note.
	assert.deepEqual(view.window, { startMs: 1796575980000, endMs: 1796576880000 });
});

test("the scalar ratio is attached to the formula and not its input F", () => {
	const queryArguments = { metricName: "errors", formula: "A / F", formulaQueries: [{ name: "F", metricName: "requests" }] };
	const results = [["B", 0.25], ["F", 4]].map(([queryName, value]) => ({
		queryName, columns: [{ queryName, columnType: "aggregation", name: "__result" }], data: [[value]],
	}));
	const result = { structuredContent: { data: { type: "scalar", data: { results } } } };
	const view = scalar(buildView({ queryTool: "signoz_query_metrics", queryArguments }, result));
	assert.deepEqual(view.sections.map((s) => [s.title, s.rows[0][0]]), [["A / F", 0.25], ["F · requests", 4]]);
});

test("queries SigNoz merged into one table keep a column per aggregation and a gap where a query has no row", () => {
	const { input, result } = load("12-builder-scalar-merged-table");
	const [table] = scalar(buildView(input, result)).sections;

	assert.equal(table.form, "table");
	assert.deepEqual(
		table.columns.map((column) => `${column.label} [${column.unit}]`),
		["service.name []", "count() (A) []", "p99(duration_nano) [ns]", "count() (B) []"],
	);
	// SigNoz writes "n/a" where a query returned no row for the group.
	assert.deepEqual(table.rows[0], ["checkout-svc", 47344161, 184812046.14, null]);
	assert.deepEqual(table.rows[4], ["billing-svc", null, null, 2048]);
	assert.equal(table.totalRows, 7);
});

// SigNoz results in the shapes the fixtures do not cover, built by hand.
function scalarResult(columns: [name: string, type: "group" | "aggregation", index?: number][], rows: unknown[][]): ToolResult {
	const payload = {
		status: "success",
		data: {
			type: "scalar",
			data: {
				results: [
					{
						queryName: "A",
						columns: columns.map(([name, columnType, aggregationIndex = 0]) => ({ name, queryName: "A", aggregationIndex, columnType })),
						data: rows,
					},
				],
			},
		},
	};
	return { content: [{ type: "text", text: JSON.stringify(payload) }] };
}

test("a scalar query that matched nothing is an empty view, with or without its columns", () => {
	for (const name of ["07-empty-traces-scalar", "07-empty-metrics-scalar"]) {
		const { input, result } = load(name);
		assert.equal(buildView(input, result).kind, "empty", name);
	}
	// A grouped traces query that matches nothing still names its columns.
	const named = scalarResult([["service.name", "group"], ["__result_0", "aggregation"]], []);
	assert.equal(buildView({ queryTool: "signoz_aggregate_traces", queryArguments: { aggregations: "count()" } }, named).kind, "empty");
});


test("a few ungrouped values are headline numbers, each named after its aggregation", () => {
	const input: ToolInput = { queryTool: "signoz_aggregate_traces", queryArguments: { aggregations: JSON.stringify(["", "count()", "p99(duration_nano)"]), timeRange: "6h" } };
	const view = scalar(buildView(input, scalarResult([["__result_0", "aggregation", 0], ["__result_1", "aggregation", 1]], [[1200, 6.3e9]])));

	const [section] = view.sections;
	assert.equal(section.form, "stat");
	assert.deepEqual(
		section.columns.map((column) => `${column.label} [${column.unit}]`),
		["count() []", "p99(duration_nano) [ns]"],
	);
	// No tool note and no bounds in the arguments: the window is the range the caller asked for.
	assert.deepEqual(view.window, { last: "6h" });
});

test("grouped rows with a negative value go to the table, because bars grow from zero", () => {
	const input: ToolInput = { queryTool: "signoz_aggregate_logs", queryArguments: { aggregations: "count()" } };
	const columns: Parameters<typeof scalarResult>[0] = [["service.name", "group"], ["__result_0", "aggregation"]];

	assert.equal(scalar(buildView(input, scalarResult(columns, [["a", 5], ["b", -2]]))).sections[0].form, "table");
	assert.equal(scalar(buildView(input, scalarResult(columns, [["a", 5], ["b", 0]]))).sections[0].form, "bars");
});

test("a SQL alias names its column, and a group with no value is labeled as empty", () => {
	const input: ToolInput = { queryTool: "signoz_execute_builder_query", queryArguments: { query: { compositeQuery: { queries: [{ type: "clickhouse_sql", spec: { name: "A", query: "SELECT ..." } }] } } } };
	const view = scalar(buildView(input, scalarResult([["region", "group"], ["requests", "aggregation"]], [[null, 7], ["", 3]])));

	const [section] = view.sections;
	assert.deepEqual(
		section.columns.map((column) => column.label),
		["region", "requests"],
	);
	assert.deepEqual(section.rows, [["(empty)", 7], ["(empty)", 3]]);
});

test("a section keeps its first rows and reports how many the query returned", () => {
	const rows = Array.from({ length: MAX_ROWS + 50 }, (_, index) => [`service-${index}`, index]);
	const view = scalar(buildView({ queryTool: "signoz_aggregate_logs", queryArguments: { aggregations: "count()" } }, scalarResult([["service.name", "group"], ["__result_0", "aggregation"]], rows)));

	const [section] = view.sections;
	assert.equal(section.rows.length, MAX_ROWS);
	assert.equal(section.totalRows, MAX_ROWS + 50);
	assert.equal(section.rows[0][0], "service-0");
});

test("a result type the view does not draw says which it is", () => {
	const view = buildView({}, { content: [{ type: "text", text: JSON.stringify({ status: "success", data: { type: "raw", data: { results: [] } } }) }] });

	assert.equal(view.kind, "unsupported");
	assert.ok(view.kind === "unsupported" && view.message.includes("raw"));
});

test("a result that is not the query envelope does not throw", () => {
	for (const content of [undefined, [], [{ type: "text", text: "not json" }], [{ type: "text", text: "[1,2]" }], [{ type: "image" }]]) {
		assert.equal(buildView(undefined, { content }).kind, "unsupported");
	}
});

test("series and rows this view cannot read are counted and said to be unreadable, never no data", () => {
	const empty = (view: View): Extract<View, { kind: "empty" }> => {
		assert.equal(view.kind, "empty");
		return view as Extract<View, { kind: "empty" }>;
	};
	// A query that matched nothing: SigNoz's empty shapes.
	for (const name of ["07-empty-metrics-time-series", "07-empty-metrics-scalar", "07-empty-traces-scalar"]) {
		const { input, result } = load(name);
		assert.equal(emptyMessage(empty(buildView(input, result))), "The query returned no data for this window.", name);
	}
	const series = (values: unknown) => JSON.stringify({ data: { type: "time_series", data: { results: [{ queryName: "A", aggregations: [{ index: 0, series: [{ labels: [], values }] }] }] } } });
	for (const values of [[], null]) {
		assert.equal(empty(buildView({}, { content: [{ type: "text", text: series(values) }] })).unread, null, JSON.stringify(values));
	}

	// Every series with its values under another name, or with no point that has a time.
	const { input, result } = load("02-metrics-time-series-grouped");
	const renamed = (count: number): ToolResult => {
		const payload = JSON.parse((result.content as { text: string }[])[0].text);
		payload.data.data.results[0].aggregations[0].series.slice(0, count).forEach((entry: Record<string, unknown>) => {
			entry.samples = entry.values;
			delete entry.values;
		});
		return { ...result, content: [{ type: "text", text: JSON.stringify(payload) }] };
	};
	const none = empty(buildView(input, renamed(3)));
	assert.equal(emptyMessage(none), "SigNoz returned 3 series that are not in a shape this view can read, so nothing is drawn. The tool result still has their data.");
	assert.equal(empty(buildView({}, { content: [{ type: "text", text: series([{ value: 1 }]) }] })).unread?.count, 1);
	// Some: the others are drawn, and the note says how many are not.
	const some = chart(buildView(input, renamed(1)));
	assert.deepEqual(
		some.panels[0].series.map((entry) => entry.label),
		["cart-svc", "payment-svc"],
	);
	assert.equal(unreadNote(some.unread as NonNullable<typeof some.unread>), "1 series of the result is not in a shape this view can read, so it is not drawn. The tool result still has its data.");
	// The same for a saved panel's chart.
	const saved = empty(
		withPanel("13-panel-time-series-grouped", (payload) => {
			for (const entry of payload.result.data.data.results[0].aggregations[0].series as Record<string, unknown>[]) {
				entry.samples = entry.values;
				delete entry.values;
			}
		}),
	);
	assert.deepEqual(saved.unread, { count: 3, of: "series" });

	// A scalar row that is not a row, and rows under no columns.
	const columns: Parameters<typeof scalarResult>[0] = [["service.name", "group"], ["__result_0", "aggregation"]];
	const call: ToolInput = { queryTool: "signoz_aggregate_logs", queryArguments: { aggregations: "count()" } };
	const oneRow = scalar(buildView(call, scalarResult(columns, [["a", 5], { "service.name": "b", value: 2 } as unknown as unknown[], ["c", 1]])));
	assert.deepEqual(
		oneRow.sections[0].rows.map((row) => row[0]),
		["a", "c"],
	);
	assert.equal(unreadNote(oneRow.unread as NonNullable<typeof oneRow.unread>), "1 row of the result is not in a shape this view can read, so it is not shown. The tool result still has its data.");
	assert.equal(emptyMessage(empty(buildView(call, scalarResult([], [["a", 5], ["b", 2]])))), "SigNoz returned 2 rows that are not in a shape this view can read, so nothing is drawn. The tool result still has their data.");
	// A pie chart panel and a number panel read the same rows.
	const pie = withPanel("18-panel-top-list", (payload) => {
		payload.panel.kind = "signoz/PieChartPanel";
		(payload.result.data.data.results[0] as unknown as { data: unknown[] }).data[2] = "payment-svc";
	});
	assert.deepEqual(scalar(pie).unread, { count: 1, of: "rows" });

	// A list row that is not a record.
	assert.deepEqual(list(buildView({}, listResult("logs", ["body"], [{ data: { body: "a" } }, "b"]))).unread, { count: 1, of: "rows" });
	assert.deepEqual(empty(buildView({}, listResult("logs", ["body"], ["a", 2]))).unread, { count: 2, of: "rows" });
});

test("malformed points and labels are skipped, not drawn as zero", () => {
	const envelope = {
		data: {
			type: "time_series",
			data: {
				results: [
					{
						queryName: "A",
						aggregations: [
							{
								index: 0,
								series: [
									{
										labels: [{ key: { name: "host" }, value: "" }, "junk"],
										values: [{ timestamp: 2000, value: "NaN" }, { timestamp: 1000, value: "7.5" }, { value: 3 }, null, { timestamp: 3000, value: null }],
									},
								],
							},
						],
					},
				],
			},
		},
	};
	const [panel] = chart(buildView({}, { content: [{ type: "text", text: JSON.stringify(envelope) }] })).panels;

	assert.deepEqual(panel.times, [1, 2, 3]);
	assert.deepEqual(panel.series[0].values, [7.5, null, null]);
	assert.equal(panel.series[0].label, "(empty)");
});

function sparse(timestamps: number[], stepSeconds?: number): string {
	return JSON.stringify({
		data: {
			type: "time_series",
			meta: stepSeconds === undefined ? {} : { stepIntervals: { A: stepSeconds } },
			data: {
				results: [
					{
						queryName: "A",
						aggregations: [{ index: 0, series: [{ values: timestamps.map((timestamp) => ({ timestamp, value: 1 })) }] }],
					},
				],
			},
		},
	});
}

test("a bucket SigNoz left out is a gap, not a line drawn across it", () => {
	// Errors in three scattered one-minute buckets.
	const text = sparse([60_000, 300_000, 360_000], 60);
	const [panel] = chart(buildView({}, { content: [{ type: "text", text }] })).panels;

	assert.deepEqual(panel.times, [60, 120, 180, 240, 300, 360]);
	assert.deepEqual(panel.series[0].values, [1, null, null, null, 1, 1]);
	// signoz_render_chart keeps straight lines that break at a gap; the first value has no line, so it is a dot.
	assert.equal(panel.line, null);
	const [drawn] = plotPanel(panel).series;
	assert.deepEqual(drawn.values, [1, null, null, null, 1, 1]);
	assert.deepEqual(drawn.isolated, [0]);
	assert.deepEqual([drawn.path, drawn.fill, drawn.dashed, drawn.points], ["linear", { kind: "none" }, false, false]);
	assert.equal(bridgeNote(panel), null);
});

test("without a reported bucket width the smallest spacing sets the grid", () => {
	const text = sparse([0, 30_000, 120_000]);
	const [panel] = chart(buildView({}, { content: [{ type: "text", text }] })).panels;

	assert.deepEqual(panel.times, [0, 30, 60, 90, 120]);
});

test("timestamps that are off the reported grid are drawn as returned", () => {
	const text = sparse([0, 61_000, 180_000], 60);
	const [panel] = chart(buildView({}, { content: [{ type: "text", text }] })).panels;

	assert.deepEqual(panel.times, [0, 61, 180]);
});

test("a panel keeps its highest series and reports how many the query returned", () => {
	const series = Array.from({ length: MAX_SERIES_PER_PANEL + 25 }, (_, index) => ({
		labels: [{ key: { name: "pod" }, value: `pod-${index}` }],
		values: [{ timestamp: 1000, value: index, partial: index === 0 }],
	}));
	const results = Array.from({ length: MAX_PANELS + 2 }, (_, index) => ({
		queryName: `Q${index}`,
		aggregations: [{ index: 0, series }],
	}));
	results.reverse();
	const text = JSON.stringify({ data: { type: "time_series", data: { results } } });
	const view = chart(buildView({}, { content: [{ type: "text", text }] }));

	assert.equal(view.panels.length, MAX_PANELS);
	assert.equal(view.omittedPanels, 2);
	const [panel] = view.panels;
	assert.equal(panel.title, "Q0");
	assert.deepEqual(panel.partial, [false]);
	assert.equal(panel.series.length, MAX_SERIES_PER_PANEL);
	assert.equal(panel.totalSeries, MAX_SERIES_PER_PANEL + 25);
	assert.equal(panel.series[0].label, `pod-${MAX_SERIES_PER_PANEL + 24}`);
});

test("a chart that could not be drawn says where its values are, as many as the data table shows", () => {
	const { input, result } = load("02-metrics-time-series-grouped");
	assert.equal(notDrawnText(chart(buildView(input, result)).panels[0]), "This chart could not be drawn in this client. Its values are in the data table below.");
	const series = Array.from({ length: 30 }, (_, index) => ({ labels: [{ key: { name: "pod" }, value: `pod-${index}` }], values: [{ timestamp: 1000, value: index }] }));
	const text = JSON.stringify({ data: { type: "time_series", data: { results: [{ queryName: "A", aggregations: [{ index: 0, series }] }] } } });
	const [wide] = chart(buildView({}, { content: [{ type: "text", text }] })).panels;
	assert.equal(notDrawnText(wide), "This chart could not be drawn in this client. The data table below shows 12 of its 30 series. The tool result has them all.");
});

test("only a value aggregate over duration_nano reads as a duration", () => {
	for (const expression of ["p99(duration_nano)", "avg(duration_nano)", " P50( duration_nano ) ", "sum(duration_nano)"]) {
		assert.equal(unitForExpression(expression), "ns", expression);
	}
	for (const expression of ["count()", "count(duration_nano)", "rate(duration_nano)", "p99(http.server.duration)", "A / B", ""]) {
		assert.equal(unitForExpression(expression), "", expression);
	}
});

// signoz_query_dashboard_panel: the saved panel decides the title, the unit, and the marks.

test("a saved time series panel is one chart under the panel's title and the dashboard's name", () => {
	const { input, result } = load("13-panel-time-series-grouped");
	const view = chart(buildView(input, result));

	assert.equal(view.title, "Request rate");
	assert.equal(view.context, "Checkout overview");
	assert.equal(view.panels.length, 1);
	const [panel] = view.panels;
	assert.equal(panel.mark, "line");
	assert.equal(panel.stack, "none");
	// The panel saves its unit and decimal places; the expression implies neither.
	assert.equal(panel.unit, "reqps");
	assert.equal(panel.decimals, 1);
	assert.deepEqual(panel.groupKeys, ["service.name"]);
	assert.deepEqual(
		panel.series.map((series) => series.label),
		["checkout-svc", "cart-svc", "payment-svc"],
	);
	// The disclosure shows the request that ran, which the call's arguments do not hold.
	assert.ok(view.details.some((line) => line.includes('"requestType": "time_series"')));
	assert.ok(view.details.some((line) => line.includes("Request rate (TimeSeriesPanel)")));
});

test("the queries of a saved panel share one chart, each series named by its legend", () => {
	const { input, result } = load("14-panel-time-series-three-queries");
	const view = chart(buildView(input, result));

	assert.equal(view.panels.length, 1);
	const [panel] = view.panels;
	assert.deepEqual(
		panel.series.map((series) => series.label).sort(),
		["p50", "p90", "p99"],
	);
	assert.equal(panel.unit, "ns");
	assert.equal(new Set(view.colorOrder).size, 3);

	const plain = withPanel("14-panel-time-series-three-queries", (payload) => (payload.panel.options.formatting = { unit: "" }));
	assert.equal(chart(plain).panels[0].unit, "");
	const inferred = withPanel("14-panel-time-series-three-queries", (payload) => (payload.panel.options.formatting = {}));
	assert.equal(chart(inferred).panels[0].unit, "ns");
});

test("a stacked bar chart panel is bars that stack", () => {
	const { input, result } = load("15-panel-bar-chart-stacked");
	const [panel] = chart(buildView(input, result)).panels;

	assert.equal(panel.mark, "bars");
	assert.equal(panel.stack, "normal");
	assert.equal(panel.series.length, 3);
	assert.deepEqual(panel.remarks, []);
});

test("an area chart panel keeps its saved stacking", () => {
	const { input, result } = load("16-panel-area-chart-percent");
	const [panel] = chart(buildView(input, result)).panels;

	assert.equal(panel.mark, "area");
	assert.equal(panel.stack, "percent");

	const filtered = withPanel("16-panel-area-chart-percent", (payload) => {
		payload.result.data.data.results[0].aggregations[0].series.length = 1;
	});
	assert.equal(chart(filtered).panels[0].stack, "percent");
});

test("a capped percent chart keeps every series in the bucket total", () => {
	const { input, result } = load("16-panel-area-chart-percent");
	const payload = JSON.parse((result.content as { text: string }[])[0].text);
	const count = MAX_SERIES_PER_PANEL * 2;
	const aggregation = payload.result.data.data.results[0].aggregations[0];
	aggregation.series = Array.from({ length: count }, (_, index) => ({
		labels: [{ key: { name: "service.name" }, value: `service-${index}` }],
		values: [{ timestamp: 0, value: 1 }],
	}));
	// Only the lowest-ranked series has a reading after the gap.
	aggregation.series.at(-1).values.push({ timestamp: 120_000, value: 0, partial: true });

	const [panel] = chart(buildView(input, { structuredContent: payload })).panels;
	const total = panel.series.reduce((sum, series) => sum + (series.values[0] ?? 0), 0);
	assert.equal(total, count);
	assert.equal(panel.series.length, MAX_SERIES_PER_PANEL);
	assert.deepEqual(panel.series.at(-1)?.values, [count - MAX_SERIES_PER_PANEL + 1, null, 0]);
	assert.deepEqual(panel.partial, [false, false, true]);
});

// A panel result with its options changed, for the saved settings the fixtures do not cover.
function withPanel(name: string, change: (payload: { panel: { kind: string; title: string; options: Record<string, unknown> }; result: { data: { data: { results: { aggregations: { series: { values: { value: number }[] }[] }[] }[] } } } }) => void): View {
	const { input, result } = load(name);
	const payload = JSON.parse((result.content as { text: string }[])[0].text);
	change(payload);
	return buildView(input, { ...result, content: [{ type: "text", text: JSON.stringify(payload) }] });
}

test("an unstacked bar chart panel with several series is drawn as lines and says so", () => {
	const view = chart(withPanel("15-panel-bar-chart-stacked", (payload) => (payload.panel.options.visualization = { stackedBarChart: false })));
	const [panel] = view.panels;

	assert.equal(panel.mark, "line");
	assert.equal(panel.stack, "none");
	assert.match(panel.drawingRemarks[0], /not stacked, so its 3 series are drawn as lines/);
});

test("a stack with a value below zero is drawn unstacked and says so", () => {
	const view = chart(withPanel("16-panel-area-chart-percent", (payload) => (payload.result.data.data.results[0].aggregations[0].series[0].values[0].value = -5)));
	const [panel] = view.panels;

	assert.equal(panel.stack, "none");
	assert.match(panel.drawingRemarks[0], /below zero/);
});

const MINUTE_ONE = 1796575980000;
const TIME_SERIES_PANEL = "signoz/TimeSeriesPanel";
const AREA_PANEL = "signoz/AreaChartPanel";

/**
 * Fixture 13 as a panel of the given kind, chartAppearance, and stacking, with
 * one series per entry of series: [seconds after the first bucket, value]
 * pairs. step null drops the bucket width SigNoz reported.
 */
function savedPanel(saved: { kind?: string; appearance?: Record<string, unknown>; stack?: string; step?: number | null }, series: [number, number][][]): Panel {
	const view = withPanel("13-panel-time-series-grouped", (payload) => {
		payload.panel.kind = saved.kind ?? TIME_SERIES_PANEL;
		payload.panel.options.thresholds = [];
		if (saved.appearance) {
			payload.panel.options.chartAppearance = saved.appearance;
		}
		if (saved.stack) {
			payload.panel.options.visualization = { stack: saved.stack };
		}
		if (saved.step !== undefined) {
			(payload.result.data as unknown as { meta: Record<string, unknown> }).meta.stepIntervals = saved.step === null ? {} : { A: saved.step };
		}
		(payload.result.data.data.results[0].aggregations[0] as { series: unknown[] }).series = series.map((points, index) => ({
			labels: [{ key: { name: "service.name" }, value: `svc-${index}` }],
			values: points.map(([seconds, value]) => ({ timestamp: MINUTE_ONE + seconds * 1000, value })),
		}));
	});
	return chart(view).panels[0];
}

/** A saved panel with one series per entry of buckets: a value at each listed one-minute bucket. */
function savedLines(appearance: Record<string, unknown> | undefined, buckets: number[][], kind = TIME_SERIES_PANEL): Panel {
	return savedPanel({ kind, appearance }, buckets.map((at, index) => at.map((bucket): [number, number] => [bucket * 60, 10 - index])));
}

test("a saved panel that saves no line options is drawn with the SigNoz UI's, across missing values that stay empty", () => {
	const panel = savedLines(undefined, [[0, 1, 3, 4]]);

	assert.deepEqual(panel.line, { interpolation: "spline", dashed: false, points: false, fill: "none", opacity: DEFAULT_FILL_OPACITY, spans: "all" });
	// The line crosses bucket 2, and the value there is still missing for the tooltip, the table, and the average.
	assert.deepEqual(panel.series[0].values, [10, 10, null, 10, 10]);
	assert.equal(panel.series[0].mean, 10);
	const [drawn] = plotPanel(panel).series;
	assert.deepEqual(drawn.values, [10, 10, undefined, 10, 10]);
	assert.deepEqual(drawn.crossed, [2]);
	assert.deepEqual(drawn.isolated, []);
	assert.deepEqual([drawn.path, drawn.fill, drawn.dashed, drawn.points], ["spline", { kind: "none" }, false, false]);
	assert.equal(bridgeNote(panel), "As the panel is saved, lines are drawn across a bucket with no value. The tooltip and the data table leave it empty.");

	// An area chart panel is filled when it saves nothing.
	assert.deepEqual(plotPanel(savedLines(undefined, [[0, 1]], AREA_PANEL)).series[0].fill, { kind: "solid", opacity: DEFAULT_FILL_OPACITY, opaque: false });
	// A bar chart panel has no line options, also when its series are drawn as lines: straight, and broken at a missing value.
	const bars = savedLines(undefined, [[0, 2], [1]], "signoz/BarChartPanel");
	assert.equal(bars.line, null);
	assert.deepEqual(
		plotPanel(bars).series.map((series) => [series.path, series.values]),
		[
			["linear", [10, null, 10]],
			["linear", [null, 9, null]],
		],
	);
});

test("a saved panel's line options are read as the panel saves them", () => {
	const time = savedLines({ lineInterpolation: "step_after", lineStyle: "dashed", showPoints: true, fillMode: "gradient", fillOpacity: 0.3 }, [[0, 1]]);
	// A time series panel saves no fill opacity, so a stray one is not read.
	assert.deepEqual(time.line, { interpolation: "step_after", dashed: true, points: true, fill: "gradient", opacity: DEFAULT_FILL_OPACITY, spans: "all" });
	const [stepped] = plotPanel(time).series;
	assert.deepEqual([stepped.path, stepped.dashed, stepped.points, stepped.fill], ["step_after", true, true, { kind: "gradient", opacity: DEFAULT_FILL_OPACITY, opaque: false }]);

	const area = savedLines({ lineInterpolation: "linear", fillMode: "none", fillOpacity: 0.3 }, [[0, 1]], AREA_PANEL);
	assert.deepEqual(area.line, { interpolation: "linear", dashed: false, points: false, fill: "solid", opacity: 0.3, spans: "all" });
	assert.deepEqual([plotPanel(area).series[0].path, plotPanel(area).series[0].fill], ["linear", { kind: "solid", opacity: 0.3, opaque: false }]);
	assert.equal(savedLines({ fillOpacity: 7 }, [[0, 1]], AREA_PANEL).line?.opacity, 1);
	// A stacked band is painted over the one under it, so its fill is opaque.
	const stacked = savedPanel({ kind: AREA_PANEL, stack: "normal", appearance: { fillMode: "gradient" } }, [[[0, 2], [60, 2]], [[0, 1], [60, 1]]]);
	assert.deepEqual(plotPanel(stacked).series.map((series) => series.fill), [
		{ kind: "gradient", opacity: DEFAULT_FILL_OPACITY, opaque: true },
		{ kind: "gradient", opacity: DEFAULT_FILL_OPACITY, opaque: true },
	]);

	// A value the SigNoz UI does not know draws as its default.
	const unknown = savedLines({ lineInterpolation: "cubic", lineStyle: "dotted", fillMode: "hatched" }, [[0, 1]]);
	assert.deepEqual(unknown.line, { interpolation: "spline", dashed: false, points: false, fill: "none", opacity: DEFAULT_FILL_OPACITY, spans: "all" });
});

test("a stacked series adds nothing where it has no value or is hidden, and is drawn across only the buckets no series has", () => {
	// One-minute buckets. Series 0 has no value in bucket 2, which series 1 has; neither has bucket 4.
	const series: [number, number][][] = [
		[[0, 90], [60, 90], [180, 90], [300, 90]],
		[[0, 10], [60, 10], [120, 10], [180, 10], [300, 10]],
	];
	const shares = savedPanel({ kind: AREA_PANEL, stack: "percent" }, series);
	assert.equal(shares.stack, "percent");
	// The tooltip, the data table, and the averages still read series 0 as missing there.
	assert.deepEqual(shares.series[0].values, [90, 90, null, 90, null, 90]);

	// Series 0 has the higher average, so it is the bottom band. As the SigNoz UI stacks it
	// (stackSeries), it is 0 in bucket 2 and series 1 fills the bucket.
	const [top, bottom] = plotPanel(shares).series;
	assert.deepEqual([top.index, bottom.index], [1, 0]);
	assert.deepEqual(bottom.values, [90, 90, 0, 90, undefined, 90]);
	assert.deepEqual(top.values, [100, 100, 100, 100, undefined, 100]);
	assert.deepEqual(bottom.crossed, [4]);
	assert.equal(bridgeNote(shares), "As the panel is saved, lines are drawn across a bucket with no value. The tooltip and the data table leave it empty.");

	const sums = plotPanel(savedPanel({ kind: AREA_PANEL, stack: "normal" }, series)).series;
	assert.deepEqual(sums[1].values, [90, 90, 0, 90, undefined, 90]);
	assert.deepEqual(sums[0].values, [100, 100, 10, 100, undefined, 100]);

	// A series the legend hides adds nothing, and the bucket stays where it is.
	const alone = plotPanel(shares, new Set([shares.series[1].key])).series;
	assert.deepEqual(alone[0].values, [null, null, null, null, null, null]);
	assert.deepEqual(alone[1].values, [100, 100, 0, 100, undefined, 100]);

	// Without a stack a hidden series moves no other, so it keeps its values: a chart drawn
	// while it is hidden (after a locale change, say) draws it again when the legend shows it.
	const apart = savedPanel({ kind: AREA_PANEL, stack: "none" }, series);
	const [kept] = plotPanel(apart, new Set([apart.series[0].key])).series;
	assert.deepEqual(kept.values, plotPanel(apart).series[0].values);
	assert.equal(bridgeNote(apart, { hidden: new Set([apart.series[0].key]), zoom: null }), bridgeNote(savedPanel({ kind: AREA_PANEL, stack: "none" }, series.slice(1))));
});

test("a saved gap duration draws lines across shorter gaps only, and never across another series' value", () => {
	// The step is 60 s. Series 0 has gaps of one bucket (0 to 2), of three (2 to 6), and of one bucket in which series 1 has its only value (7 to 9).
	const buckets = [[0, 2, 6, 7, 9], [8]];
	const below = savedLines({ spanGaps: { fillOnlyBelow: true, fillLessThan: "2m" } }, buckets);
	assert.equal(below.line?.spans, 120);
	const [first, second] = plotPanel(below).series;
	assert.deepEqual(first.crossed, [1]);
	// No line reaches the last value of series 0, or the lone value of series 1.
	assert.deepEqual(first.isolated, [9]);
	assert.deepEqual(second.isolated, [8]);

	// Where the other series' value is beside empty buckets, the whole stretch is a break:
	// uPlot would clip only around the bucket itself and leave both ends of the line drawn.
	const sparse = plotPanel(savedLines({ spanGaps: { fillOnlyBelow: true, fillLessThan: "5m" } }, [[0, 4], [2]]));
	assert.deepEqual(sparse.series[0].values, [10, null, null, null, 10]);
	assert.deepEqual(sparse.series[0].isolated, [0, 4]);
	assert.deepEqual(sparse.series[1].values, [null, null, 9, null, null]);

	// A duration under one bucket would break the line at every value, so it is raised to the step.
	const short = savedLines({ spanGaps: { fillOnlyBelow: true, fillLessThan: "30s" } }, buckets);
	assert.equal(short.line?.spans, 60);
	assert.deepEqual(plotPanel(short).series[0].crossed, []);
	assert.deepEqual(plotPanel(short).series[0].isolated, [0, 2, 9]);
	assert.equal(bridgeNote(short), null);

	// fillOnlyBelow false keeps a saved duration and crosses every gap.
	const every = savedLines({ spanGaps: { fillOnlyBelow: false, fillLessThan: "2m" } }, buckets);
	assert.equal(every.line?.spans, "all");
	assert.deepEqual(plotPanel(every).series[0].crossed, [1, 3, 4, 5, 8]);
	assert.match(bridgeNote(every) ?? "", /across 5 buckets with no value/);

	// A duration that is not one crosses every gap, and the chart says why.
	const unread = savedLines({ spanGaps: { fillOnlyBelow: true, fillLessThan: "5x" } }, buckets);
	assert.equal(unread.line?.spans, "all");
	assert.match(unread.drawingRemarks[0], /"5x" .* not a duration/);
});

test("a saved gap duration breaks a line between two values further apart, also with no empty bucket between them", () => {
	const twoMinutes = { spanGaps: { fillOnlyBelow: true, fillLessThan: "2m" } };
	// With no bucket width reported, values four minutes apart are each a bucket of their own.
	// The SigNoz UI breaks the line between every two of them (applySpanGapsToAlignedData).
	const unstepped = plotPanel(savedPanel({ appearance: twoMinutes, step: null }, [[[0, 5], [240, 5], [480, 5]]]));
	assert.deepEqual(unstepped.buckets, [0, -1, 1, -1, 2]);
	assert.deepEqual(unstepped.times.map((time) => time - MINUTE_ONE / 1000), [0, 120, 240, 360, 480]);
	assert.deepEqual(unstepped.series[0].values, [5, null, 5, null, 5]);
	assert.deepEqual(unstepped.series[0].isolated, [0, 2, 4]);

	// Times off the reported grid are drawn as returned; the line breaks between the two that are four minutes apart.
	const irregular = plotPanel(savedPanel({ appearance: twoMinutes }, [[[0, 5], [60, 5], [300, 5], [330, 5]]]));
	assert.deepEqual(irregular.buckets, [0, 1, -1, 2, 3]);
	assert.deepEqual(irregular.series[0].values, [5, 5, null, 5, 5]);
	assert.deepEqual(irregular.series[0].isolated, []);

	// So is a grid too long to fill.
	const long = plotPanel(savedPanel({ appearance: twoMinutes }, [[[0, 5], [60, 5], [300, 5], [360, 5], [360_000, 5]]]));
	assert.deepEqual(long.buckets, [0, 1, -1, 2, 3, -1, 4]);
	assert.deepEqual(long.at, [0, 1, 3, 4, 6]);
	assert.deepEqual(long.series[0].isolated, [6]);
});

test("a drag zooms every chart to the buckets inside it, and only when that leaves two or more and some out", () => {
	const minutes = [0, 60, 120, 180, 240, 300];
	// Dragged from 50 s to 200 s: the buckets at 60, 120, and 180.
	assert.deepEqual(zoomTo([{ times: minutes }], 50, 200), { from: 60, to: 180 });
	// A drag from right to left zooms the same way.
	assert.deepEqual(zoomTo([{ times: minutes }], 200, 50), { from: 60, to: 180 });
	// Charts of one view with buckets of their own: the range covers each chart's buckets inside the drag.
	assert.deepEqual(zoomTo([{ times: minutes }, { times: [30, 90, 150, 210] }], 50, 200), { from: 60, to: 180 });
	assert.deepEqual(zoomTo([{ times: minutes }, { times: [30, 90, 150, 210] }], 80, 260), { from: 90, to: 240 });
	// A chart with only one bucket inside the drag keeps it in the range too.
	assert.deepEqual(zoomTo([{ times: minutes }, { times: [190, 400] }], 50, 200), { from: 60, to: 190 });
	// One bucket compares nothing, and a range over every bucket hides nothing.
	assert.equal(zoomTo([{ times: minutes }], 50, 100), null);
	assert.equal(zoomTo([{ times: minutes }], -10, 400), null);
	assert.equal(zoomTo([{ times: [] }], 0, 100), null);
	assert.deepEqual(bucketsWithin(minutes, 60, 180), { first: 1, last: 3 });
	assert.equal(bucketsWithin(minutes, 301, 400), null);
});

test("a zoomed chart reads out only the buckets it shows", () => {
	const ten = { times: [0, 60, 120, 180, 240, 300, 360, 420, 480, 540] };
	const firstTwo = { times: [0, 60] };
	const zoom = zoomTo([ten, firstTwo], 170, 430);
	assert.deepEqual(zoom, { from: 180, to: 420 });

	// The pointer over a chart whose buckets are all outside the zoom reads nothing, not its nearest bucket.
	const nothing = { buckets: [0, 1] };
	assert.equal(cursorBucket(firstTwo, nothing, 1, 200, zoom), null);
	assert.equal(cursorBucket(firstTwo, nothing, 1, 60, null), 1);
	// A break point between two buckets reads as the nearer one, if the zoom shows it.
	const broken = { buckets: [0, 1, 2, 3, -1, 4, 5, 6, 7, 8, 9] };
	assert.equal(cursorBucket(ten, broken, 4, 200, zoom), 3);
	assert.equal(cursorBucket(ten, broken, 4, 230, zoom), 4);
	assert.equal(cursorBucket(ten, broken, 9, 480, zoom), null);

	// The arrow keys walk the shown buckets, from the first or the last, and stop at the ends.
	assert.equal(nextBucket(ten, zoom, null, 1), 3);
	assert.equal(nextBucket(ten, zoom, null, -1), 7);
	assert.equal(nextBucket(ten, zoom, 7, 1), 7);
	assert.equal(nextBucket(ten, zoom, 0, 1), 3);
	// A chart the zoom shows nothing of has nothing to walk, and says so.
	assert.equal(nextBucket(firstTwo, zoom, null, 1), null);
	assert.equal(emptyNote(firstTwo, zoom), "None of this chart's buckets is in the zoomed range.");
	assert.equal(emptyNote(ten, zoom), null);
});

test("a chart's notes and accessible name describe what it shows after a zoom or a legend change", () => {
	// Ten one-minute buckets: the first and last partial, and bucket 1 empty, which the saved line crosses.
	const panel = savedPanel({}, [[[0, 5], [120, 6], [180, 7], [240, 8], [300, 9], [360, 8], [420, 7], [480, 6], [540, 5]]]);
	panel.series[0].partial[0] = true;
	panel.series[0].partial[9] = true;
	const where = { locale: "en-US", timeZone: "UTC" };
	const whole = { hidden: new Set<string>(), zoom: null };
	assert.equal(partialNote(panel, whole), "Dashed ring: the first and last buckets cover only part of their interval, so they do not compare with full ones.");
	assert.equal(bridgeNote(panel, whole), "As the panel is saved, lines are drawn across a bucket with no value. The tooltip and the data table leave it empty.");
	assert.equal(
		chartLabel(panel, whole, where, null),
		`Line chart of ${panel.title}, 10 buckets, 1 series. svc-0 averages 6.8 req/s. As the panel is saved, lines are drawn across a bucket with no value. The tooltip and the data table leave it empty. Use the left and right arrow keys to read each bucket. The data table below shows up to 12 series.`,
	);

	// Zoomed to four complete middle buckets: no partial bucket, no crossed bucket, and the average is the whole result's.
	const start = panel.times[0];
	const middle = { hidden: new Set<string>(), zoom: { from: start + 240, to: start + 420 } };
	assert.equal(partialNote(panel, middle), null);
	assert.equal(bridgeNote(panel, middle), null);
	assert.equal(
		chartLabel(panel, middle, where, null),
		`Line chart of ${panel.title}, zoomed to 4 of 10 buckets, 1 series. Over every bucket of the result, not only the zoomed ones: svc-0 averages 6.8 req/s. Use the left and right arrow keys to read each bucket. The data table below shows up to 12 series.`,
	);
	// A zoom that keeps the last bucket keeps its mark.
	assert.equal(partialNote(panel, { hidden: new Set<string>(), zoom: { from: start + 420, to: start + 540 } }), "Dashed ring: the last bucket covers only part of its interval, so it does not compare with a full one.");

	// Hiding the only series with a crossed bucket takes the note away.
	const two = savedLines(undefined, [[0, 1, 3, 4], [0, 1, 2, 3, 4]]);
	const hidden = { hidden: new Set([two.series[0].key]), zoom: null };
	assert.equal(bridgeNote(two, hidden), null);
	assert.match(chartLabel(two, hidden, where, null), /, 1 of 2 series shown\. svc-1 averages 9 req\/s\. Use the left/);
});

test("a zoom is named to the second when its buckets are shorter than a minute", () => {
	const where = { locale: "en-US", timeZone: "UTC" };
	const tenSeconds = savedPanel({ step: 10 }, [Array.from({ length: 10 }, (_, at): [number, number] => [at * 10, at])]);
	const start = tenSeconds.times[0];
	const text = zoomText([tenSeconds], { from: start + 30, to: start + 50 }, where);
	assert.equal(text.announcement, "Zoomed to Dec 6, 16:53:30 UTC\u2009–\u200916:54:00 UTC, 3 of 10 buckets. The data table still has every bucket.");
	assert.equal(text.bar, "Zoomed to Dec 6, 16:53:30 UTC\u2009–\u200916:54:00 UTC. Drag across a chart to zoom further; double-click it to reset.");
	const minutes = savedLines(undefined, [[0, 1, 2, 3, 4, 5]]);
	assert.equal(zoomText([minutes], { from: minutes.times[1], to: minutes.times[3] }, where).bar, "Zoomed to Dec 6, 16:54\u2009–\u200916:57 UTC. Drag across a chart to zoom further; double-click it to reset.");
});

test("full screen is offered only when the host lists the mode it switches to, and only the host's own mode change moves the view", () => {
	// A control to enter, and one to leave, each when the host lists the mode it asks for.
	assert.deepEqual(screenControl("inline", ["inline", "fullscreen"], new Set()), { target: "fullscreen", label: "Full screen" });
	assert.deepEqual(screenControl("fullscreen", ["inline", "fullscreen"], new Set()), { target: "inline", label: "Exit full screen" });
	// A host that offers only full screen gets no request to leave it, and one that offers none gets no control.
	assert.equal(screenControl("fullscreen", ["fullscreen"], new Set()), null);
	assert.equal(screenControl("inline", ["inline"], new Set()), null);
	assert.equal(screenControl("inline", undefined, new Set()), null);
	// A mode the host refused is not asked for again.
	assert.equal(screenControl("inline", ["inline", "fullscreen"], new Set(["fullscreen"])), null);
	assert.equal(screenControl("fullscreen", ["inline", "fullscreen"], new Set(["inline"])), null);

	// The host's answer is the mode the view is in; another mode than the one asked for is a refusal.
	assert.deepEqual(modeAnswered("fullscreen", "inline", "fullscreen"), { mode: "fullscreen", refused: false });
	assert.deepEqual(modeAnswered("inline", "fullscreen", "fullscreen"), { mode: "fullscreen", refused: true });
	assert.deepEqual(modeAnswered("fullscreen", "inline", null), { mode: "inline", refused: true });
	// A host context change moves the view only when it names a mode: a size change after a granted request keeps full screen.
	assert.equal(modeAfterChange("fullscreen", { containerDimensions: { width: 700, maxHeight: 5000 } }), "fullscreen");
	assert.equal(modeAfterChange("fullscreen", { displayMode: "inline" }), "inline");
});

test("a saved gap duration is read as the SigNoz UI reads it", () => {
	// What resolveSpanGaps of the SigNoz frontend returns through rangeUtil of @grafana/data 11.6.15:
	// the first part of a duration only, or else a number of seconds.
	const read: [string, number][] = [
		["30s", 30],
		["5m", 300],
		["1d", 86_400],
		["1w", 604_800],
		["1M", 2_592_000],
		["100ms", 0.1],
		["90", 90],
		["1.5", 1.5],
		["1h30m", 3_600],
		["15.5", 15],
		["1e3", 1],
		["+5m", 300],
		["5m junk", 300],
	];
	for (const [text, seconds] of read) {
		assert.equal(durationSeconds(text), seconds, text);
	}
	// The UI crosses every gap for these, or throws for the last three; this view crosses every gap.
	for (const unread of ["", "0s", "0", "-5m", "now-5m", "1.5h", " 5m", "m", "0x10", "Infinity", "5x", "$gap", "now/d"]) {
		assert.equal(durationSeconds(unread), null, unread);
	}
});

test("a panel with no title is named after what its query computes", () => {
	const view = chart(withPanel("13-panel-time-series-grouped", (payload) => (payload.panel.title = "")));

	assert.equal(view.title, "rate()");
});

test("a saved number panel is a headline number with the panel's decimal places", () => {
	const { input, result } = load("17-panel-number");
	const view = scalar(buildView(input, result));

	assert.equal(view.title, "Errors");
	assert.equal(view.context, "Checkout overview");
	assert.deepEqual(view.window, { startMs: 1796575980000, endMs: 1796576580000 });
	const [section] = view.sections;
	assert.equal(section.form, "stat");
	assert.deepEqual(section.columns, [{ label: "count()", role: "value", unit: "", decimals: 0 }]);
	// One value is all there is: no note, and nothing else for a data table.
	assert.deepEqual(section.remarks, []);
	assert.deepEqual(view.tables, []);

	const payload = JSON.parse((result.content as { text: string }[])[0].text);
	payload.query.compositeQuery.queries[0].spec.aggregations[0].expression = "p99(duration_nano)";
	assert.equal(scalar(buildView(input, { structuredContent: payload })).sections[0].columns[0].unit, "");
	delete payload.panel.options.formatting.unit;
	assert.equal(scalar(buildView(input, { structuredContent: payload })).sections[0].columns[0].unit, "ns");
});

test("a saved number panel shows the number the dashboard shows, and the data table has the rest", () => {
	const { input, result } = load("17-panel-number");
	const payload = JSON.parse((result.content as { text: string }[])[0].text);
	// The fixture colors above 10,000 and above 1,000; this one colors only a number below 1.
	payload.panel.options.thresholds.push({ color: "#3BA55C", format: "text", operator: "below", value: 1 });
	const value = (queryName: string): Record<string, unknown> => ({ name: "__result_0", queryName, aggregationIndex: 0, columnType: "aggregation" });
	const grouped = [{ name: "service.name", queryName: "B", aggregationIndex: 0, columnType: "group" }, value("B")];
	const results = {
		none: { queryName: "C", columns: [value("C")], data: [] },
		empty: { queryName: "D", columns: [value("D")], data: [[null], [3]] },
		grouped: { queryName: "B", columns: grouped, data: [["cart-svc", 12_000], ["checkout-svc", 40]] },
		single: { queryName: "A", columns: [value("A")], data: [[7]] },
	};
	const show = (entries: unknown[]): Extract<View, { kind: "scalar" }> => {
		payload.result.data.data.results = entries;
		return scalar(buildView(input, { structuredContent: payload }));
	};

	// As prepareNumberData: the first result with rows, in the order SigNoz returned them, and its first row's value.
	// D's is empty, which the dashboard reads as Number(null), 0. It never takes B's 12,000 instead.
	const view = show([results.none, results.empty, results.grouped, results.single]);
	assert.equal(view.sections.length, 1);
	const [number] = view.sections;
	assert.equal(number.form, "stat");
	assert.deepEqual(number.rows, [[0]]);
	assert.equal(number.columns[0].label, "D");
	// The thresholds are compared with the 0 shown.
	assert.equal(number.paints[0][0]?.color, "#3BA55C");
	assert.deepEqual(number.remarks, [
		"The first value of the result is empty, which the SigNoz dashboard shows as 0.",
		"The result holds 5 values. A number panel shows only the first, as in SigNoz; the data table has the others.",
	]);
	assert.deepEqual(
		view.tables.map((table) => [table.id, table.rows]),
		[
			["A", [[7]]],
			["B", [["cart-svc", 12_000], ["checkout-svc", 40]]],
			["D", [[null], [3]]],
		],
	);

	// With B first, its first row is the number, and the first threshold it meets colors it.
	const grouping = show([results.grouped, results.single]).sections[0];
	assert.deepEqual(grouping.rows, [[12_000]]);
	assert.equal(grouping.columns[0].label, "B (cart-svc)");
	assert.equal(grouping.paints[0][0]?.color, "#F1575F");

	// One query whose first value is empty: 0, and the data table keeps its rows.
	const alone = show([{ queryName: "A", columns: [value("A")], data: [[null], [42]] }]);
	assert.deepEqual(alone.sections[0].rows, [[0]]);
	assert.deepEqual(
		alone.tables.map((table) => table.rows),
		[[[null], [42]]],
	);

	// A query with more rows than the table keeps says so.
	const many = show([{ queryName: "A", columns: [value("A")], data: Array.from({ length: MAX_ROWS + 1 }, (_, at) => [at + 1]) }]);
	assert.deepEqual(many.sections[0].remarks, [`The result holds ${MAX_ROWS + 1} values. A number panel shows only the first, as in SigNoz; the data table has the first ${MAX_ROWS} rows of each query.`]);

	// No rows anywhere is an empty view, as the SigNoz UI shows "No Data".
	payload.result.data.data.results = [results.none];
	assert.equal(buildView(input, { structuredContent: payload }).kind, "empty");
});

test("a saved top list panel is a bar per row in the order the query ranked them", () => {
	const { input, result } = load("18-panel-top-list");
	const [section] = scalar(buildView(input, result)).sections;

	assert.equal(section.form, "bars");
	assert.deepEqual(
		section.rows.map((row) => row[0]),
		["checkout-svc", "cart-svc", "payment-svc"],
	);
});

test("a number panel and a top list draw and color their first value only", () => {
	// A second aggregation of the query, which SigNoz ignores on both panels.
	const second = (payload: Parameters<Parameters<typeof withPanel>[1]>[0]): void => {
		const table = payload.result.data.data.results[0] as unknown as { columns: Record<string, unknown>[]; data: unknown[][] };
		const value = table.columns.findIndex((column) => column.columnType === "aggregation");
		table.columns.push({ ...table.columns[value], name: "__result_1", aggregationIndex: 1 });
		table.data = table.data.map((row) => [...row, 999_999]);
		payload.panel.options.thresholds = [{ value: 0, color: "red", operator: "above", format: "text" }];
	};

	const numberView = scalar(withPanel("17-panel-number", second));
	const [number] = numberView.sections;
	assert.equal(number.form, "stat");
	assert.equal(number.rows.flat().includes(999_999), false);
	assert.equal(number.paints.flat().filter((paint) => paint !== null).length, 1);
	assert.match(number.remarks.join(" "), /The result holds 2 values\. A number panel shows only the first, as in SigNoz; the data table has the others\./);
	// The number panel's data table has the value it does not draw, and no threshold colors it: SigNoz compares only the number shown.
	assert.equal(numberView.tables.flatMap((table) => table.rows.flat()).includes(999_999), true);
	assert.deepEqual(
		numberView.tables.flatMap((table) => table.paints.flat()),
		numberView.tables.flatMap((table) => table.paints.flat().map(() => null)),
	);

	const [top] = scalar(withPanel("18-panel-top-list", second)).sections;
	assert.equal(top.form, "bars");
	assert.equal(top.rows.flat().includes(999_999), false);
	assert.match(top.remarks.join(" "), /One other value of its query is in the result and not drawn/);

	// A table panel has a column for every value.
	const [table] = scalar(
		withPanel("18-panel-top-list", (payload) => {
			second(payload);
			payload.panel.kind = "signoz/TablePanel";
		}),
	).sections;
	assert.equal(table.rows.flat().includes(999_999), true);
	assert.deepEqual(table.remarks, []);
});

test("a chart with one bucket spans that bucket, and a zoomed chart spans the zoom", () => {
	const one = { times: [1_800_000_000] };
	const two = { times: [1_800_000_000, 1_800_000_060] };
	assert.deepEqual(timeAxisRange(one, null, 60, false), [1_799_999_970, 1_800_000_030]);
	assert.deepEqual(timeAxisRange(two, null, 60, false), [1_800_000_000, 1_800_000_060]);
	// A zoom's range, never the whole one: a chart with coarser buckets can show one bucket of it.
	assert.deepEqual(timeAxisRange({ times: [1_800_000_000, 1_800_000_060, 1_800_000_120] }, { from: 1_800_000_060, to: 1_800_000_120 }, 60, false), [1_800_000_060, 1_800_000_120]);
	// A bar is centered on its bucket, so a bar chart always leaves half a bucket at each end.
	assert.deepEqual(timeAxisRange(two, null, 60, true), [1_799_999_970, 1_800_000_090]);
	assert.deepEqual(timeAxisRange(one, null, 60, true), [1_799_999_970, 1_800_000_030]);
});

test("a saved table panel stays a table, with each column's legend and unit", () => {
	const { input, result } = load("19-panel-table-merged");
	const [section] = scalar(buildView(input, result)).sections;

	assert.equal(section.form, "table");
	assert.deepEqual(
		section.columns.map((column) => `${column.label} [${column.unit}] ${column.decimals}`),
		["service.name [] null", "Requests [] 2", "p99 [ns] 2"],
	);

	// A single aggregation uses the query name even if an old expression key remains.
	const plain = scalar(withPanel("19-panel-table-merged", (payload) => {
		payload.panel.options.formatting = { columnUnits: { B: "", "B.p99(duration_nano)": "ms" } };
	}));
	assert.equal(plain.sections[0].columns[2].unit, "");

	// One group column and one value column would be bars anywhere else.
	const narrow = scalar(withPanel("18-panel-top-list", (payload) => (payload.panel.kind = "signoz/TablePanel")));
	assert.equal(narrow.sections[0].form, "table");
});

test("a table's expression unit overrides its query default, including an explicit no unit", () => {
	const { input, result } = load("19-panel-table-merged");
	const payload = JSON.parse((result.content as { text: string }[])[0].text);
	const spec = payload.query.compositeQuery.queries[0].spec;
	spec.aggregations = [{ expression: "p50(duration_nano)" }, { expression: "p99(duration_nano)", alias: "Latency" }];
	payload.query.compositeQuery.queries.length = 1;
	Object.assign(payload.result.data.data.results[0].columns[2], { queryName: "A", aggregationIndex: 1, name: "__result_1" });
	for (const unit of ["ms", "", "none"]) {
		payload.panel.options.formatting.columnUnits = { A: "s", "A.p99(duration_nano)": unit };
		const [section] = scalar(buildView(input, { structuredContent: payload })).sections;
		assert.equal(section.columns[1].unit, "s");
		assert.equal(section.columns[2].unit, unit);
		assert.equal(section.columns[2].label, "Latency");
	}
});

test("a saved SQL table uses each result alias, even when its query has a legend and a unit", () => {
	const { input, result } = load("19-panel-table-merged");
	const payload = JSON.parse((result.content as { text: string }[])[0].text);
	payload.query.compositeQuery.queries = [{ type: "clickhouse_sql", spec: { name: "A", legend: "Summary" } }];
	const { columns } = payload.result.data.data.results[0];
	columns[1].name = "requests";
	Object.assign(columns[2], { name: "latency", queryName: "A" });
	payload.panel.options.formatting.columnUnits = { A: "s", latency: "ns" };
	const [section] = scalar(buildView(input, { structuredContent: payload })).sections;
	assert.deepEqual(section.columns.slice(1).map(({ label, unit }) => [label, unit]), [["requests", ""], ["latency", "ns"]]);
});

// What a panel saves beyond its query: colors and thresholds.

// The payload with its queries open to change, for the cases where the name SigNoz gives a series depends on them.
type Queries = { query: { compositeQuery: { queries: { spec: Record<string, unknown> }[] } } };

function saved(name: string): View {
	const { input, result } = load(name);
	return buildView(input, result);
}

test("a series takes the color its panel saved under the name SigNoz shows for it", () => {
	// One grouped query with no legend: SigNoz names the series {key="value"}.
	const grouped = chart(saved("13-panel-time-series-grouped"));
	assert.deepEqual(
		grouped.panels[0].series.map((series) => [series.label, series.color]),
		[
			["checkout-svc", null],
			["cart-svc", "#eccd03"],
			["payment-svc", null],
		],
	);

	// Several queries with no grouping: SigNoz names each series by its query's legend.
	const queries = chart(saved("14-panel-time-series-three-queries"));
	assert.deepEqual(Object.fromEntries(queries.panels[0].series.map((series) => [series.label, series.color])), { p50: null, p90: null, p99: "#b44be1" });

	// A legend with a placeholder: SigNoz fills it in, and the color is saved under the result.
	const legend = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			(payload as unknown as Queries).query.compositeQuery.queries[0].spec.legend = "{{service.name}}";
			payload.panel.options.legend = { customColors: { "payment-svc": "teal", '{service.name="cart-svc"}': "#eccd03" } };
		}),
	);
	assert.deepEqual(Object.fromEntries(legend.panels[0].series.map((series) => [series.label, series.color])), { "checkout-svc": null, "cart-svc": null, "payment-svc": "teal" });

	// SigNoz fills a placeholder with a replacement string, so "$$" in a value names the series "$".
	const dollars = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			const data = payload as unknown as Queries & { result: { data: { data: { results: { aggregations: { series: { labels: { value: string }[] }[] }[] }[] } } } };
			data.query.compositeQuery.queries[0].spec.legend = "{{service.name}}";
			data.result.data.data.results[0].aggregations[0].series[1].labels[0].value = "$$";
			payload.panel.options.legend = { customColors: { $: "#445566" } };
		}),
	);
	assert.equal(dollars.panels[0].series.find((series) => series.label === "$$")?.color, "#445566");

	// A grouped query with two aggregations: SigNoz puts the aggregation before the name.
	const two = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			(payload as unknown as Queries).query.compositeQuery.queries[0].spec.aggregations = [{ expression: "rate()" }, { expression: "count()" }];
			payload.panel.options.legend = { customColors: { 'rate()-{service.name="cart-svc"}': "#112233" } };
		}),
	);
	assert.equal(two.panels[0].series.find((series) => series.label === "cart-svc")?.color, "#112233");

	type Labels = { result: { data: { data: { results: { aggregations: { series: { labels: { key: { name: string }; value: string }[] }[] }[] }[] } } } };

	// An empty label value and the text "(empty)" read alike here, and are two series with a color each.
	const alike = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			const { series } = (payload as unknown as Labels).result.data.data.results[0].aggregations[0];
			series[0].labels[0].value = "";
			series[1].labels[0].value = "(empty)";
			payload.panel.options.legend = { customColors: { '{service.name=""}': "#111111", '{service.name="(empty)"}': "#222222" } };
		}),
	);
	const twins = alike.panels[0].series.filter((series) => series.label === "(empty)");
	assert.notEqual(twins[0].key, twins[1].key);
	assert.deepEqual(twins.map((series) => series.color).sort(), ["#111111", "#222222"]);

	// SigNoz reads the labels off an object, which lists a whole-number name before the others.
	const numbered = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			const { series } = (payload as unknown as Labels).result.data.data.results[0].aggregations[0];
			series[1].labels = [
				{ key: { name: "zone" }, value: "west" },
				{ key: { name: "1" }, value: "x" },
			];
			payload.panel.options.legend = { customColors: { '{1="x",zone="west"}': "#333333" } };
		}),
	);
	assert.equal(numbered.panels[0].series.find((series) => series.label === "west, x")?.color, "#333333");

	// With no __name__ label, SigNoz puts the label named "undefined" before the braces, and it keeps none named "__proto__".
	const quirks = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			const { series } = (payload as unknown as Labels).result.data.data.results[0].aggregations[0];
			series[0].labels.push({ key: { name: "undefined" }, value: "x" });
			series[1].labels.unshift({ key: { name: "__proto__" }, value: "y" });
			payload.panel.options.legend = { customColors: { 'x{service.name="checkout-svc",undefined="x"}': "#444444", '{service.name="cart-svc"}': "#555555" } };
		}),
	);
	assert.deepEqual(
		quirks.panels[0].series.map((series) => series.color),
		["#444444", "#555555", null],
	);

	// "$'" in a value is the rest of the name, as SigNoz's own replace has it.
	const rest = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			const data = payload as unknown as Queries & Labels;
			data.query.compositeQuery.queries[0].spec.legend = "{{service.name}} here";
			data.result.data.data.results[0].aggregations[0].series[1].labels[0].value = "$'";
			payload.panel.options.legend = { customColors: { " here here": "#666666" } };
		}),
	);
	assert.equal(rest.panels[0].series.find((series) => series.label === "$' here")?.color, "#666666");

	// The color of the series whose label value is `value`, on a panel with this legend and these saved colors.
	const named = (legend: string, value: string, customColors: Record<string, string>): string | null | undefined =>
		chart(
			withPanel("13-panel-time-series-grouped", (payload) => {
				const data = payload as unknown as Queries & Labels;
				data.query.compositeQuery.queries[0].spec.legend = legend;
				data.result.data.data.results[0].aggregations[0].series[1].labels[0].value = value;
				payload.panel.options.legend = { customColors };
			}),
		).panels[0].series[1].color;

	// A name of 1,024 characters is looked up, and one of 1,025 is given up, though a color is saved under it.
	assert.equal(named("{{service.name}}", "x".repeat(1024), { ["x".repeat(1024)]: "#777777" }), "#777777");
	assert.equal(named("ab{{service.name}}", "x".repeat(1023), { [`ab${"x".repeat(1023)}`]: "#777777" }), null);
	// "$'" 61 times over fills in nothing 61 times: the name is "cart", well inside the limit.
	assert.equal(named("{{service.name}}", `${"$'".repeat(61)}cart`, { cart: "#888888" }), "#888888");
	// "$&" is the placeholder itself and "$`" the name before it.
	assert.equal(named("a-{{service.name}}", "$&|$`", { "a-{{service.name}}|a-": "#999999" }), "#999999");
	// Forty placeholders, each tripling the name, would make one of a quintillion characters: given up at once.
	assert.equal(named("{{service.name}}".repeat(40), "$'$'", { anything: "#aaaaaa" }), null);
	// A key the series lacks reads "undefined", or what every object has under that name.
	assert.equal(named("{{missing}} {{__proto__}} {{service.name}}", "cart-svc", { "undefined [object Object] cart-svc": "#bbbbbb" }), "#bbbbbb");
});

test("a saved threshold is a line at its value in the panel's unit", () => {
	const [rate] = chart(saved("13-panel-time-series-grouped")).panels;
	assert.deepEqual(rate.thresholds, [{ value: 2500, label: "Capacity", color: "#F1575F" }]);

	// Saved as 300 ms on a panel in nanoseconds.
	const [latency] = chart(saved("14-panel-time-series-three-queries")).panels;
	assert.deepEqual(latency.thresholds, [{ value: 300_000_000, label: "SLO", color: "#F1575F" }]);

	// The panel saves no unit and its queries imply nanoseconds: 300 ms is still 300 ms on that axis.
	const [inferred] = chart(withPanel("14-panel-time-series-three-queries", (payload) => (payload.panel.options.formatting = {}))).panels;
	assert.equal(inferred.unit, "ns");
	assert.deepEqual(inferred.thresholds, [{ value: 300_000_000, label: "SLO", color: "#F1575F" }]);

	// The panel editor saves "none" when nobody chose a unit: the value is in the panel's unit.
	const [unitless] = chart(withPanel("14-panel-time-series-three-queries", (payload) => (payload.panel.options.thresholds = [{ value: 250_000_000, unit: "none", color: "Red", label: "" }]))).panels;
	assert.deepEqual(unitless.thresholds, [{ value: 250_000_000, label: "", color: "Red" }]);
	assert.deepEqual(unitless.remarks, []);

	// 60 a minute is 1 a second. SigNoz's own table has it the other way round, at 3,600 a second.
	const [minute] = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			payload.panel.options.formatting = { unit: "{count}/s" };
			payload.panel.options.thresholds = [{ value: 60, unit: "{count}/min", color: "red", label: "" }];
		}),
	).panels;
	assert.deepEqual(minute.thresholds, [{ value: 1, label: "", color: "red" }]);

	// 10 MB a second on an axis of bytes a second. SigNoz has no factor for MBy/s and draws this line at zero.
	const [mega] = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			payload.panel.options.formatting = { unit: "By/s" };
			payload.panel.options.thresholds = [{ value: 10, unit: "MBy/s", color: "red", label: "" }];
		}),
	).panels;
	assert.deepEqual(mega.thresholds, [{ value: 10_000_000, label: "", color: "red" }]);
});

test("a threshold the chart cannot place is left out, and the chart says so", () => {
	// Bytes on a panel of durations.
	const [bytes] = chart(withPanel("14-panel-time-series-three-queries", (payload) => (payload.panel.options.thresholds = [{ value: 5, unit: "By", color: "red", label: "Size" }]))).panels;
	assert.deepEqual(bytes.thresholds, []);
	assert.match(bytes.remarks.join(" "), /One threshold is left out/);

	// A panel saved as shares has thresholds in shares, which have no place on the chart's own scale.
	const [shares] = chart(withPanel("16-panel-area-chart-percent", (payload) => (payload.panel.options.thresholds = [{ value: 80, color: "red", label: "Peak" }]))).panels;
	assert.equal(shares.stack, "percent");
	assert.deepEqual(shares.thresholds, []);
	assert.match(shares.drawingRemarks.join(" "), /threshold is not drawn/);

	// The same panel filtered down to one series is still drawn as shares, and still draws no threshold.
	const [alone] = chart(
		withPanel("16-panel-area-chart-percent", (payload) => {
			payload.panel.options.thresholds = [{ value: 80, color: "red", label: "Peak" }];
			const [aggregation] = payload.result.data.data.results[0].aggregations;
			aggregation.series = aggregation.series.slice(0, 1);
		}),
	).panels;
	assert.equal(alone.stack, "percent");
	assert.deepEqual(alone.thresholds, []);

	// A count is not a duration: a threshold in ms has no place on an axis of {count}.
	const [counts] = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			payload.panel.options.formatting = { unit: "{count}" };
			payload.panel.options.thresholds = [{ value: 5, unit: "ms", color: "red", label: "Slow" }];
		}),
	).panels;
	assert.deepEqual(counts.thresholds, []);
	assert.match(counts.remarks.join(" "), /One threshold is left out/);

	// 1e300 hours in nanoseconds is more than a number holds: no line, where an infinite one would break the axis.
	const [huge] = chart(withPanel("14-panel-time-series-three-queries", (payload) => (payload.panel.options.thresholds = [{ value: 1e300, unit: "h", color: "red", label: "" }]))).panels;
	assert.deepEqual(huge.thresholds, []);
	assert.match(huge.remarks.join(" "), /One threshold is left out/);

	// The same threshold on an axis of days is a number, and is drawn.
	const [days] = chart(
		withPanel("14-panel-time-series-three-queries", (payload) => {
			payload.panel.options.formatting = { unit: "d" };
			payload.panel.options.thresholds = [{ value: 1e300, unit: "h", color: "red", label: "" }];
		}),
	).panels;
	assert.deepEqual(days.thresholds, [{ value: 1e300 * (3_600_000_000_000 / 86_400_000_000_000), label: "", color: "red" }]);
});

test("the first saved threshold a number meets colors it", () => {
	const { input, result } = load("17-panel-number");
	const [section] = scalar(buildView(input, result)).sections;

	// 50,495 is above both saved thresholds; the one saved first applies.
	assert.deepEqual(section.paints, [[{ color: "#F1575F", on: "background", comparison: "above", limit: 10000, unit: "", compared: 50_495, plain: false }]]);

	const quiet = scalar(withPanel("17-panel-number", (payload) => (payload.panel.options.thresholds = [{ value: 60000, color: "red", operator: "above", format: "text" }])));
	assert.deepEqual(quiet.sections[0].paints, [[null]]);
});

test("a number is compared in the threshold's unit when the panel's unit converts to it", () => {
	// The panel's value is 50,495 ms, which is 50.495 s: under a threshold of 60 s, though 50,495 is over 60.
	const under = scalar(
		withPanel("17-panel-number", (payload) => {
			payload.panel.options.formatting = { unit: "ms" };
			payload.panel.options.thresholds = [{ value: 60, unit: "s", color: "red", operator: "above", format: "text" }];
		}),
	);
	assert.deepEqual(under.sections[0].paints, [[null]]);

	const over = scalar(
		withPanel("17-panel-number", (payload) => {
			payload.panel.options.formatting = { unit: "ms" };
			payload.panel.options.thresholds = [{ value: 40, unit: "s", color: "red", operator: "above", format: "text" }];
		}),
	);
	assert.deepEqual(over.sections[0].paints[0][0], { color: "red", on: "text", comparison: "above", limit: 40, unit: "s", compared: 50.495, plain: false });
});

test("a threshold whose unit does not convert is compared number to number, and says so", () => {
	// Bytes are not a duration. SigNoz then compares 50,495 with 5 as they are.
	const mixed = scalar(
		withPanel("17-panel-number", (payload) => {
			payload.panel.options.formatting = { unit: "ms" };
			payload.panel.options.thresholds = [{ value: 5, unit: "By", color: "red", operator: "above", format: "text" }];
		}),
	);
	assert.deepEqual(mixed.sections[0].paints[0][0], { color: "red", on: "text", comparison: "above", limit: 5, unit: "By", compared: 50_495, plain: true });

	// The panel editor saves "none" where nobody chose a unit: the limit is then in the value's unit, 40,000 ms.
	const bare = scalar(
		withPanel("17-panel-number", (payload) => {
			payload.panel.options.formatting = { unit: "ms" };
			payload.panel.options.thresholds = [{ value: 40_000, unit: "none", color: "red", operator: "above", format: "text" }];
		}),
	);
	assert.deepEqual(bare.sections[0].paints[0][0], { color: "red", on: "text", comparison: "above", limit: 40_000, unit: "ms", compared: 50_495, plain: false });

	// A value with no unit against a limit in ms: SigNoz compares 50,495 with 60,000, not with 60 s.
	const unitless = scalar(withPanel("17-panel-number", (payload) => (payload.panel.options.thresholds = [{ value: 60_000, unit: "ms", color: "red", operator: "below", format: "text" }])));
	assert.deepEqual(unitless.sections[0].paints[0][0], { color: "red", on: "text", comparison: "below", limit: 60_000, unit: "ms", compared: 50_495, plain: true });
});

test("a converted value is compared as SigNoz's arithmetic gives it, and the paint carries that number", () => {
	const at = (value: number, unit: string, threshold: Record<string, unknown>): { compared: number; plain: boolean } | null =>
		scalar(
			withPanel("17-panel-number", (payload) => {
				(payload as unknown as { result: { data: { data: { results: { data: number[][] }[] } } } }).result.data.data.results[0].data = [[value]];
				payload.panel.options.formatting = { unit };
				payload.panel.options.thresholds = [{ color: "red", format: "text", ...threshold }];
			}),
		).sections[0].paints[0][0];

	// 0.07 as a ratio is 7.000000000000001 percent in floating point, which SigNoz colors as above 7 and not as equal to it.
	assert.equal(at(0.07, "percentunit", { value: 7, unit: "percent", operator: "above" })?.compared, 7.000000000000001);
	assert.equal(at(0.07, "percentunit", { value: 7, unit: "percent", operator: "equal" }), null);
	// Two ids of one unit: the value is not scaled, so it is not below itself.
	assert.equal(at(0.03, "{req}/s", { value: 0.03, unit: "reqps", operator: "below" }), null);
	// One byte above 2 PiB is above 2 PiB.
	assert.equal(at(2 ** 51 + 1, "By", { value: 2, unit: "PiBy", operator: "above" })?.compared, 2 + 2 ** -50);
	// 1e300 PiB is 1.024e303 TiB, above 1e301 TiB, though as plain numbers 1e300 is below 1e301.
	assert.deepEqual(at(1e300, "PiBy", { value: 1e301, unit: "TiBy", operator: "above" }), { color: "red", on: "text", comparison: "above", limit: 1e301, unit: "TiBy", compared: 1.024e303, plain: false });
	assert.equal(at(1e300, "PiBy", { value: 1e301, unit: "TiBy", operator: "below" }), null);
});

test("the words for a colored value give the two numbers as they were compared", () => {
	const paint = (comparison: Paint["comparison"], compared: number, limit: number, unit: string, plain = false): Paint => ({ color: "red", on: "text", comparison, limit, unit, compared, plain });
	const says = (...parts: Parameters<typeof paint>): string => verdictText(paint(...parts), "en-US");

	assert.equal(says("above", 50_495, 10_000, ""), "50,495 is above the saved threshold of 10,000");
	// 50,495 ms against a limit of 40 s: the value as it was compared, in the limit's unit.
	assert.equal(says("above", 50.495, 40, "s"), "50.495 s is above the saved threshold of 40 s");
	assert.equal(says("below_or_equal", 0.25, 0.25, "s"), "250 ms is at or below the saved threshold of 250 ms");
	assert.equal(says("not_equal", 3, 7, "percent"), "3% is not equal to the saved threshold of 7%");
	// Bytes against a value in ms: plain numbers, and the limit keeps the unit it was saved in.
	assert.equal(says("above", 50_495, 500, "By", true), "As plain numbers, 50,495 is above the saved threshold of 500 By");

	// 0.07 as a ratio is 7.000000000000001 percent in floating point. At fifteen digits both read 7%.
	assert.equal(says("above", 7.000000000000001, 7, "percent"), "7.000000000000001 percent is above the saved threshold of 7 percent");
	// Scaled to their units these read "1,000 ms" and "1 s", the wrong way round for "below".
	assert.equal(says("below", 0.9999999999999999, 1, "s"), "0.9999999999999999 s is below the saved threshold of 1 s");
	assert.equal(says("above", 0.1 + 0.2, 0.3, "s", true), "As plain numbers, 0.30000000000000004 is above the saved threshold of 0.3 s");
	// Numbers that read apart at fifteen digits are left as they read.
	assert.equal(says("above", 7.00000000001, 7, "percent"), "7.00000000001% is above the saved threshold of 7%");

	// What a column is colored for, with no one value to give.
	assert.equal(ruleText(paint("above", 231_660_000, 220_000_000, "ns"), "en-US"), "above the saved threshold of 220 ms");
	assert.equal(ruleText(paint("below", 3, 500, "By", true), "en-US"), "below the saved threshold of 500 By, compared as plain numbers");

	// Through a panel: the number panel's 50,495 against its first saved threshold.
	const { input, result } = load("17-panel-number");
	const [first] = scalar(buildView(input, result)).sections[0].paints[0];
	assert.equal(verdictText(first as Paint, "en-US"), "50,495 is above the saved threshold of 10,000");
});

test("a threshold with a comparison this view does not know colors nothing, and the panel says so", () => {
	const view = scalar(withPanel("17-panel-number", (payload) => (payload.panel.options.thresholds = [{ value: 5, color: "red", operator: "between", format: "text" }])));
	assert.deepEqual(view.sections[0].paints, [[null]]);
	assert.match(view.sections[0].remarks.join(" "), /One saved threshold uses a comparison this view does not know/);

	// A threshold that names no comparison is "above", the default of the saved-panel schema.
	const unnamed = scalar(withPanel("17-panel-number", (payload) => (payload.panel.options.thresholds = [{ value: 5, color: "red" }])));
	assert.equal(unnamed.sections[0].paints[0][0]?.comparison, "above");
	assert.deepEqual(unnamed.sections[0].remarks, []);
});

test("a value is compared in the unit it is shown in", () => {
	// 5,120 bytes a second is 5 KiB a second, which is not above 10.
	const rate = scalar(
		withPanel("17-panel-number", (payload) => {
			(payload as unknown as { result: { data: { data: { results: { data: number[][] }[] } } } }).result.data.data.results[0].data = [[5120]];
			payload.panel.options.formatting = { unit: "By/s" };
			payload.panel.options.thresholds = [{ value: 10, unit: "KiBy/s", color: "red", operator: "above", format: "text" }];
		}),
	);
	assert.deepEqual(rate.sections[0].paints, [[null]]);

	// SigNoz lists binBps in no unit category and compares it unconverted, which colors this value.
	// Here it is 5 KiB a second like the value above, and is not colored.
	const legacy = scalar(
		withPanel("17-panel-number", (payload) => {
			(payload as unknown as { result: { data: { data: { results: { data: number[][] }[] } } } }).result.data.data.results[0].data = [[5120]];
			payload.panel.options.formatting = { unit: "binBps" };
			payload.panel.options.thresholds = [{ value: 10, unit: "KiBy/s", color: "red", operator: "above", format: "text" }];
		}),
	);
	assert.deepEqual(legacy.sections[0].paints, [[null]]);

	// 2 a second is 120 a minute, which is above 60. SigNoz's own table makes it a thirtieth of one.
	const minute = scalar(
		withPanel("17-panel-number", (payload) => {
			(payload as unknown as { result: { data: { data: { results: { data: number[][] }[] } } } }).result.data.data.results[0].data = [[2]];
			payload.panel.options.formatting = { unit: "cps" };
			payload.panel.options.thresholds = [{ value: 60, unit: "cpm", color: "red", operator: "above", format: "text" }];
		}),
	);
	assert.equal(minute.sections[0].paints[0][0]?.limit, 60);

	// 5,000,000 bytes a second is 5 MB a second, which is not above 10. SigNoz has no factor for
	// MBy/s, compares 5,000,000 with 10, and colors the value.
	const mega = scalar(
		withPanel("17-panel-number", (payload) => {
			(payload as unknown as { result: { data: { data: { results: { data: number[][] }[] } } } }).result.data.data.results[0].data = [[5_000_000]];
			payload.panel.options.formatting = { unit: "By/s" };
			payload.panel.options.thresholds = [{ value: 10, unit: "MBy/s", color: "red", operator: "above", format: "text" }];
		}),
	);
	assert.deepEqual(mega.sections[0].paints, [[null]]);

	// A table column with no saved unit is shown as the duration its expression implies, and compared as one.
	const [table] = scalar(withPanel("19-panel-table-merged", (payload) => (payload.panel.options.formatting = {}))).sections;
	assert.equal(table.columns[2].unit, "ns");
	assert.deepEqual(
		table.paints.map((row) => row[2]?.on ?? null),
		[null, "background", null],
	);
});

test("a table column's own unit wins over its query's", () => {
	const view = scalar(
		withPanel("19-panel-table-merged", (payload) => {
			const spec = (payload as unknown as Queries).query.compositeQuery.queries[1].spec;
			spec.aggregations = [{ expression: "p99(duration_nano)" }, { expression: "count()" }];
			payload.panel.options.formatting = { columnUnits: { B: "s", "B.p99(duration_nano)": "ms" } };
			payload.panel.options.thresholds = [{ columnName: "B.p99(duration_nano)", value: 220_000_000, unit: "ms", color: "red", operator: "above", format: "text" }];
		}),
	);
	const [section] = view.sections;
	// The cell is shown in ms and compared in ms: 231,660,000 is above 220,000,000.
	assert.equal(section.columns[2].unit, "ms");
	assert.deepEqual(
		section.paints.map((row) => row[2]?.on ?? null),
		[null, "text", null],
	);
});

test("a SQL column takes only the unit saved under its own alias", () => {
	// One SQL query returns the columns "A" and "value"; the panel saves seconds for "A".
	const view = scalar(
		withPanel("19-panel-table-merged", (payload) => {
			const data = payload as unknown as Queries & { query: { compositeQuery: { queries: { type: string }[] } }; result: { data: { data: { results: { columns: { name: string; queryName: string }[]; data: unknown[][] }[] } } } };
			data.query.compositeQuery.queries = [{ type: "clickhouse_sql", spec: { name: "A", query: "SELECT 1" } }];
			const [table] = data.result.data.data.results;
			Object.assign(table.columns[1], { name: "A", queryName: "A" });
			Object.assign(table.columns[2], { name: "value", queryName: "A" });
			table.data = [
				["checkout-svc", 3, 10],
				["cart-svc", 3, 80],
			];
			payload.panel.options.formatting = { columnUnits: { A: "s" } };
			payload.panel.options.thresholds = [{ columnName: "value", value: 50, unit: "ms", color: "red", operator: "above", format: "text" }];
		}),
	);
	const [section] = view.sections;
	assert.deepEqual(
		section.columns.map((column) => column.unit),
		["", "s", ""],
	);
	// 10 with no unit of its own is compared as it is, and is not above 50. As seconds it would be.
	assert.equal(section.paints[0][2], null);
	// 80 is above 50, and the threshold names the column by its alias: only that column is colored.
	assert.deepEqual(
		section.paints[1].map((paint) => paint?.on ?? null),
		[null, null, "text"],
	);
});

test("a top list keeps its saved bar color, and a threshold recolors the bar or the value", () => {
	const { input, result } = load("18-panel-top-list");
	const [section] = scalar(buildView(input, result)).sections;

	// Not the blue SigNoz gives a top list by default, which a view could have built in.
	assert.deepEqual(section.colors, [
		[null, "#9C27B0"],
		[null, "#9C27B0"],
		[null, "#9C27B0"],
	]);
	assert.deepEqual(
		section.paints.map((row) => row[1] && `${row[1].on} ${row[1].color} ${row[1].comparison}`),
		["background #F1575F above", null, "text #FFD778 below"],
	);
});

test("a table threshold colors only the column it names, compared in that column's unit", () => {
	const { input, result } = load("19-panel-table-merged");
	const [section] = scalar(buildView(input, result)).sections;

	// Column B is in nanoseconds and the threshold is 220 ms: only 231.66 ms is above it.
	assert.deepEqual(
		section.paints.map((row) => row.map((paint) => paint && paint.on)),
		[
			[null, null, null],
			[null, null, "background"],
			[null, null, null],
		],
	);
});

test("a saved pie chart panel is a donut of its slices, named and ordered as SigNoz lists them, with their saved colors", () => {
	const view = scalar(
		withPanel("18-panel-top-list", (payload) => {
			payload.panel.kind = "signoz/PieChartPanel";
			payload.panel.options = { legend: { customColors: { '{service.name="cart-svc"}': "#eccd03" } } };
		}),
	);
	const [section] = view.sections;
	assert.equal(section.form, "donut");
	assert.deepEqual(section.pie?.slices, [
		{ label: '{service.name="checkout-svc"}', value: 19_090_528, color: null, index: 0 },
		{ label: '{service.name="cart-svc"}', value: 5_923_249, color: "#eccd03", index: 1 },
		{ label: '{service.name="payment-svc"}', value: 234_110, color: null, index: 2 },
	]);
	assert.deepEqual(section.remarks, []);
	// The data table keeps every row, colored as before.
	assert.deepEqual(
		view.tables[0].colors.map((row) => row[1]),
		[null, "#eccd03", null],
	);

	// A query with two value columns names each slice after its group and its column, as SigNoz does.
	const [two] = scalar(
		withPanel("19-panel-table-merged", (payload) => {
			payload.panel.kind = "signoz/PieChartPanel";
			payload.panel.options = { legend: { customColors: { "cart-svc · Requests": "#112233", "cart-svc · p99": "#445566" } } };
		}),
	).sections;
	assert.equal(two.form, "donut");
	assert.deepEqual(
		two.pie?.slices.map((slice) => [slice.label, slice.color]),
		[
			["checkout-svc · Requests", null],
			["checkout-svc · p99", null],
			["cart-svc · Requests", "#112233"],
			["cart-svc · p99", "#445566"],
			["payment-svc · Requests", null],
			["payment-svc · p99", null],
		],
	);
});

test("a value of zero, below zero, or not a number is no slice, and the panel says so", () => {
	const change =
		(values: unknown[]) =>
		(payload: Parameters<Parameters<typeof withPanel>[1]>[0]): void => {
			payload.panel.kind = "signoz/PieChartPanel";
			const table = payload.result.data.data.results[0] as unknown as { data: unknown[][] };
			table.data = table.data.map((row, at) => [row[0], values[at]]);
		};
	const [some] = scalar(withPanel("18-panel-top-list", change([10, 0, -5]))).sections;
	assert.deepEqual(
		some.pie?.slices.map((slice) => slice.value),
		[10],
	);
	assert.deepEqual(some.remarks, ["2 values of the result are zero, below zero, or not a number, so they are not a slice, as in SigNoz. The data table has them."]);

	const none = scalar(withPanel("18-panel-top-list", change([0, null, "n/a"])));
	assert.deepEqual(none.sections[0].pie?.slices, []);
	assert.equal(donut(none.sections[0].pie?.slices ?? [], new Set(), 700, 280).empty, "no slices");
	assert.deepEqual(none.sections[0].remarks, ["No value of the result is above zero, so there is no pie to draw, as in SigNoz. The data table has the values."]);
	assert.equal(none.tables[0].rows.length, 3);
});

/** Slices as pieSlices makes them, for the donut's geometry. */
function slices(values: number[]): PieSlice[] {
	return values.map((value, index) => ({ label: `s${index}`, value, color: null, index }));
}

test("slices at or under 1% of the total, or past the 14th largest, fold into Other, which closes the circle", () => {
	// 20 slices: 16 of 6% and up, and 4 under 1%.
	const many = donut(slices([...Array.from({ length: 16 }, (_, at) => 100 + at), 1, 1, 1, 1]), new Set(), 700, 280);
	assert.equal(many.arcs.length, 15);
	const other = many.arcs.at(-1) as DonutArc;
	assert.equal(other.name, "Other (6)");
	assert.equal(other.index, null);
	// The two smallest of the 16 fold in too: no more than 14 slices are drawn beside Other.
	assert.deepEqual(
		other.members.map((member) => member.label),
		["s1", "s0", "s16", "s17", "s18", "s19"],
	);
	assert.equal(other.value, 101 + 100 + 4);
	assert.deepEqual(
		many.legend.filter((entry) => entry.folded).map((entry) => entry.slice.label),
		["s0", "s1", "s16", "s17", "s18", "s19"],
	);

	// Two slices at or under 1% fold, however few slices there are.
	assert.deepEqual(
		donut(slices([100, 100, 1, 1]), new Set(), 700, 280).arcs.map((arc) => arc.name),
		["s0", "s1", "Other (2)"],
	);
	// One small slice alone does not make an Other.
	assert.deepEqual(
		donut(slices([100, 100, 1]), new Set(), 700, 280).arcs.map((arc) => arc.name),
		["s0", "s1", "s2"],
	);
	// When no slice is over 1%, the 14 largest stay, so the donut is never one Other.
	const flat = donut(slices(Array.from({ length: 200 }, () => 1)), new Set(), 700, 280);
	assert.equal(flat.arcs.length, 15);
	assert.equal(flat.arcs.at(-1)?.name, "Other (186)");
});

test("arcs run largest first, clockwise from 12 o'clock, with a label outside each slice over 3%", () => {
	const shape = donut(
		[
			{ label: "small", value: 2, color: null, index: 0 },
			{ label: "a very long service name", value: 60, color: "#123456", index: 1 },
			{ label: "mid", value: 38, color: null, index: 2 },
		],
		new Set(),
		700,
		280,
	);
	assert.deepEqual(
		shape.arcs.map((arc) => [arc.name, arc.share]),
		[
			["a very long service name", 0.6],
			["mid", 0.38],
			["small", 0.02],
		],
	);
	assert.equal(shape.arcs[0].start, 0);
	assert.ok(Math.abs((shape.arcs.at(-1) as DonutArc).end - 2 * Math.PI) < 1e-9);
	assert.equal(shape.total, 100);
	// A long name is cut as the SigNoz UI cuts it; a slice of 2% has no label.
	assert.equal(shape.arcs[0].label?.text, "a very long ...");
	assert.equal(shape.arcs[0].label?.anchor, "start");
	assert.equal(shape.arcs[1].label?.anchor, "end");
	assert.equal(shape.arcs[2].label, null);
	// The hole is 0.6 of the radius, and the radius leaves room for the labels.
	assert.equal(shape.inner, shape.radius * 0.6);
	assert.equal(shape.radius, (140 - 22) / 1.3);
	const narrow = donut(slices([1, 2]), new Set(), 320, 280);
	assert.equal(narrow.radius, (160 - 76) / 1.3);
	assert.ok(narrow.radius * 1.3 + 76 <= 160, "a label leaves a 320 px box");
	// Labels never overlap: a smaller slice's label that would is left out, as the SigNoz UI does not.
	const named = slices(Array.from({ length: 14 }, (_, at) => 1000 - at)).map((slice) => ({ ...slice, label: `{service.name="svc-${slice.index}"}` }));
	const crowded = donut(named, new Set(), 360, 280);
	const boxes = crowded.arcs.flatMap((arc) => (arc.label ? [[arc.label.anchor === "start" ? arc.label.x : arc.label.x - arc.label.text.length * 5.5, arc.label.y - 13, arc.label.text.length * 5.5, 26]] : []));
	assert.ok(boxes.length > 0 && boxes.length < 14, String(boxes.length));
	for (const [index, [x, y, w, h]] of boxes.entries()) {
		for (const [ox, oy, ow, oh] of boxes.slice(0, index)) {
			assert.ok(!(x < ox + ow && ox < x + w && y < oy + oh && oy < y + h), "two labels overlap");
		}
	}
	// One slice is a whole ring, less the gap.
	assert.match(donut(slices([5]), new Set(), 700, 280).arcs[0].path, /^M[\d.-]+,[\d.-]+A[\d.]+,[\d.]+,0,1,1,/);
});

test("a hidden slice leaves the donut, its total, and the shares of the others", () => {
	const all = slices([50, 30, 20]);
	const shown = donut(all, new Set(["s0"]), 700, 280);
	assert.equal(shown.total, 50);
	assert.deepEqual(
		shown.arcs.map((arc) => [arc.key, arc.share]),
		[
			["s1", 0.6],
			["s2", 0.4],
		],
	);
	assert.deepEqual(
		shown.legend.map((entry) => [entry.slice.label, entry.share, entry.hidden]),
		[
			["s0", null, true],
			["s1", 0.6, false],
			["s2", 0.4, false],
		],
	);
	assert.equal(shown.empty, null);
	const none = donut(all, new Set(["s0", "s1", "s2"]), 700, 280);
	assert.deepEqual([none.arcs, none.total], [[], 0]);
	// Every slice hidden is the legend's doing, and the legend undoes it; no slice at all has no legend to select in.
	assert.equal(none.empty, "all hidden");
	assert.equal(donut([], new Set(), 700, 280).empty, "no slices");
});

test("the total in the hole shrinks as it grows, and a share reads to a tenth of a percent", () => {
	// Short text grows a little past the base size, as getScaledFontSize scales it.
	assert.equal(donutTotalSize("123", 100, 60), 30);
	assert.ok(Math.abs(donutTotalSize("42", 100, 60) - 32.7) < 1e-9);
	assert.equal(donutTotalSize("19.09M", 100, 60), 30 * (1 - 3 * 0.09));
	assert.equal(donutTotalSize("1234567890123456", 100, 60), 9);
	assert.equal(donutTotalSize("12", 100, 20), 18);
	assert.equal(shareText(0.6, "en-US"), "60%");
	assert.equal(shareText(0.12345, "en-US"), "12.3%");
	assert.equal(shareText(0.0004, "en-US"), "<0.1%");
});

/** A signoz_query_dashboard_panel result for a list panel, as the server returns it. */
function listResult(signal: string, selectFields: string[], rows: unknown[], pagination?: Record<string, unknown>): ToolResult {
	const payload = {
		dashboard: { id: "d1", title: "Checkout overview" },
		panel: { id: "recent", title: "Recent errors", kind: "signoz/ListPanel", options: { selectFields: selectFields.map((name) => ({ name })) } },
		query: { start: 1796575980000, end: 1796579580000, requestType: "raw", compositeQuery: { queries: [{ type: "builder_query", spec: { name: "A", signal, limit: 25 } }] } },
		result: { status: "success", data: { type: "raw", data: { results: [{ queryName: "A", nextCursor: "", rows }] } } },
		...(pagination ? { pagination } : {}),
	};
	return { content: [{ type: "text", text: JSON.stringify(payload) }, { type: "text", text: "window queried: 1796575980000 to 1796579580000 (Unix ms)" }] };
}

function list(view: View): Extract<View, { kind: "list" }> {
	assert.equal(view.kind, "list");
	return view as Extract<View, { kind: "list" }>;
}

test("a saved logs list panel is a table of its saved columns, timestamp first, read from each row's maps", () => {
	const view = list(
		buildView(
			{},
			listResult(
				"logs",
				["service.name", "severity_text", "body"],
				[
					// SigNoz's raw log row: the record's own timestamp (nanoseconds) wins over the row's, as in the UI.
					{ timestamp: "2026-12-06T16:58:00.999Z", data: { timestamp: 1796576280123456789, body: { message: "card declined" }, severity_text: "ERROR", resources_string: { "service.name": "payment-svc" }, attributes_string: { "http.status_code": "402" } } },
					{ timestamp: "2026-12-06T16:57:00Z", data: { body: "plain text", severity_text: "WARN", resources_string: { "service.name": "cart-svc" } } },
				],
				{ hasMore: true, rowsReturned: 25, rowsShown: 2, limit: 25, nextOffset: 2 },
			),
		),
	);
	assert.equal(view.title, "Recent errors");
	assert.equal(view.context, "Checkout overview");
	assert.deepEqual(view.columns, ["timestamp", "service.name", "severity_text", "body"]);
	const utc = { locale: "en-US", timeZone: "UTC" };
	assert.deepEqual(
		view.rows.map((row) => row.map((cell) => listCellText(cell, utc))),
		[
			["2026-12-06 16:58:00.123", "payment-svc", "ERROR", "card declined"],
			["2026-12-06 16:57:00.000", "cart-svc", "WARN", "plain text"],
		],
	);
	assert.equal(listCellText(view.rows[0][0], { locale: "en-US", timeZone: "Asia/Kolkata" }), "2026-12-06 22:28:00.123");
	assert.equal(listRowsNote(view), "2 rows of the 25 SigNoz returned; the rest did not fit the result. More may exist: the panel's query asks for at most 25, and SigNoz has the rest from row 3.");
	assert.deepEqual(view.window, { startMs: 1796575980000, endMs: 1796579580000 });
});

test("a traces list writes an empty value as N/A and a duration in milliseconds, also past a second", () => {
	const view = list(buildView({}, listResult("traces", ["name", "duration_nano", "http_method"], [{ timestamp: "2026-12-06T16:58:00Z", data: { name: "POST /charge", duration_nano: 1_500_000_000, http_method: "" } }])));
	assert.deepEqual(
		view.rows[0].map((cell) => listCellText(cell, { timeZone: "UTC" })),
		["2026-12-06 16:58:00.000", "POST /charge", "1500.00ms", "N/A"],
	);
	assert.equal(listRowsNote(view), "1 row.");
});

test("a list panel that saves no columns shows every column its rows have; one with no rows is empty", () => {
	const view = list(buildView({}, listResult("logs", [], [{ data: { body: "a", severity_text: "INFO", attributes_string: { "k8s.pod.name": "web-1" } } }, { data: { body: "b", trace_id: "t1" } }])));
	assert.deepEqual(view.columns, ["body", "severity_text", "k8s.pod.name", "trace_id"]);
	assert.deepEqual(
		view.rows[1].map((cell) => listCellText(cell, {})),
		["b", "", "", "t1"],
	);
	assert.equal(buildView({}, listResult("logs", ["body"], [])).kind, "empty");

	// A field of the record wins over a map's child of the same name: a span's name is not its scope's.
	const span = list(buildView({}, listResult("traces", ["name", "service.name"], [{ data: { name: "POST /charge", scope: { name: "payment-lib" }, resources_string: { "service.name": "payment-svc" } } }])));
	assert.deepEqual(
		span.rows[0].map((cell) => listCellText(cell, {})),
		["POST /charge", "payment-svc"],
	);

	// A first row too long for the result is a preview, and the list says so.
	const preview = list(buildView({}, listResult("logs", [], [{ data: { id: "1", body: "a" } }], { hasMore: false, rowsReturned: 1, rowsShown: 1, limit: 25, firstRowOmittedFields: 60 })));
	assert.equal(listRowsNote(preview), "1 row. Row 1 is a preview: 60 of its fields did not fit the result.");
});

test("only the series SigNoz marked partial is marked in a bucket", () => {
	const view = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			const [first] = payload.result.data.data.results[0].aggregations[0].series;
			(first.values[first.values.length - 1] as { partial?: boolean }).partial = true;
		}),
	);
	const [panel] = view.panels;
	const last = panel.times.length - 1;
	assert.equal(panel.partial[last], true);
	assert.deepEqual(
		panel.series.map((series) => series.partial[last]),
		[true, false, false],
	);

	// A bucket SigNoz marked partial and gave no value has no point to mark.
	const [empty] = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			const [first] = payload.result.data.data.results[0].aggregations[0].series;
			Object.assign(first.values[first.values.length - 1], { value: null, partial: true });
		}),
	).panels;
	assert.equal(empty.partial[last], false);
	assert.deepEqual(
		empty.series.map((series) => series.partial[last]),
		[false, false, false],
	);
});

test("a host that hands over only structured content still gets the panel and its notes", () => {
	const { input, result } = load("17-panel-number");
	const blocks = result.content as { text: string }[];
	const structuredContent = { ...JSON.parse(blocks[0].text), notes: blocks.slice(1).map((block) => block.text) };
	const view = scalar(buildView(input, { structuredContent, content: [] }));

	assert.equal(view.title, "Errors");
	assert.deepEqual(view.window, { startMs: 1796575980000, endMs: 1796576580000 });
	assert.ok(view.notes.length > 0);
});

test("a failed panel call is titled with the panel that was asked for", () => {
	const view = buildView({ panel: "Errors" }, { isError: true, content: [{ type: "text", text: 'Parameter validation failed: "panel" ...' }] });

	assert.equal(view.kind, "error");
	assert.equal(view.title, "Errors");
});
