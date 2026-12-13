// Turns a signoz_render_chart call (its arguments and its result) into what the
// chart draws. Everything here is plain data in and plain data out, so it runs
// under `node --test` without a browser.
//
// The result is the SigNoz query-range envelope the query tools return as the
// first text block of their result:
//
//   data.type                                   "time_series" or "scalar"
//   data.meta.stepIntervals.<queryName>         seconds
//   data.warning.warnings[].message             only when SigNoz warns
//   data.data.results[].queryName               "" when SigNoz merged the queries into one table
//
// A time series result adds, per entry of results:
//
//   .aggregations[]                             null when nothing matched
//     .index, .alias
//     .series[].labels[]  {key: {name}, value}  absent without groupBy
//     .series[].values[]  {timestamp, value, partial?}   timestamp in Unix ms
//
// A scalar result adds, per entry of results:
//
//   .columns[]                                  null when nothing matched
//     .name                                     a group-by key, or __result, __result_0, ...
//     .queryName, .aggregationIndex
//     .columnType                               "group" or "aggregation"
//   .data[]                                     one array per row, one cell per column;
//                                               "n/a" where a merged table has no value
//
// Series and points arrive in no fixed order, and the result never repeats the
// aggregation expression, so names come from the call's arguments.
//
// signoz_render_panel returns that envelope inside an object that also names
// the saved panel and holds the request that ran:
//
//   dashboard.title
//   panel.title, panel.kind                     signoz/TimeSeriesPanel, ...
//   panel.options                               the panel's saved display options
//     .formatting.unit, .decimalPrecision, .columnUnits
//     .visualization.stackedBarChart, .stack
//   query                                       the query_range request
//   result                                      the envelope above

import type { Decimals, Unit } from "./format.ts";

export interface ToolInput {
	queryTool?: unknown;
	queryArguments?: unknown;
	title?: unknown;
	/** The panel signoz_render_panel was asked for: an id or a title. */
	panel?: unknown;
}

export interface ToolResult {
	content?: unknown;
	structuredContent?: unknown;
	isError?: unknown;
}

/** How a time series is marked: a line, a line over a filled area, or a bar per bucket. */
export type Mark = "line" | "area" | "bars";

/** Whether series share one baseline, stack on each other, or stack as shares of the bucket's total. */
export type Stack = "none" | "normal" | "percent";

export interface Series {
	/** Identity across panels: the same group has the same key in each. */
	key: string;
	label: string;
	/** One entry per Panel.times entry; null where the series has no bucket. */
	values: (number | null)[];
	/** Mean of the non-null values, used to rank series. */
	mean: number;
}

export interface Panel {
	id: string;
	title: string;
	unit: Unit;
	/** Decimal places the saved panel asks for, or null. */
	decimals: Decimals;
	mark: Mark;
	stack: Stack;
	/** What a reader should know about how this panel is drawn. */
	remarks: string[];
	/** Bucket width in seconds, when SigNoz reported one for the query. */
	stepSeconds: number | null;
	/** Group-by keys the series are split on, in label order. */
	groupKeys: string[];
	/** Bucket start times in Unix seconds, ascending. */
	times: number[];
	/** Buckets SigNoz marked as covering only part of their interval. */
	partial: boolean[];
	/** Ranked by mean, highest first. Capped percent charts combine the rest in the last band. */
	series: Series[];
	/** Series the query returned for this panel before the cut. */
	totalSeries: number;
}

export interface Column {
	label: string;
	/** A group-by key names the row; a value is what the query computed for it. */
	role: "group" | "value";
	unit: Unit;
	/** Decimal places the saved panel asks for, or null. */
	decimals: Decimals;
}

/** A group's name, a computed number, or null where the result has no value. */
export type Cell = string | number | null;

/**
 * How the rows of a scalar result read best: headline numbers, one bar per
 * row, or a table.
 */
export type Form = "stat" | "bars" | "table";

/** The rows one query returned, or every query's rows when SigNoz merged them. */
export interface Section {
	id: string;
	title: string;
	form: Form;
	columns: Column[];
	/** One cell per column, in the order SigNoz returned the rows, cut to MAX_ROWS. */
	rows: Cell[][];
	/** Rows the query returned before the cut. */
	totalRows: number;
}

/** The time a call covered, as far as its arguments say. */
export type Window = { startMs: number; endMs: number } | { last: string };

