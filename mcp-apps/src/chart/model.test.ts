// The fixtures are results captured from a live SigNoz through the query tools
// and then sanitized: structure and values are as returned, names are synthetic.
// Each holds the query tool, the arguments sent to it, the JSON of the first
// result block, and the text of the blocks after it.
//
// The panel-* fixtures are results of signoz_render_panel for the dashboard in
// internal/handler/tools/testdata/render_panel_dashboard.json. The tool built
// each one; the SigNoz answer inside it is synthetic, in the captured shape.

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

import { MAX_PANELS, MAX_ROWS, MAX_SERIES_PER_PANEL, buildView, unitForExpression } from "./model.ts";
import type { ToolInput, ToolResult, View } from "./model.ts";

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
		input: fixture.tool === "signoz_render_panel" ? (fixture.arguments as ToolInput) : { queryTool: fixture.tool, queryArguments: fixture.arguments },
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

test("only a value aggregate over duration_nano reads as a duration", () => {
	for (const expression of ["p99(duration_nano)", "avg(duration_nano)", " P50( duration_nano ) ", "sum(duration_nano)"]) {
		assert.equal(unitForExpression(expression), "ns", expression);
	}
	for (const expression of ["count()", "count(duration_nano)", "rate(duration_nano)", "p99(http.server.duration)", "A / B", ""]) {
		assert.equal(unitForExpression(expression), "", expression);
	}
});

// signoz_render_panel: the saved panel decides the title, the unit, and the marks.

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
	assert.match(panel.remarks[0], /not stacked, so its 3 series are drawn as lines/);
});

test("a stack with a value below zero is drawn unstacked and says so", () => {
	const view = chart(withPanel("16-panel-area-chart-percent", (payload) => (payload.result.data.data.results[0].aggregations[0].series[0].values[0].value = -5)));
	const [panel] = view.panels;

	assert.equal(panel.stack, "none");
	assert.match(panel.remarks[0], /below zero/);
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

	const payload = JSON.parse((result.content as { text: string }[])[0].text);
	payload.query.compositeQuery.queries[0].spec.aggregations[0].expression = "p99(duration_nano)";
	assert.equal(scalar(buildView(input, { structuredContent: payload })).sections[0].columns[0].unit, "");
	delete payload.panel.options.formatting.unit;
	assert.equal(scalar(buildView(input, { structuredContent: payload })).sections[0].columns[0].unit, "ns");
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