export type View =
	| {
			kind: "chart";
			title: string;
			panels: Panel[];
			/** Series keys in the order colors are assigned. */
			colorOrder: string[];
			/** Panels the result held beyond MAX_PANELS. */
			omittedPanels: number;
			/** The dashboard a saved panel belongs to. */
			context: string;
			/** What ran, for the Query disclosure. */
			details: string[];
			warnings: string[];
			notes: string[];
	  }
	| {
			kind: "scalar";
			title: string;
			sections: Section[];
			context: string;
			details: string[];
			/** Sections the result held beyond MAX_PANELS. */
			omittedSections: number;
			/** A scalar result carries no times, so the window comes from the arguments. */
			window: Window | null;
			warnings: string[];
			notes: string[];
	  }
	| { kind: "empty"; title: string; context: string; details: string[]; warnings: string[]; notes: string[] }
	| { kind: "error"; title: string; message: string }
	| { kind: "unsupported"; title: string; message: string };

/** A view with more panels than this is a wall of charts nobody reads. */
export const MAX_PANELS = 6;

/**
 * The aggregate tools accept limits up to 10,000 groups. Past a few dozen
 * lines a chart shows nothing and the canvas work stalls the frame, so each
 * panel keeps its highest series and says how many it left out.
 */
export const MAX_SERIES_PER_PANEL = 50;

/** Rows a section keeps. The aggregate tools return up to 10,000 groups. */
export const MAX_ROWS = 200;

/** Headline numbers one row can hold before a table reads better. */
export const MAX_STATS = 4;

const DEFAULT_TITLE = "SigNoz chart";
const EMPTY_LABEL = "(empty)";

type Json = Record<string, unknown>;

function isObject(value: unknown): value is Json {
	return typeof value === "object" && value !== null && !Array.isArray(value);
}

function asArray(value: unknown): unknown[] {
	return Array.isArray(value) ? value : [];
}

function asString(value: unknown): string {
	return typeof value === "string" ? value : "";
}

/** Text of every text block of a tool result, in order. */
function textBlocks(result: ToolResult): string[] {
	const blocks: string[] = [];
	for (const block of asArray(result.content)) {
		if (isObject(block) && block.type === "text" && typeof block.text === "string") {
			blocks.push(block.text);
		}
	}
	return blocks;
}

function parseJsonObject(text: string): Json | null {
	try {
		const parsed: unknown = JSON.parse(text);
		return isObject(parsed) ? parsed : null;
	} catch {
		return null;
	}
}

/** SigNoz sends numbers; a string is accepted in case a value arrives quoted. */
function toFiniteNumber(value: unknown): number | null {
	if (typeof value === "number") {
		return Number.isFinite(value) ? value : null;
	}
	if (typeof value === "string" && value.trim() !== "") {
		const parsed = Number(value);
		return Number.isFinite(parsed) ? parsed : null;
	}
	return null;
}

// The query handlers also accept arrays encoded as JSON strings.
function listArgument(value: unknown): unknown[] {
	if (typeof value !== "string") {
		return asArray(value);
	}
	if (!value.trimStart().startsWith("[")) {
		return [value];
	}
	try {
		return asArray(JSON.parse(value));
	} catch {
		return [];
	}
}

/**
 * Names for the panels of a call, keyed by queryName then aggregation index.
 * A name the arguments do not give is left out and the caller falls back to
 * the query name.
 */
function expressionsByQuery(input: ToolInput): Map<string, string[]> {
	const names = new Map<string, string[]>();
	const args = isObject(input.queryArguments) ? input.queryArguments : {};

	switch (input.queryTool) {
		case "signoz_aggregate_traces":
		case "signoz_aggregate_logs":
			names.set("A", listArgument(args.aggregations).map((item) => asString(item).trim()).filter(Boolean));
			break;
		case "signoz_query_metrics": {
			const metric = asString(args.metricName);
			const formula = asString(args.formula);
			if (formula === "") {
				names.set("A", [metric]);
				break;
			}
			names.set("A", [`A · ${metric}`]);
			for (const query of listArgument(args.formulaQueries)) {
				if (isObject(query) && typeof query.name === "string") {
					names.set(query.name, [`${query.name} · ${asString(query.metricName)}`]);
				}
			}
			// metrics_query.go assigns the first unused letter to the formula.
			const result = [..."ABCDEFGHIJKLMNOPQRSTUVWXYZ"].find((name) => !names.has(name));
			if (result) {
				names.set(result, [formula]);
			}
			break;
		}
		case "signoz_execute_builder_query": {
			const query = isObject(args.query) ? args.query : {};
			const composite = isObject(query.compositeQuery) ? query.compositeQuery : {};
			for (const entry of asArray(composite.queries)) {
				const spec = isObject(entry) && isObject(entry.spec) ? entry.spec : null;
				const name = spec ? asString(spec.name) : "";
				if (!spec || name === "") {
					continue;
				}
				const expression = asString(spec.expression);
				if (expression !== "") {
					names.set(name, [expression]);
					continue;
				}
				const aggregations = asArray(spec.aggregations).map((aggregation) => {
					if (!isObject(aggregation)) {
						return "";
					}
					return asString(aggregation.expression) || asString(aggregation.metricName);
				});
				names.set(name, aggregations);
			}
			break;
		}
	}
	return names;
}

/**
 * Span durations are nanoseconds in SigNoz, and a p99 of 6,300,000,000 on an
 * axis reads as nothing. No result carries a unit, so this recognizes the one
 * case the expression itself settles: a value aggregate over duration_nano.
 * count() and rate() over it are still plain numbers.
 */
export function unitForExpression(expression: string): Unit {
	return /^\s*(avg|min|max|sum|median|p\d{1,3})\(\s*duration_nano\s*\)\s*$/i.test(expression) ? "ns" : "";
}

interface RawSeries {
	labels: { key: string; value: string }[];
	points: Map<number, { value: number | null; partial: boolean }>;
	/** Set when several queries share one panel, so each series names its query. */
	label?: string;
	key?: string;
}

function readSeries(series: unknown): RawSeries | null {
	if (!isObject(series)) {
		return null;
	}
	const labels: RawSeries["labels"] = [];
	for (const label of asArray(series.labels)) {
		if (!isObject(label)) {
			continue;
		}
		const key = isObject(label.key) ? asString(label.key.name) : "";
		const value = label.value;
		labels.push({ key, value: value === null || value === undefined || value === "" ? EMPTY_LABEL : String(value) });
	}
	const points: RawSeries["points"] = new Map();
	for (const point of asArray(series.values)) {
		if (!isObject(point)) {
			continue;
		}
		const timestamp = toFiniteNumber(point.timestamp);
		if (timestamp === null) {
			continue;
		}
		points.set(timestamp, { value: toFiniteNumber(point.value), partial: point.partial === true });
	}
	return { labels, points };
}

function mean(points: RawSeries["points"]): number {
	let sum = 0;
	let count = 0;
	for (const { value } of points.values()) {
		if (value !== null) {
			sum += value;
			count += 1;
		}
	}
	return count === 0 ? Number.NEGATIVE_INFINITY : sum / count;
}

/** A grid longer than this is left as returned instead of filled. */
const MAX_GRID_BUCKETS = 5000;

/**
 * SigNoz leaves out a bucket that holds no data, so a sparse series arrives as
 * a few scattered points. Drawn as returned, a line would join them across the
 * missing buckets and claim values nobody measured. This puts the timestamps
 * (Unix ms, ascending) back on the query's regular grid so each missing bucket
 * is a gap. The width is the one SigNoz reported, or else the smallest spacing
 * seen; timestamps that do not sit on that grid are returned unchanged.
 */
function bucketGrid(ordered: number[], stepSeconds: number | null): number[] {
	if (ordered.length < 2) {
		return ordered;
	}
	let step = stepSeconds !== null && stepSeconds > 0 ? stepSeconds * 1000 : Number.POSITIVE_INFINITY;
	if (!Number.isFinite(step)) {
		for (let index = 1; index < ordered.length; index += 1) {
			step = Math.min(step, ordered[index] - ordered[index - 1]);
		}
	}
	const first = ordered[0];
	const buckets = (ordered[ordered.length - 1] - first) / step + 1;
	if (!Number.isInteger(buckets) || buckets > MAX_GRID_BUCKETS || buckets === ordered.length) {
		return ordered;
	}
	if (ordered.some((timestamp) => (timestamp - first) % step !== 0)) {
		return ordered;
	}
	return Array.from({ length: buckets }, (_, index) => first + index * step);
}

/** How a panel is drawn when nothing saved says otherwise: unstacked lines in the unit its expression implies. */
interface Drawing {
	unit?: Unit;
	decimals: Decimals;
	mark: Mark;
	stack: Stack;
	remarks: string[];
}

const PLAIN_DRAWING: Drawing = { decimals: null, mark: "line", stack: "none", remarks: [] };

function buildPanel(id: string, title: string, stepSeconds: number | null, rawSeries: RawSeries[], drawing: Drawing = PLAIN_DRAWING): Panel {
	const timestamps = new Set<number>();
	for (const series of rawSeries) {
		for (const timestamp of series.points.keys()) {
			timestamps.add(timestamp);
		}
	}
	const ordered = bucketGrid([...timestamps].sort((a, b) => a - b), stepSeconds);

	const groupKeys: string[] = [];
	for (const series of rawSeries) {
		for (const label of series.labels) {
			if (label.key !== "" && !groupKeys.includes(label.key)) {
				groupKeys.push(label.key);
			}
		}
	}

	// Rank sparse series before allocating a value for each bucket.
	const all = rawSeries.map((series) => {
		const label = series.label ?? (series.labels.length === 0 ? title : series.labels.map((entry) => entry.value).join(", "));
		// A label key keeps two groups apart when their values happen to match.
		const key = series.key ?? series.labels.map((entry) => `${entry.key}=${entry.value}`).join("\u0000");
		return { key, label, points: series.points, mean: mean(series.points) };
	});
	all.sort((a, b) => b.mean - a.mean || a.label.localeCompare(b.label));
	const shown = all.slice(0, MAX_SERIES_PER_PANEL);
	if (drawing.stack === "percent" && all.length > shown.length) {
		// Keep the denominator intact without building a grid for every omitted series.
		const rest = all.slice(shown.length - 1);
		const points: RawSeries["points"] = new Map();
		for (const series of rest) {
			for (const [timestamp, point] of series.points) {
				const sum = points.get(timestamp) ?? { value: null, partial: false };
				if (point.value !== null) {
					sum.value = (sum.value ?? 0) + point.value;
				}
				sum.partial ||= point.partial;
				points.set(timestamp, sum);
			}
		}
		shown[shown.length - 1] = { key: "other", label: `Other (${rest.length} series)`, points, mean: mean(points) };
	}
	const partial = ordered.map((timestamp) => shown.some((series) => series.points.get(timestamp)?.partial === true));

	return {
		id,
		title,
		unit: drawing.unit ?? unitForExpression(title),
		decimals: drawing.decimals,
		mark: drawing.mark,
		stack: drawing.stack,
		remarks: drawing.remarks,
		stepSeconds,
		groupKeys,
		times: ordered.map((timestamp) => timestamp / 1000),
		partial,
		series: shown.map(({ points, ...series }) => ({
			...series,
			values: ordered.map((timestamp) => points.get(timestamp)?.value ?? null),
		})),
		totalSeries: all.length,
	};
}

function resultWarnings(data: Json): string[] {
	const warning = isObject(data.warning) ? data.warning : null;
	if (!warning) {
		return [];
	}
	const messages = asArray(warning.warnings)
		.map((entry) => (isObject(entry) ? asString(entry.message) : ""))
		.filter((message) => message !== "");
	if (messages.length > 0) {
		return messages;
	}
	const summary = asString(warning.message);
	return summary === "" ? [] : [summary];
}

function defaultTitle(input: ToolInput, panels: Panel[]): string {
	if (panels.length === 1) {
		return panels[0].title;
	}
	const args = isObject(input.queryArguments) ? input.queryArguments : {};
	const metric = asString(args.formula) || asString(args.metricName);
	if (metric !== "") {
		return metric;
	}
	switch (input.queryTool) {
		case "signoz_aggregate_traces":
			return "Span statistics";
		case "signoz_aggregate_logs":
			return "Log statistics";
		default:
			return DEFAULT_TITLE;
	}
}

/** The note the query tools put after a result when they resolved the window themselves. */
const WINDOW_NOTE = /^window queried: .*\(Unix ms (\d+) to (\d+)\)$/;

/**
 * The window a call covered: the one the tool reported, or else what the
 * arguments say (the builder's bounds, or a tool's start and end or timeRange).
 */
function windowOf(input: ToolInput, notes: string[]): Window | null {
	for (const note of notes) {
		const match = WINDOW_NOTE.exec(note);
		if (match) {
			return { startMs: Number(match[1]), endMs: Number(match[2]) };
		}
	}
	const args = isObject(input.queryArguments) ? input.queryArguments : {};
	const bounds = input.queryTool === "signoz_execute_builder_query" && isObject(args.query) ? args.query : args;
	const instant = (value: unknown): number | null => {
		const number = toFiniteNumber(value);
		if (number !== null) {
			return number;
		}
		const parsed = typeof value === "string" ? Date.parse(value) : Number.NaN;
		return Number.isFinite(parsed) ? parsed : null;
	};
	const startMs = instant(bounds.start);
	if (startMs !== null) {
		// The tools read an omitted end as now, which this page cannot know.
		const endMs = instant(bounds.end);
		return endMs !== null && endMs > startMs ? { startMs, endMs } : null;
	}
	const last = asString(args.timeRange).trim();
	return last === "" ? null : { last };
}

const RESULT_COLUMN = /^__result(_\d+)?$/;

/** SigNoz checks the exact column key before the legacy query name. An empty entry explicitly removes the unit. */
function tableColumnUnit(units: Json, key: string): Unit | undefined {
	const resolved = Object.hasOwn(units, key) ? key : key.split(".", 1)[0];
	return Object.hasOwn(units, resolved) ? asString(units[resolved]) : undefined;
}

/**
 * Reads one entry of a scalar result. A value column is named after its
 * aggregation or formula where the arguments give one, then after a SQL alias,
 * then after its query.
 */
function buildSection(entry: Json, expressions: Map<string, string[]>, saved?: Saved): Section | null {
	const rawColumns = asArray(entry.columns).filter(isObject);
	if (rawColumns.length === 0) {
		return null;
	}
	const valuesPerQuery = new Map<string, number>();
	for (const column of rawColumns) {
		if (column.columnType === "aggregation") {
			const query = asString(column.queryName);
			valuesPerQuery.set(query, (valuesPerQuery.get(query) ?? 0) + 1);
		}
	}

	const columns: Column[] = rawColumns.map((column) => {
		const name = asString(column.name);
		if (column.columnType !== "aggregation") {
			return { label: name || "(unnamed)", role: "group", unit: "", decimals: null };
		}
		const query = asString(column.queryName);
		const index = toFiniteNumber(column.aggregationIndex) ?? 0;
		const named = expressions.get(query) ?? [];
		const expression = named[index] ?? "";
		// A saved legend without placeholders is the name its author gave the value.
		const spec = saved?.queries.get(query);
		const legend = spec?.legend ?? "";
		let label = legend !== "" && !legend.includes("{{") && (valuesPerQuery.get(query) ?? 0) === 1 ? legend : expression;
		if (label === "" && name !== "" && !RESULT_COLUMN.test(name)) {
			label = name;
		}
		if (label === "") {
			label = (valuesPerQuery.get(query) ?? 0) > 1 ? `${query} #${index + 1}` : query || "Value";
		}
		let unit = unitForExpression(expression || label);
		if (saved?.kind === TABLE_PANEL) {
			// A SQL alias is the column key. A builder alias changes only the header.
			const aggregation = spec?.aggregations[index];
			const expr = isObject(aggregation) ? asString(aggregation.expression) : "";
			const alias = isObject(aggregation) ? asString(aggregation.alias) : "";
			const multi = (spec?.aggregations.length ?? 0) > 1;
			const key = spec?.sql ? name : multi && expr ? `${query}.${expr}` : query;
			label = spec?.sql ? name : alias || (multi && expr) || label;
			unit = tableColumnUnit(saved.columnUnits, key) ?? unitForExpression(expr);
		} else if (saved) {
			unit = saved.unit ?? unit;
		}
		return { label, role: "value", unit, decimals: saved?.decimals ?? null };
	});
	// Two queries can compute the same expression; their query names tell them apart.
	const seen = new Map<string, number>();
	for (const column of columns) {
		seen.set(column.label, (seen.get(column.label) ?? 0) + 1);
	}
	columns.forEach((column, position) => {
		const query = asString(rawColumns[position].queryName);
		if (column.role === "value" && (seen.get(column.label) ?? 0) > 1 && query !== "") {
			column.label = `${column.label} (${query})`;
		}
	});

	const all = asArray(entry.data).filter(Array.isArray) as unknown[][];
	if (all.length === 0) {
		return null;
	}
	const rows = all.slice(0, MAX_ROWS).map((row) =>
		columns.map((column, position): Cell => {
			const cell = row[position];
			if (column.role === "value") {
				return toFiniteNumber(cell);
			}
			return cell === null || cell === undefined || cell === "" ? EMPTY_LABEL : String(cell);
		}),
	);

	const groups = columns.filter((column) => column.role === "group");
	const values = columns.filter((column) => column.role === "value");
	const valueAt = columns.findIndex((column) => column.role === "value");
	let form: Form = "table";
	if (saved?.kind === TABLE_PANEL) {
		// A table panel stays a table whatever its rows look like.
	} else if (groups.length === 0 && rows.length === 1 && values.length >= 1 && values.length <= MAX_STATS) {
		form = "stat";
	} else if (groups.length >= 1 && values.length === 1 && rows.every((row) => row[valueAt] === null || (row[valueAt] as number) >= 0)) {
		// Bars grow from one zero baseline, so a negative value goes to the table.
		form = "bars";
	}

	const queryName = asString(entry.queryName);
	let title = queryName;
	if (values.length === 1) {
		title = groups.length > 0 && form !== "table" ? `${values[0].label} by ${groups.map((group) => group.label).join(", ")}` : values[0].label;
	}
	return { id: queryName, title, form, columns, rows, totalRows: all.length };
}

function buildScalarView(call: ToolInput, requestedTitle: string, data: Json, warnings: string[], notes: string[], saved?: Saved): View {
	const source = saved ? saved.call : call;
	const expressions = expressionsByQuery(source);
	const context = saved?.dashboardTitle ?? "";
	const details = saved ? savedDetails(saved) : callDetails(call);
	const sections: Section[] = [];
	for (const entry of asArray(isObject(data.data) ? data.data.results : undefined)) {
		const section = isObject(entry) ? buildSection(entry, expressions, saved) : null;
		if (section) {
			sections.push(section);
		}
	}
	// Results come back in no fixed order (a formula's inputs can follow it).
	sections.sort((a, b) => a.id.localeCompare(b.id, undefined, { numeric: true }));

	const savedTitle = saved?.title ?? "";
	if (sections.length === 0) {
		return { kind: "empty", title: requestedTitle || savedTitle || defaultTitle(call, []), context, details, warnings, notes };
	}
	const shown = sections.slice(0, MAX_PANELS);
	return {
		kind: "scalar",
		title: requestedTitle || savedTitle || (shown.length === 1 && shown[0].title !== "" ? shown[0].title : defaultTitle(call, [])),
		sections: shown,
		context,
		details,
		omittedSections: sections.length - shown.length,
		window: windowOf(source, notes),
		warnings,
		notes,
	};
}

const TABLE_PANEL = "signoz/TablePanel";

/** What a saved panel adds to how its result is named and drawn. */
interface Saved {
	dashboardTitle: string;
	title: string;
	kind: string;
	/** An empty string explicitly requests plain numbers. */
	unit?: Unit;
	decimals: Decimals;
	columnUnits: Json;
	/** How an area chart panel stacks. */
	stack: Stack;
	stackedBars: boolean;
	/** Query metadata used to name series and resolve table columns. */
	queries: Map<string, { legend: string; sql: boolean; aggregations: unknown[] }>;
	/** The request that ran. */
	query: Json;
	/** That request as a signoz_execute_builder_query call, which names its series the same way. */
	call: ToolInput;
}

/** Reads a signoz_render_panel result: the saved panel and the envelope inside it. */
function readSaved(first: Json | null): { saved: Saved; envelope: Json } | null {
	if (!first || !isObject(first.panel) || !isObject(first.result)) {
		return null;
	}
	const panel = first.panel;
	const options = isObject(panel.options) ? panel.options : {};
	const formatting = isObject(options.formatting) ? options.formatting : {};
	const visualization = isObject(options.visualization) ? options.visualization : {};
	const query = isObject(first.query) ? first.query : {};

	const queries: Saved["queries"] = new Map();
	const composite = isObject(query.compositeQuery) ? query.compositeQuery : {};
	for (const entry of asArray(composite.queries)) {
		if (isObject(entry) && isObject(entry.spec) && asString(entry.spec.name) !== "") {
			const spec = entry.spec;
			queries.set(asString(spec.name), { legend: asString(spec.legend).trim(), sql: entry.type === "clickhouse_sql", aggregations: asArray(spec.aggregations) });
		}
	}
	const digits = toFiniteNumber(formatting.decimalPrecision);
	return {
		saved: {
			dashboardTitle: isObject(first.dashboard) ? asString(first.dashboard.title) : "",
			title: asString(panel.title).trim(),
			kind: asString(panel.kind),
			unit: typeof formatting.unit === "string" ? formatting.unit : undefined,
			decimals: formatting.decimalPrecision === "full" ? "full" : digits !== null && Number.isInteger(digits) && digits >= 0 && digits <= 15 ? digits : null,
			columnUnits: isObject(formatting.columnUnits) ? formatting.columnUnits : {},
			stack: visualization.stack === "normal" || visualization.stack === "percent" ? visualization.stack : "none",
			stackedBars: visualization.stackedBarChart === true,
			queries,
			query,
			call: { queryTool: "signoz_execute_builder_query", queryArguments: { query } },
		},
		envelope: first.result,
	};
}

function savedDetails(saved: Saved): string[] {
	return [`Dashboard: ${saved.dashboardTitle}`, `Panel: ${saved.title} (${saved.kind.replace("signoz/", "")})`, JSON.stringify(saved.query, null, 2)];
}

function callDetails(call: ToolInput): string[] {
	return typeof call.queryTool === "string" ? [call.queryTool, JSON.stringify(call.queryArguments ?? {}, null, 2)] : [];
}

/** A saved legend with each {{key}} replaced by the series' value for that key. */
function renderLegend(legend: string, labels: RawSeries["labels"]): string {
	return legend.replace(/\{\{\s*([^}]+?)\s*\}\}/g, (_match, key: string) => labels.find((label) => label.key === key)?.value ?? "").trim();
}

/**
 * A saved time series panel is one chart: SigNoz draws every query of a panel
 * on one pair of axes, so the series of all of them are merged here and each
 * is named after its query's legend or expression.
 */
function buildSavedChart(saved: Saved, data: Json, warnings: string[], notes: string[]): View {
	const expressions = expressionsByQuery(saved.call);
	const meta = isObject(data.meta) ? data.meta : {};
	const stepIntervals = isObject(meta.stepIntervals) ? meta.stepIntervals : {};

	const streams: { id: string; name: string; legend: string; step: number | null; series: RawSeries[] }[] = [];
	for (const entry of asArray(isObject(data.data) ? data.data.results : undefined)) {
		if (!isObject(entry)) {
			continue;
		}
		const queryName = asString(entry.queryName);
		const named = expressions.get(queryName) ?? [];
		const aggregations = asArray(entry.aggregations);
		for (const aggregation of aggregations) {
			if (!isObject(aggregation)) {
				continue;
			}
			const index = toFiniteNumber(aggregation.index) ?? 0;
			const series = asArray(aggregation.series)
				.map(readSeries)
				.filter((candidate): candidate is RawSeries => candidate !== null && candidate.points.size > 0);
			if (series.length === 0) {
				continue;
			}
			const expression = named[index] ?? "";
			streams.push({
				id: `${queryName}:${index}`,
				name: expression !== "" ? expression : aggregations.length > 1 ? `${queryName} #${index + 1}` : queryName || DEFAULT_TITLE,
				legend: saved.queries.get(queryName)?.legend ?? "",
				step: toFiniteNumber(stepIntervals[queryName]),
				series,
			});
		}
	}
	streams.sort((a, b) => a.id.localeCompare(b.id, undefined, { numeric: true }));

	const context = saved.dashboardTitle;
	const details = savedDetails(saved);
	const title = saved.title || streams[0]?.name || DEFAULT_TITLE;
	const all: RawSeries[] = [];
	let step: number | null = null;
	for (const stream of streams) {
		if (stream.step !== null) {
			step = step === null ? stream.step : Math.min(step, stream.step);
		}
		for (const series of stream.series) {
			const group = series.labels.map((label) => label.value).join(", ");
			let label = stream.legend !== "" ? renderLegend(stream.legend, series.labels) : "";
			if (label === "") {
				label = group === "" ? stream.name : streams.length > 1 ? `${stream.name}: ${group}` : group;
			}
			all.push({ ...series, label, key: [stream.id, ...series.labels.map((entry) => `${entry.key}=${entry.value}`)].join("\u0000") });
		}
	}

	const remarks: string[] = [];
	let mark: Mark = "line";
	let stack: Stack = "none";
	if (saved.kind === "signoz/AreaChartPanel") {
		mark = "area";
		stack = all.length > 1 || saved.stack === "percent" ? saved.stack : "none";
	} else if (saved.kind === "signoz/BarChartPanel") {
		if (saved.stackedBars || all.length <= 1) {
			mark = "bars";
			stack = saved.stackedBars && all.length > 1 ? "normal" : "none";
		} else {
			remarks.push(`This bar chart panel is not stacked, so its ${all.length} series are drawn as lines to keep each one readable.`);
		}
	}
	// A stack adds heights up from zero, which a value below zero has none of.
	if (stack !== "none" && all.some((series) => [...series.points.values()].some((point) => point.value !== null && point.value < 0))) {
		stack = "none";
		mark = mark === "bars" ? "line" : mark;
		remarks.push("Some values are below zero, so the series are drawn as they are, not stacked.");
	}

	if (all.length === 0) {
		return { kind: "empty", title, context, details, warnings, notes };
	}
	const unit = saved.unit ?? (streams.every((stream) => unitForExpression(stream.name) === "ns") ? "ns" : "");
	const panel = buildPanel("panel", title, step, all, { unit, decimals: saved.decimals, mark, stack, remarks });
	return { kind: "chart", title, panels: [panel], colorOrder: panel.series.map((series) => series.key), omittedPanels: 0, context, details, warnings, notes };
}

/** The title to show while the query is still running. */
export function pendingTitle(input: ToolInput | undefined): string {
	const title = input ? asString(input.title).trim() || asString(input.panel).trim() : "";
	return title === "" ? DEFAULT_TITLE : title;
}

/**
 * Builds the view for a finished call. It never throws: a result this code
 * cannot read becomes an "unsupported" view that says so, because the host
 * mounts the view for every call, including ones that failed.
 */
export function buildView(input: ToolInput | undefined, result: ToolResult): View {
	const call = input ?? {};
	const requestedTitle = asString(call.title).trim();
	const blocks = textBlocks(result);

	if (result.isError === true) {
		const message = blocks.join("\n\n").trim();
		return { kind: "error", title: pendingTitle(call), message: message || "The query failed without a message." };
	}

	const first = isObject(result.structuredContent) ? result.structuredContent : parseJsonObject(blocks[0] ?? "");
	const panelResult = readSaved(first);
	const saved = panelResult?.saved;
	const envelope = panelResult ? panelResult.envelope : first;
	const data = envelope && isObject(envelope.data) ? envelope.data : null;
	if (!data) {
		return { kind: "unsupported", title: saved?.title || pendingTitle(call), message: "This result holds no query data to chart." };
	}
	let notes = blocks.slice(1).map((note) => note.trim()).filter((note) => note !== "");
	if (notes.length === 0 && first) {
		// A host that hands over only structured content keeps the notes there.
		notes = asArray(first.notes).filter((note): note is string => typeof note === "string" && note.trim() !== "");
	}
	const warnings = resultWarnings(data);
	if (data.type === "scalar") {
		return buildScalarView(call, requestedTitle, data, warnings, notes, saved);
	}
	if (data.type !== "time_series") {
		return {
			kind: "unsupported",
			title: saved?.title || pendingTitle(call),
			message: `This result is ${asString(data.type) || "of an unknown type"}, and the chart draws time series and scalar results only.`,
		};
	}
	if (saved) {
		return buildSavedChart(saved, data, warnings, notes);
	}

	const details = callDetails(call);
	const expressions = expressionsByQuery(call);
	const meta = isObject(data.meta) ? data.meta : {};
	const stepIntervals = isObject(meta.stepIntervals) ? meta.stepIntervals : {};
	const results = asArray(isObject(data.data) ? data.data.results : undefined);

	const panels: { id: string; title: string; step: number | null; series: RawSeries[] }[] = [];
	for (const entry of results) {
		if (!isObject(entry)) {
			continue;
		}
		const queryName = asString(entry.queryName);
		const named = expressions.get(queryName) ?? [];
		const aggregations = asArray(entry.aggregations);
		for (const aggregation of aggregations) {
			if (!isObject(aggregation)) {
				continue;
			}
			const index = toFiniteNumber(aggregation.index) ?? 0;
			const rawSeries = asArray(aggregation.series)
				.map(readSeries)
				.filter((series): series is RawSeries => series !== null);
			const expression = named[index] ?? "";
			const title = expression !== "" ? expression : aggregations.length > 1 ? `${queryName} #${index + 1}` : queryName || DEFAULT_TITLE;
			if (rawSeries.some((series) => series.points.size > 0)) {
				panels.push({ id: `${queryName}:${index}`, title, step: toFiniteNumber(stepIntervals[queryName]), series: rawSeries });
			}
		}
	}
	// Results come back in no fixed order (a formula's inputs can follow it).
	panels.sort((a, b) => a.id.localeCompare(b.id, undefined, { numeric: true }));

	if (panels.length === 0) {
		return { kind: "empty", title: requestedTitle || defaultTitle(call, []), context: "", details, warnings, notes };
	}

	const shown = panels.slice(0, MAX_PANELS).map(({ id, title, step, series }) => buildPanel(id, title, step, series));
	const colorOrder: string[] = [];
	for (const panel of shown) {
		for (const series of panel.series) {
			if (!colorOrder.includes(series.key)) {
				colorOrder.push(series.key);
			}
		}
	}

	return {
		kind: "chart",
		title: requestedTitle || defaultTitle(call, shown),
		panels: shown,
		colorOrder,
		omittedPanels: panels.length - shown.length,
		context: "",
		details,
		warnings,
		notes,
	};
}
