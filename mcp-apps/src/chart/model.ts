// SigNoz can return series and points in any order. Timestamps use Unix milliseconds,
// while stepIntervals uses seconds. A saved panel wraps the query response in result.

import { convertUnit, formatExact, formatValue, formatWindow } from "./format.ts";
import type { Decimals, Locale, Unit } from "./format.ts";

export interface ToolInput {
	queryTool?: unknown;
	queryArguments?: unknown;
	title?: unknown;
	/** Panel ID or title. */
	panel?: unknown;
}

export interface ToolResult {
	content?: unknown;
	structuredContent?: unknown;
	isError?: unknown;
}

export type Mark = "line" | "area" | "bars";

/** Percent stacking uses each bucket's total. */
export type Stack = "none" | "normal" | "percent";

export type Interpolation = "linear" | "spline" | "step_before" | "step_after";

export type Fill = "none" | "solid" | "gradient";

/** Match chartAppearance in the SigNoz time series and area panels' utils/buildConfig.ts. */
export interface LineStyle {
	interpolation: Interpolation;
	dashed: boolean;
	points: boolean;
	fill: Fill;
	/** Fraction from 0 to 1. */
	opacity: number;
	/** Maximum gap to bridge, in seconds. */
	spans: "all" | number;
}

export interface Series {
	/** The same group shares a legend key across panels. */
	key: string;
	label: string;
	/** Aligned with Panel.times, with null for missing buckets. */
	values: (number | null)[];
	/** Mean of the non-null values, used to rank series. */
	mean: number;
	color: string | null;
	partial: boolean[];
}

export interface Threshold {
	/** In the panel's unit. */
	value: number;
	label: string;
	/** An empty string uses the default color. */
	color: string;
}

export type Comparison = "above" | "below" | "above_or_equal" | "below_or_equal" | "equal" | "not_equal";

export interface Paint {
	color: string;
	on: "text" | "background";
	comparison: Comparison;
	limit: number;
	/** The limit's unit, which may differ from the column's. */
	unit: Unit;
	/** Value converted to the limit's unit unless plain is set. */
	compared: number;
	/** SigNoz compares raw numbers when the limit has a unit but the value has no compatible one. */
	plain: boolean;
}

export interface Panel {
	id: string;
	title: string;
	unit: Unit;
	decimals: Decimals;
	mark: Mark;
	stack: Stack;
	/** Data notes survive a failed plot. */
	remarks: string[];
	/** Only show these notes when the plot renders. */
	drawingRemarks: string[];
	stepSeconds: number | null;
	groupKeys: string[];
	/** Bucket start times in Unix seconds, ascending. */
	times: number[];
	/** True if any displayed series marks the bucket partial. */
	partial: boolean[];
	// SigNoz's axis includes timestamps from all series, even omitted ones.
	// False marks a bucket added only to fill the query grid.
	occupied: boolean[];
	/** Ranked by mean, highest first. Capped percent charts combine the rest in the last band. */
	series: Series[];
	totalSeries: number;
	thresholds: Threshold[];
	/** null means straight lines with gaps at missing values. */
	line: LineStyle | null;
}

export interface Column {
	label: string;
	role: "group" | "value";
	unit: Unit;
	decimals: Decimals;
}

export type Cell = string | number | null;

export type Form = "stat" | "bars" | "table" | "donut";

/** A section can contain several queries when SigNoz merges their rows. */
export interface Section {
	id: string;
	title: string;
	form: Form;
	columns: Column[];
	/** Rows keep server order up to MAX_ROWS. */
	rows: Cell[][];
	totalRows: number;
	/** Thresholds align with rows and cells. */
	paints: (Paint | null)[][];
	/** Saved bar and slice colors align with rows and cells. */
	colors: (string | null)[][];
	remarks: string[];
	pie?: PieChart;
}

export interface PieSlice {
	/** SigNoz keys saved colors by the displayed slice name. */
	label: string;
	value: number;
	color: string | null;
	/** Legend order also determines the palette slot. */
	index: number;
}

export interface PieChart {
	slices: PieSlice[];
	unit: Unit;
	decimals: Decimals;
}

export type Window = { startMs: number; endMs: number } | { last: string };

export type View =
	| {
			kind: "chart";
			title: string;
			panels: Panel[];
			colorOrder: string[];
			omittedPanels: number;
			/** Dashboard title for saved panels. */
			context: string;
			/** Contents of the Query disclosure. */
			details: string[];
			warnings: string[];
			notes: string[];
			unread: Unread | null;
	  }
	| {
			kind: "scalar";
			title: string;
			sections: Section[];
			/** Extra values from a number panel appear only in the data table. */
			tables: Section[];
			context: string;
			details: string[];
			omittedSections: number;
			/** Scalar results omit timestamps, so use the reported or requested window. */
			window: Window | null;
			warnings: string[];
			notes: string[];
			unread: Unread | null;
	  }
	| {
			kind: "list";
			title: string;
			context: string;
			details: string[];
			window: Window | null;
			/** Timestamp first when present. */
			columns: string[];
			rows: ListCell[][];
			pagination: { hasMore: boolean; rowsReturned: number; rowsShown: number; limit: number; nextOffset: number; firstRowOmittedFields: number } | null;
			warnings: string[];
			notes: string[];
			unread: Unread | null;
	  }
	| { kind: "empty"; title: string; context: string; details: string[]; warnings: string[]; notes: string[]; unread: Unread | null }
	| { kind: "error"; title: string; message: string }
	| { kind: "unsupported"; title: string; message: string };

export const MAX_PANELS = 6;

// Aggregate tools allow up to 10,000 groups. Drawing them all can stall the iframe,
// so keep the highest-ranked series and report omissions.
export const MAX_SERIES_PER_PANEL = 50;

export const MAX_ROWS = 200;

export const MAX_STATS = 4;

/** Distinguish unreadable rows or series from a query that matched nothing. */
export interface Unread {
	count: number;
	of: "series" | "rows";
}

function unread(count: number, of: Unread["of"]): Unread | null {
	return count > 0 ? { count, of } : null;
}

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

// Query results omit aggregation expressions, so labels depend on the original arguments.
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

// Results have no units. Only value aggregates over duration_nano imply nanoseconds.
// Counts and rates stay unitless.
export function unitForExpression(expression: string): Unit {
	return /^\s*(avg|min|max|sum|median|p\d{1,3})\(\s*duration_nano\s*\)\s*$/i.test(expression) ? "ns" : "";
}

interface RawSeries {
	labels: { key: string; value: string }[];
	/** Original labels for matching SigNoz's saved color keys. */
	raw: [string, string][];
	/** An empty value and the literal "(empty)" display alike but identify different groups. */
	identity: string;
	/** Defer color lookup until after ranking and truncation. */
	color?: () => string | null;
	points: Map<number, { value: number | null; partial: boolean }>;
	/** Disambiguates queries sharing a panel. */
	label?: string;
	key?: string;
}

function readSeries(series: unknown): RawSeries | null {
	if (!isObject(series)) {
		return null;
	}
	const labels: RawSeries["labels"] = [];
	const raw: RawSeries["raw"] = [];
	const identity: string[] = [];
	for (const label of asArray(series.labels)) {
		if (!isObject(label)) {
			continue;
		}
		const key = isObject(label.key) ? asString(label.key.name) : "";
		const value = label.value;
		labels.push({ key, value: value === null || value === undefined || value === "" ? EMPTY_LABEL : String(value) });
		identity.push(`${key}=${JSON.stringify(value ?? null)}`);
		if (key !== "") {
			raw.push([key, String(value)]);
		}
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
		const value = toFiniteNumber(point.value);
		points.set(timestamp, { value, partial: value !== null && point.partial === true });
	}
	return { labels, raw, identity: identity.join("\u0000"), points };
}

// SigNoz sends values as [] or null for an empty series. A missing values field or a nonempty
// list without timestamps indicates an unreadable result.
function unreadSeries(series: unknown, read: RawSeries | null): boolean {
	if (read === null || !isObject(series)) {
		return true;
	}
	if (series.values === null || (Array.isArray(series.values) && series.values.length === 0)) {
		return false;
	}
	return read.points.size === 0;
}

function readListed(listed: unknown[]): { series: RawSeries[]; unread: number } {
	const series: RawSeries[] = [];
	let unread = 0;
	for (const entry of listed) {
		const read = readSeries(entry);
		if (unreadSeries(entry, read)) {
			unread += 1;
		} else {
			series.push(read as RawSeries);
		}
	}
	return { series, unread };
}

/** Without column metadata every row is unreadable. */
function unreadRows(entry: Json): number {
	const rows = asArray(entry.data);
	return asArray(entry.columns).some(isObject) ? rows.filter((row) => !Array.isArray(row)).length : rows.length;
}

export function unreadNote(unread: Unread): string {
	const one = unread.count === 1;
	const what = unread.of === "series" ? "series" : one ? "row" : "rows";
	return `${unread.count} ${what} of the result ${one ? "is" : "are"} not in a shape this view can read, so ${one ? "it is" : "they are"} not ${unread.of === "series" ? "drawn" : "shown"}. The tool result still has ${one ? "its" : "their"} data.`;
}

export function emptyMessage(view: Extract<View, { kind: "empty" }>): string {
	if (view.unread === null) {
		return "The query returned no data for this window.";
	}
	const one = view.unread.count === 1;
	const what = view.unread.of === "series" ? "series" : one ? "row" : "rows";
	return `SigNoz returned ${view.unread.count} ${what} that ${one ? "is" : "are"} not in a shape this view can read, so nothing is drawn. The tool result still has ${one ? "its" : "their"} data.`;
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

const MAX_GRID_BUCKETS = 5000;

// SigNoz omits empty buckets. Restore them on a regular grid (Unix ms) so lines can break
// at missing samples. Use the reported step or smallest spacing and retain irregular times.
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

interface Drawing {
	unit?: Unit;
	decimals: Decimals;
	mark: Mark;
	stack: Stack;
	remarks: string[];
	drawingRemarks: string[];
	thresholds: Threshold[];
	line: LineStyle | null;
}

const PLAIN_DRAWING: Drawing = { decimals: null, mark: "line", stack: "none", remarks: [], drawingRemarks: [], thresholds: [], line: null };

export type PlotFill = { kind: "none" } | { kind: "solid" | "gradient"; opacity: number; opaque: boolean };

export interface PlotSeries {
	/** The series' index in Panel.series. */
	index: number;
	/** uPlot breaks at null and draws through undefined. Stacks use cumulative heights. */
	values: (number | null | undefined)[];
	/** Bucket indices bridged by the line. */
	crossed: number[];
	/** Isolated values need dots because no line reaches them. Indices refer to plot x positions. */
	isolated: number[];
	path: Interpolation | "bars";
	dashed: boolean;
	points: boolean;
	fill: PlotFill;
}

export interface Plot {
	/** Bucket times plus synthetic breaks between adjacent buckets. */
	times: number[];
	/** Bucket index at each x, or -1 for a synthetic break. */
	buckets: number[];
	/** Inverse mapping from bucket to x index. */
	at: number[];
	/** Paint order, top band first in a stack. */
	series: PlotSeries[];
}

function reached(values: (number | null | undefined)[]): { crossed: boolean[]; isolated: number[] } {
	const crossed = values.map(() => false);
	const isolated: number[] = [];
	let last = -1;
	let segment: number[] = [];
	const close = (): void => {
		if (segment.length === 1) {
			isolated.push(segment[0]);
		}
		segment = [];
	};
	values.forEach((value, index) => {
		if (value === null) {
			close();
			last = -1;
		} else if (typeof value === "number") {
			if (last !== -1) {
				for (let between = last + 1; between < index; between += 1) {
					crossed[between] = true;
				}
			}
			segment.push(index);
			last = index;
		}
	});
	close();
	return { crossed, isolated };
}

// Keep Panel.series unchanged for tooltips, tables and means. For saved lines, match SigNoz's
// prepareAlignedData, stackSeries and applySpanGapsToAlignedData in that order. Stack missing
// values as zero and bridge grid-only buckets unless the saved duration forces a break.
export function plotPanel(panel: Panel, hidden: ReadonlySet<string> = new Set()): Plot {
	const stacked = panel.stack !== "none";
	const bars = panel.mark === "bars";
	const line = panel.line;
	const spans = line?.spans ?? "all";
	// uPlot paints in order. Reverse the stack so the highest mean sits on the baseline.
	const order = panel.series.map((_series, index) => (stacked ? panel.series.length - 1 - index : index));

	// Measure gaps between occupied timestamps. Adjacent buckets need a synthetic break when too far apart.
	const breaksAfter = panel.times.map(() => false);
	const broken = panel.times.map(() => false);
	if (line && spans !== "all") {
		let previous = -1;
		panel.occupied.forEach((occupied, bucket) => {
			if (!occupied) {
				return;
			}
			if (previous !== -1 && panel.times[bucket] - panel.times[previous] > spans) {
				breaksAfter[previous] = bucket === previous + 1;
				for (let empty = previous + 1; empty < bucket; empty += 1) {
					broken[empty] = true;
				}
			}
			previous = bucket;
		});
	}
	const times: number[] = [];
	const buckets: number[] = [];
	const at: number[] = [];
	panel.times.forEach((time, bucket) => {
		at.push(times.length);
		times.push(time);
		buckets.push(bucket);
		if (breaksAfter[bucket]) {
			times.push((time + panel.times[bucket + 1]) / 2);
			buckets.push(-1);
		}
	});

	const rows: (number | null | undefined)[][] = order.map(() => []);
	for (let bucket = 0; bucket < panel.times.length; bucket += 1) {
		let total = 0;
		for (const index of order) {
			if (!hidden.has(panel.series[index].key)) {
				total += panel.series[index].values[bucket] ?? 0;
			}
		}
		let running = 0;
		for (let position = order.length - 1; position >= 0; position -= 1) {
			const series = panel.series[order[position]];
			const value = series.values[bucket];
			let drawn: number | null | undefined;
			if (stacked && hidden.has(series.key)) {
				// Only stacks need to remove hidden values from the heights. uPlot hides other series directly.
				drawn = null;
			} else if (!line) {
				if (stacked) {
					running += panel.stack === "percent" ? (total === 0 ? 0 : ((value ?? 0) / total) * 100) : (value ?? 0);
				}
				drawn = value === null ? null : stacked ? running : value;
			} else if (!panel.occupied[bucket]) {
				drawn = broken[bucket] ? null : undefined;
			} else if (stacked) {
				running += panel.stack === "percent" ? (total === 0 ? 0 : ((value ?? 0) / total) * 100) : (value ?? 0);
				drawn = running;
			} else {
				// With a duration limit SigNoz disables uPlot gap spanning, so a missing value
				// at another series' timestamp breaks the line.
				drawn = value ?? (spans === "all" ? undefined : null);
			}
			rows[position].push(drawn);
			if (breaksAfter[bucket]) {
				rows[position].push(null);
			}
		}
	}

	// uPlot draws through undefined and clips only runs of nulls. Extend a break across
	// the whole missing interval so no line stubs remain.
	if (line && spans !== "all") {
		for (const row of rows) {
			for (let start = 0; start < row.length; ) {
				let end = start;
				let breaks = false;
				while (end < row.length && typeof row[end] !== "number") {
					breaks ||= row[end] === null;
					end += 1;
				}
				if (breaks) {
					row.fill(null, start, end);
				}
				start = end + 1;
			}
		}
	}

	let fill: PlotFill = { kind: "none" };
	if (line && line.fill !== "none") {
		// Overlapping areas need transparency to keep other lines visible.
		fill = { kind: line.fill, opacity: line.opacity, opaque: stacked };
	} else if (bars) {
		fill = { kind: "solid", opacity: 1, opaque: true };
	}
	return {
		times,
		buckets,
		at,
		series: order.map((index, position) => {
			const { crossed, isolated } = reached(rows[position]);
			return {
				index,
				values: rows[position],
				crossed: crossed.flatMap((flag, x) => (flag && buckets[x] !== -1 ? [buckets[x]] : [])),
				isolated: bars ? [] : isolated,
				path: bars ? "bars" : (line?.interpolation ?? "linear"),
				dashed: line?.dashed === true,
				points: line?.points === true,
				fill,
			};
		}),
	};
}

export interface PanelState {
	hidden: ReadonlySet<string>;
	zoom: Zoom | null;
}

const WHOLE: PanelState = { hidden: new Set(), zoom: null };

export function bridgeNote(panel: Panel, state: PanelState = WHOLE): string | null {
	const shown = shownBuckets(panel, state.zoom);
	if (shown === null) {
		return null;
	}
	const inside = (bucket: number): boolean => bucket >= shown.first && bucket <= shown.last;
	const shownSeries = plotPanel(panel, state.hidden).series.filter((series) => !state.hidden.has(panel.series[series.index].key));
	const crossed = new Set(shownSeries.flatMap((series) => series.crossed.filter(inside))).size;
	if (crossed === 0) {
		return null;
	}
	return `As the panel is saved, lines are drawn across ${crossed === 1 ? "a bucket" : `${crossed} buckets`} with no value. The tooltip and the data table leave ${crossed === 1 ? "it" : "them"} empty.`;
}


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

	// Rank before expanding sparse series to avoid allocating grids for omitted groups.
	const all = rawSeries.map((series) => {
		const label = series.label ?? (series.labels.length === 0 ? title : series.labels.map((entry) => entry.value).join(", "));
		const key = series.key ?? series.identity;
		return { key, label, points: series.points, mean: mean(series.points), color: series.color };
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
		shown[shown.length - 1] = { key: "other", label: `Other (${rest.length} series)`, points, mean: mean(points), color: undefined };
	}
	const partial = ordered.map((timestamp) => shown.some((series) => series.points.get(timestamp)?.partial === true));
	const times = ordered.map((timestamp) => timestamp / 1000);
	const occupied = ordered.map((timestamp) => timestamps.has(timestamp));

	const series = shown.map(({ points, color, ...entry }): Series => ({
		...entry,
		values: ordered.map((timestamp) => points.get(timestamp)?.value ?? null),
		partial: ordered.map((timestamp) => points.get(timestamp)?.partial === true),
		color: color?.() ?? null,
	}));

	return {
		id,
		title,
		unit: drawing.unit ?? unitForExpression(title),
		decimals: drawing.decimals,
		mark: drawing.mark,
		stack: drawing.stack,
		remarks: drawing.remarks,
		drawingRemarks: drawing.drawingRemarks,
		stepSeconds,
		groupKeys,
		times,
		partial,
		occupied,
		series,
		totalSeries: all.length,
		thresholds: drawing.thresholds,
		line: drawing.line,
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

/** Query tools add this note when they resolve the window themselves. */
const WINDOW_NOTE = /^window queried: .*\(Unix ms (\d+) to (\d+)\)$/;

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

function buildSection(entry: Json, expressions: Map<string, string[]>, saved?: Saved): Section | null {
	let rawColumns = asArray(entry.columns).filter(isObject);
	if (rawColumns.length === 0) {
		return null;
	}
	let all = asArray(entry.data).filter(Array.isArray) as unknown[][];
	// SigNoz ranks and colors only the first value column of a top list.
	let undrawn = 0;
	if (saved?.kind === TOP_LIST_PANEL) {
		const first = rawColumns.findIndex((column) => column.columnType === "aggregation");
		const keep = rawColumns.map((column, index) => column.columnType !== "aggregation" || index === first);
		undrawn = keep.filter((kept) => !kept).length;
		if (undrawn > 0) {
			rawColumns = rawColumns.filter((_, index) => keep[index]);
			all = all.map((row) => row.filter((_, index) => keep[index]));
		}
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
			const key = columnId(column, saved);
			label = spec?.sql ? name : alias || (multi && expr) || label;
			unit = tableColumnUnit(saved.columnUnits, key) ?? unitForExpression(expr);
		} else if (saved) {
			unit = saved.unit ?? unit;
		}
		return { label, role: "value", unit, decimals: saved?.decimals ?? null };
	});
	// Query names distinguish identical expressions.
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
		// Respect the saved table even when the rows would fit a stat or bar chart.
	} else if (groups.length === 0 && rows.length === 1 && values.length >= 1 && values.length <= MAX_STATS) {
		form = "stat";
	} else if (groups.length >= 1 && values.length === 1 && rows.every((row) => row[valueAt] === null || (row[valueAt] as number) >= 0)) {
		// The zero-baseline bars cannot represent negative values.
		form = "bars";
	}

	const queryName = asString(entry.queryName);
	let title = queryName;
	if (values.length === 1) {
		title = groups.length > 0 && form !== "table" ? `${values[0].label} by ${groups.map((group) => group.label).join(", ")}` : values[0].label;
	}

	const remarks: string[] = [];
	if (undrawn > 0) {
		remarks.push(`The panel shows its first value. ${undrawn === 1 ? "One other value of its query is" : `${undrawn} other values of its query are`} in the result and not drawn.`);
	}
	const rules = saved ? comparisonRules(saved, remarks) : [];
	const paints = rows.map((row) =>
		columns.map((column, position): Paint | null => {
			if (!saved || column.role !== "value" || rules.length === 0) {
				return null;
			}
			if (saved.kind !== TABLE_PANEL) {
				return paintFor(row[position] as number | null, column.unit, rules);
			}
			const id = columnId(rawColumns[position], saved);
			return paintFor(row[position] as number | null, column.unit, rules.filter((rule) => rule.column === id));
		}),
	);

	let colors: (string | null)[][] = rows.map(() => columns.map(() => null));
	if (saved?.kind === TOP_LIST_PANEL && saved.barColor !== "" && form === "bars") {
		colors = rows.map(() => columns.map((column) => (column.role === "value" ? saved.barColor : null)));
	} else if (saved?.kind === PIE_PANEL && saved.colors.size > 0) {
		// SigNoz includes the value column in slice color keys only for multi-value queries.
		const table = asString(rawColumns[0].queryName);
		const legend = asString(saved.queries.get(table)?.legend);
		colors = all.slice(0, MAX_ROWS).map((row) => {
			const labels: [string, string][] = [];
			rawColumns.forEach((column, position) => {
				if (column.columnType !== "aggregation" && asString(column.name) !== "" && row[position] !== null && row[position] !== undefined) {
					labels.push([asString(column.name), String(row[position])]);
				}
			});
			const group = rawColumns.flatMap((column, position) => (column.columnType !== "aggregation" && row[position] !== null && row[position] !== undefined ? [String(row[position])] : [])).join(", ");
			return columns.map((column, position): string | null => {
				if (column.role !== "value") {
					return null;
				}
				const name = signozColumnName(rawColumns[position], saved);
				const slice = values.length > 1 ? (group === "" ? name : `${group} · ${name}`) : signozBaseLabel(labels, table, legend);
				return slice === null ? null : (saved.colors.get(slice) ?? null);
			});
		});
	}
	return { id: queryName, title, form, columns, rows, totalRows: all.length, paints, colors, remarks };
}

function buildScalarView(call: ToolInput, requestedTitle: string, data: Json, warnings: string[], notes: string[], saved?: Saved): View {
	const source = saved ? saved.call : call;
	const expressions = expressionsByQuery(source);
	const context = saved?.dashboardTitle ?? "";
	const details = saved ? savedDetails(saved) : callDetails(call);
	const entries = asArray(isObject(data.data) ? data.data.results : undefined).filter(isObject);
	const unreadable = unread(
		entries.reduce((sum, entry) => sum + unreadRows(entry), 0),
		"rows",
	);
	const built = entries.map((entry) => ({ entry, section: buildSection(entry, expressions, saved) }));
	const sections = built.flatMap(({ section }) => (section ? [section] : []));
	// Results come back in no fixed order (a formula's inputs can follow it).
	sections.sort((a, b) => a.id.localeCompare(b.id, undefined, { numeric: true }));

	const savedTitle = saved?.title ?? "";
	if (saved?.kind === PIE_PANEL) {
		const { slices, dropped } = pieSlices(entries, saved);
		const remarks: string[] = [];
		if (slices.length === 0) {
			remarks.push("No value of the result is above zero, so there is no pie to draw, as in SigNoz. The data table has the values.");
		} else if (dropped > 0) {
			remarks.push(`${dropped === 1 ? "One value of the result is" : `${dropped} values of the result are`} zero, below zero, or not a number, so ${dropped === 1 ? "it is" : "they are"} not a slice, as in SigNoz. The data table has ${dropped === 1 ? "it" : "them"}.`);
		}
		if (sections.length === 0 && slices.length === 0) {
			return { kind: "empty", title: requestedTitle || savedTitle || defaultTitle(call, []), context, details, warnings, notes, unread: unreadable };
		}
		const pie: Section = { id: "pie", title: requestedTitle || savedTitle, form: "donut", columns: [], rows: [], totalRows: slices.length, paints: [], colors: [], remarks, pie: { slices, unit: saved.unit ?? "", decimals: saved.decimals } };
		return { kind: "scalar", title: requestedTitle || savedTitle || defaultTitle(call, []), sections: [pie], tables: sections, context, details, omittedSections: 0, window: windowOf(source, notes), warnings, notes, unread: unreadable };
	}
	const number = saved?.kind === NUMBER_PANEL ? numberSection(built, saved) : null;
	if (sections.length === 0 || (saved?.kind === NUMBER_PANEL && number === null)) {
		return { kind: "empty", title: requestedTitle || savedTitle || defaultTitle(call, []), context, details, warnings, notes, unread: unreadable };
	}
	const shown = number ? [number.section] : sections.slice(0, MAX_PANELS);
	// Number panels apply thresholds only to the headline value.
	const tables = number && number.values > 1 ? sections.map((section) => ({ ...section, paints: section.paints.map((row) => row.map(() => null)) })) : [];
	return {
		kind: "scalar",
		title: requestedTitle || savedTitle || (shown.length === 1 && shown[0].title !== "" ? shown[0].title : defaultTitle(call, [])),
		sections: shown,
		tables,
		context,
		details,
		omittedSections: number ? 0 : sections.length - shown.length,
		window: windowOf(source, notes),
		warnings,
		notes,
		unread: unreadable,
	};
}

// Match PieChartPanel/prepareData.ts. Use all rows in server order, even beyond the table cap.
// Each positive finite value becomes a slice whose name determines its saved color.
export function pieSlices(entries: Json[], saved: Saved): { slices: PieSlice[]; dropped: number } {
	const slices: PieSlice[] = [];
	let dropped = 0;
	for (const entry of entries) {
		const columns = asArray(entry.columns).filter(isObject);
		const values = columns.map((column, position) => ({ column, position })).filter(({ column }) => column.columnType === "aggregation");
		if (values.length === 0) {
			continue;
		}
		const table = asString(entry.queryName);
		const legend = asString(saved.queries.get(table)?.legend);
		for (const row of asArray(entry.data).filter(Array.isArray) as unknown[][]) {
			const labels: [string, string][] = [];
			columns.forEach((column, position) => {
				if (column.columnType !== "aggregation" && row[position] !== null && row[position] !== undefined) {
					labels.push([asString(column.name), String(row[position])]);
				}
			});
			const group = labels.map(([, value]) => value).join(", ");
			for (const { column, position } of values) {
				const name = signozColumnName(column, saved);
				const label = values.length > 1 ? (group === "" ? name : `${group} · ${name}`) : (signozBaseLabel(labels, table, legend) ?? (group || table));
				const value = Number(row[position]);
				if (!Number.isFinite(value) || value <= 0) {
					dropped += 1;
					continue;
				}
				slices.push({ label, value, color: saved.colors.get(label) ?? null, index: slices.length });
			}
		}
	}
	return { slices, dropped };
}

const PIE_MIN_SHARE = 0.01;
const PIE_MAX_SLICES = 15;
/** SigNoz's groupPieSlices keeps a lone small slice under its own name. */
const PIE_MIN_OTHER = 2;
const PIE_LABEL_SHARE = 0.03;
const PIE_LABEL_LENGTH = 15;
// Gaps use radians and the hole is a fraction of the radius.
const PIE_PAD = 0.01;
const PIE_HOLE = 0.6;
const PIE_LABEL_RADIUS = 1.3;
const PIE_LABEL_HEIGHT = 22;
/** Allow for label width as well as the two lines of height in SigNoz's geometry.ts. */
const PIE_LABEL_WIDTH = 76;
/** Estimated character width for collision checks at 10 px. */
const PIE_LABEL_CHAR = 5.5;

export interface DonutArc {
	/** Folded slices share the key "Other". */
	key: string;
	/** The displayed name includes the folded count. */
	name: string;
	value: number;
	/** Fraction of the visible total. */
	share: number;
	color: string | null;
	/** Original palette slot, or null for Other. */
	index: number | null;
	/** The slices folded into Other, largest first. */
	members: PieSlice[];
	/** Radians clockwise from 12 o'clock, before the gap between slices. */
	start: number;
	end: number;
	path: string;
	label: { text: string; x: number; y: number; line: [number, number, number, number, number, number]; anchor: "start" | "end" } | null;
}

export interface Donut {
	arcs: DonutArc[];
	total: number;
	radius: number;
	inner: number;
	/** Legend order stays fixed when slices are hidden or folded. */
	legend: { slice: PieSlice; share: number | null; hidden: boolean; folded: boolean }[];
	/** Only "all hidden" keeps a legend so the reader can restore slices. */
	empty: "no slices" | "all hidden" | null;
}

// Follow SigNoz's groupPieSlices and compareSlices. Exclude hidden slices before computing
// shares and grouping small slices. Draw largest first and Other last.
export function donut(slices: PieSlice[], hidden: ReadonlySet<string>, width: number, height: number): Donut {
	const shown = slices.filter((slice) => !hidden.has(slice.label));
	const total = shown.reduce((sum, slice) => sum + slice.value, 0);
	const sorted = [...shown].sort((a, b) => b.value - a.value);
	const above = sorted.filter((slice) => slice.value / total > PIE_MIN_SHARE).length;
	const kept = Math.min(above || PIE_MAX_SLICES - 1, PIE_MAX_SLICES - 1);
	const folded = sorted.slice(kept).length >= PIE_MIN_OTHER ? sorted.slice(kept) : [];
	const groups: Omit<DonutArc, "start" | "end" | "path" | "label">[] = shown
		.filter((slice) => !folded.includes(slice))
		.map((slice) => ({ key: slice.label, name: slice.label, value: slice.value, share: total > 0 ? slice.value / total : 0, color: slice.color, index: slice.index, members: [] }));
	if (folded.length > 0) {
		const value = folded.reduce((sum, slice) => sum + slice.value, 0);
		groups.push({ key: "Other", name: `Other (${folded.length})`, value, share: total > 0 ? value / total : 0, color: null, index: null, members: folded });
	}
	groups.sort((a, b) => Number(a.index === null) - Number(b.index === null) || b.value - a.value);

	const radius = Math.max(0, Math.min((height / 2 - PIE_LABEL_HEIGHT) / PIE_LABEL_RADIUS, (width / 2 - PIE_LABEL_WIDTH) / PIE_LABEL_RADIUS));
	const inner = radius * PIE_HOLE;
	// As in d3.pie, reserve the gaps before dividing the circle by value.
	const pad = Math.min((2 * Math.PI) / Math.max(1, groups.length), PIE_PAD);
	const scale = total > 0 ? (2 * Math.PI - groups.length * pad) / total : 0;
	let at = 0;
	const point = (angle: number, r: number): [number, number] => [Math.sin(angle) * r, -Math.cos(angle) * r];
	const round = (value: number): number => Math.round(value * 100) / 100;
	const arcs = groups.map((group): DonutArc => {
		const start = at;
		const end = at + group.value * scale + pad;
		at = end;
		const [a0, a1] = [start + pad / 2, end - pad / 2];
		const large = a1 - a0 > Math.PI ? 1 : 0;
		const [ox0, oy0] = point(a0, radius);
		const [ox1, oy1] = point(a1, radius);
		const [ix1, iy1] = point(a1, inner);
		const [ix0, iy0] = point(a0, inner);
		const path = `M${round(ox0)},${round(oy0)}A${round(radius)},${round(radius)},0,${large},1,${round(ox1)},${round(oy1)}L${round(ix1)},${round(iy1)}A${round(inner)},${round(inner)},0,${large},0,${round(ix0)},${round(iy0)}Z`;
		let label: DonutArc["label"] = null;
		if (group.share > PIE_LABEL_SHARE) {
			const middle = (start + end) / 2;
			const [cx, cy] = point(middle, (radius + inner) / 2);
			const [lx, ly] = point(middle, radius * 1.1);
			const [tx, ty] = point(middle, radius * PIE_LABEL_RADIUS);
			const text = group.name.length > PIE_LABEL_LENGTH ? `${group.name.slice(0, 12)}...` : group.name;
			label = { text, x: round(tx), y: round(ty), line: [round(cx), round(cy), round(lx), round(ly), round(tx), round(ty)], anchor: Math.sin(middle) > 0 ? "start" : "end" };
		}
		return { ...group, start, end, path, label };
	});

	// The legend retains every value, so skip overlapping labels.
	const placed: [number, number, number, number][] = [];
	for (const arc of arcs) {
		if (!arc.label) {
			continue;
		}
		const wide = Math.min(arc.label.text.length, PIE_LABEL_LENGTH) * PIE_LABEL_CHAR;
		const box: [number, number, number, number] = [arc.label.anchor === "start" ? arc.label.x : arc.label.x - wide, arc.label.y - 13, wide, 26];
		if (placed.some(([x, y, w, h]) => box[0] < x + w && x < box[0] + box[2] && box[1] < y + h && y < box[1] + box[3])) {
			arc.label = null;
			continue;
		}
		placed.push(box);
	}

	const legend = slices.map((slice) => ({ slice, share: hidden.has(slice.label) || total <= 0 ? null : slice.value / total, hidden: hidden.has(slice.label), folded: folded.includes(slice) }));
	const empty = slices.length === 0 ? "no slices" : arcs.length === 0 ? "all hidden" : null;
	return { arcs, total, radius, inner, legend, empty };
}

/** Match SigNoz's getScaledFontSize while keeping the total inside the hole. */
export function donutTotalSize(text: string, radius: number, inner: number): number {
	const base = radius * 0.3;
	if (text === "") {
		return base;
	}
	return Math.min(base * Math.max(0.3, 1 - (text.length - 3) * 0.09), inner * 0.9);
}

export function shareText(share: number, locale?: string): string {
	if (share > 0 && share < 0.001) {
		return "<0.1%";
	}
	return new Intl.NumberFormat(locale, { style: "percent", maximumFractionDigits: 1 }).format(share);
}

// Match NumberPanel/prepareData.ts in server order. Try the first row's first value column
// (or first cell) in each result. Number(null) is zero, and a nonfinite value skips that result.
function numberSection(built: { entry: Json; section: Section | null }[], saved: Saved): { section: Section; values: number } | null {
	let values = 0;
	let cut = false;
	for (const { entry, section } of built) {
		const columns = asArray(entry.columns).filter(isObject);
		const width = Math.max(1, columns.filter((column) => column.columnType === "aggregation").length);
		values += asArray(entry.data).filter(Array.isArray).length * width;
		cut ||= section !== null && section.totalRows > section.rows.length;
	}
	for (const { entry, section } of built) {
		const rows = asArray(entry.data);
		if (rows.length === 0) {
			continue;
		}
		const row = Array.isArray(rows[0]) ? rows[0] : [];
		const at = Math.max(0, asArray(entry.columns).findIndex((column) => isObject(column) && column.columnType === "aggregation"));
		const raw = row[at];
		const value = Number(raw);
		if (!section || !Number.isFinite(value)) {
			continue;
		}
		const shown = section.columns[at];
		const groups = section.columns.flatMap((column, position) => (column.role === "group" ? [String(section.rows[0][position])] : []));
		const column: Column = {
			...shown,
			role: "value",
			label: groups.length > 0 ? `${shown.label} (${groups.join(", ")})` : shown.label,
			unit: shown.role === "value" ? shown.unit : (saved.unit ?? ""),
		};
		const remarks: string[] = [];
		// The section already says when a saved comparison is unknown.
		const paint = paintFor(value, column.unit, comparisonRules(saved, shown.role === "value" ? [] : remarks));
		if (raw === null || (typeof raw === "string" && raw.trim() === "")) {
			remarks.push("The first value of the result is empty, which the SigNoz dashboard shows as 0.");
		}
		if (values > 1) {
			const table = cut ? `the first ${MAX_ROWS} rows of each query` : "the others";
			remarks.push(`The result holds ${values} values. A number panel shows only the first, as in SigNoz; the data table has ${table}.`);
		}
		return {
			section: { id: section.id, title: column.label, form: "stat", columns: [column], rows: [[value]], totalRows: 1, paints: [[paint]], colors: [[null]], remarks: [...section.remarks, ...remarks] },
			values,
		};
	}
	return null;
}

const TABLE_PANEL = "signoz/TablePanel";
const LIST_PANEL = "signoz/ListPanel";
const NUMBER_PANEL = "signoz/NumberPanel";
const TOP_LIST_PANEL = "signoz/TopListPanel";
const PIE_PANEL = "signoz/PieChartPanel";
const TIME_SERIES_PANEL = "signoz/TimeSeriesPanel";
const AREA_PANEL = "signoz/AreaChartPanel";

const INTERPOLATIONS: readonly Interpolation[] = ["linear", "spline", "step_before", "step_after"];

/** Match SigNoz's default in lib/uPlotV2/utils/fillOpacity.ts. */
export const DEFAULT_FILL_OPACITY = 0x70 / 255;

const SECONDS_PER: Record<string, number> = { y: 31_536_000, M: 2_592_000, w: 604_800, d: 86_400, h: 3_600, m: 60, s: 1, ms: 0.001 };

// SigNoz's resolveSpanGaps uses Grafana rangeUtil (@grafana/data 11.6.15), then numeric seconds.
// It reads 1h30m as one hour and 15.5 as 15 seconds. Where Grafana throws ("5x"), this view
// bridges all gaps instead of losing the chart.
export function durationSeconds(text: string): number | null {
	const isLast = !text.startsWith("+");
	const range = text.includes("now") ? text : `${isLast ? "now-" : "now"}${text}`;
	const timeSpan = text.startsWith("$") || text.startsWith("+$") || /^now([-+])(\d+)(\w)/.test(range);
	let seconds = Number(text);
	if (timeSpan) {
		if (Number(text)) {
			seconds = Number.parseInt(text, 10);
		} else {
			const match = /(-?\d+(?:\.\d+)?)(ms|[Mwdhmsy])/.exec(text);
			seconds = match ? SECONDS_PER[match[2]] * Number.parseInt(match[1], 10) : Number.NaN;
		}
	}
	return Number.isFinite(seconds) && seconds > 0 ? seconds : null;
}

/** Defaults follow resolvers.ts and enumMaps.ts in SigNoz's Panels/utils/chartAppearance. */
function readLineStyle(kind: string, options: Json, remarks: string[]): LineStyle | null {
	if (kind !== TIME_SERIES_PANEL && kind !== AREA_PANEL) {
		return null;
	}
	const appearance = isObject(options.chartAppearance) ? options.chartAppearance : {};
	const interpolation = INTERPOLATIONS.find((candidate) => candidate === appearance.lineInterpolation) ?? "spline";
	let fill: Fill = appearance.fillMode === "solid" || appearance.fillMode === "gradient" ? appearance.fillMode : "none";
	if (kind === AREA_PANEL && fill === "none") {
		// AREA_FILL_MODE_MAP has no unfilled option.
		fill = "solid";
	}
	const saved = kind === AREA_PANEL ? toFiniteNumber(appearance.fillOpacity) : null;
	let spans: LineStyle["spans"] = "all";
	const gaps = isObject(appearance.spanGaps) ? appearance.spanGaps : {};
	const limit = asString(gaps.fillLessThan);
	if (gaps.fillOnlyBelow !== false && limit !== "") {
		const seconds = durationSeconds(limit);
		if (seconds === null) {
			remarks.push(`The panel saves "${limit.slice(0, 40)}" as its longest gap to draw a line across, which is not a duration, so lines are drawn across every gap.`);
		} else {
			spans = seconds;
		}
	}
	return {
		interpolation,
		dashed: appearance.lineStyle === "dashed",
		points: appearance.showPoints === true,
		fill,
		opacity: saved === null ? DEFAULT_FILL_OPACITY : Math.min(1, Math.max(0, saved)),
		spans,
	};
}

interface Saved {
	dashboardTitle: string;
	title: string;
	kind: string;
	/** An empty string explicitly requests plain numbers. */
	unit?: Unit;
	decimals: Decimals;
	columnUnits: Json;
	stack: Stack;
	stackedBars: boolean;
	queries: Map<string, { legend: string; sql: boolean; aggregations: unknown[] }>;
	/** Only builder queries count toward SigNoz's series naming rules. */
	builders: Json[];
	/** Keys use the SigNoz UI's series names. */
	colors: Map<string, string>;
	thresholds: Json[];
	barColor: string;
	line: LineStyle | null;
	lineRemarks: string[];
	selectFields: string[];
	query: Json;
	/** Reuse builder-query naming for the saved request. */
	call: ToolInput;
}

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
	const builders: Json[] = [];
	const composite = isObject(query.compositeQuery) ? query.compositeQuery : {};
	for (const entry of asArray(composite.queries)) {
		if (!isObject(entry) || !isObject(entry.spec)) {
			continue;
		}
		const spec = entry.spec;
		if (asString(spec.name) !== "") {
			queries.set(asString(spec.name), { legend: asString(spec.legend).trim(), sql: entry.type === "clickhouse_sql", aggregations: asArray(spec.aggregations) });
		}
		if (entry.type === "builder_query" || entry.type === "builder_ai_query") {
			builders.push(spec);
		}
	}
	const colors = new Map<string, string>();
	const customColors = isObject(options.legend) && isObject(options.legend.customColors) ? options.legend.customColors : {};
	for (const [label, color] of Object.entries(customColors)) {
		if (typeof color === "string" && color.trim() !== "") {
			colors.set(label, color.trim());
		}
	}
	const digits = toFiniteNumber(formatting.decimalPrecision);
	const lineRemarks: string[] = [];
	const line = readLineStyle(asString(panel.kind), options, lineRemarks);
	return {
		saved: {
			dashboardTitle: isObject(first.dashboard) ? asString(first.dashboard.title) : "",
			title: asString(panel.title).trim(),
			kind: asString(panel.kind),
			line,
			lineRemarks,
			unit: typeof formatting.unit === "string" ? formatting.unit : undefined,
			decimals: formatting.decimalPrecision === "full" ? "full" : digits !== null && Number.isInteger(digits) && digits >= 0 && digits <= 15 ? digits : null,
			columnUnits: isObject(formatting.columnUnits) ? formatting.columnUnits : {},
			stack: visualization.stack === "normal" || visualization.stack === "percent" ? visualization.stack : "none",
			stackedBars: visualization.stackedBarChart === true,
			queries,
			builders,
			colors,
			thresholds: asArray(options.thresholds).filter(isObject),
			barColor: isObject(options.appearance) ? asString(options.appearance.barColor).trim() : "",
			selectFields: asArray(options.selectFields).flatMap((field) => (isObject(field) && asString(field.name) !== "" ? [asString(field.name)] : [])),
			query,
			call: { queryTool: "signoz_execute_builder_query", queryArguments: { query } },
		},
		envelope: first.result,
	};
}

// Replacement patterns such as "$'" can repeatedly expand a legend. Abandon the saved
// color lookup when a legend, replacement or intermediate name exceeds this limit.
const NAME_LIMIT = 1024;

/** Match String.replace's $$, $&, $` and $' substitutions without constructing an unbounded name. */
function fillPlaceholder(name: string, placeholder: string, value: string): string | null {
	const at = name.indexOf(placeholder);
	if (at === -1) {
		return name;
	}
	if (value.length > NAME_LIMIT) {
		return null;
	}
	const before = name.slice(0, at);
	const after = name.slice(at + placeholder.length);
	let filled = before;
	for (let index = 0; index < value.length; index += 1) {
		const next = value[index + 1];
		if (value[index] === "$" && (next === "$" || next === "&" || next === "`" || next === "'")) {
			filled += next === "$" ? "$" : next === "&" ? placeholder : next === "`" ? before : after;
			index += 1;
		} else {
			filled += value[index];
		}
		if (filled.length + after.length > NAME_LIMIT) {
			return null;
		}
	}
	return filled + after;
}

// Saved colors use the exact output of SigNoz's getLabelName, including its missing-key behavior.
// The view's shorter labels cannot be used for this lookup.
function signozBaseLabel(labels: [string, string][], queryName: string, legend: string): string | null {
	// Match the UI's plain object. Duplicate keys keep their first position and last value,
	// and assigning a string to __proto__ adds no own property.
	const record = new Map(labels.filter(([key]) => key !== "__proto__"));
	if (record.size === 0 && legend === "") {
		return queryName;
	}
	if (legend !== "") {
		if (legend.length > NAME_LIMIT) {
			return null;
		}
		let name: string | null = legend;
		for (const part of legend.split("{{")) {
			const key = part.split("}}")[0];
			if (part === "") {
				continue;
			}
			// A missing key resolves to an inherited property or "undefined" in the UI.
			const value = String(record.has(key) ? record.get(key) : ({} as Record<string, unknown>)[key]);
			name = fillPlaceholder(name, `{{${key}}}`, value);
			if (name === null) {
				return null;
			}
		}
		return name;
	}
	// Object enumeration puts array-index keys first in ascending order.
	const whole = (key: string): boolean => /^(0|[1-9]\d*)$/.test(key) && Number(key) < 2 ** 32 - 1;
	const keys = [...record.keys()].sort((a, b) => (whole(a) && whole(b) ? Number(a) - Number(b) : Number(whole(b)) - Number(whole(a))));
	const at = keys.indexOf("__name__");
	const pairs = (names: string[]): string => names.map((key) => `${key}="${record.get(key)}"`).join(",");
	// With no __name__ the frontend reads the label named "undefined" in its place.
	const metric = record.get(at === -1 ? "undefined" : "__name__") ?? "";
	const before = at === -1 ? [] : keys.slice(0, at);
	const after = keys.slice(at + 1);
	if (before.length === 0 && after.length === 0) {
		return metric || queryName;
	}
	return `${metric}{${pairs(before)}${pairs(after)}}`;
}

/** Match SigNoz's resolveSeriesLabelV5 so grouping and aggregation counts produce the same color keys. */
function signozSeriesLabel(base: string, queryName: string, aggregationIndex: number, builders: Json[]): string {
	const query = builders.find((spec) => asString(spec.name) === queryName);
	if (!query) {
		return base;
	}
	const aggregations = asArray(query.aggregations);
	const aggregation = aggregations[aggregationIndex];
	const alias = isObject(aggregation) ? asString(aggregation.alias) : "";
	const expression = isObject(aggregation) ? asString(aggregation.expression) : "";
	// Metric aggregations can lack both an alias and an expression.
	if (alias === "" && expression === "") {
		return base || queryName;
	}
	const single = aggregations.length === 1;
	if (asArray(query.groupBy).length > 0) {
		return single ? base : `${alias || expression}-${base}`;
	}
	if (builders.length === 1) {
		return single ? alias || asString(query.legend) || expression : alias || expression;
	}
	return single ? alias || base || expression : `${alias || expression}-${base}`;
}

const COMPARISONS: readonly Comparison[] = ["above", "below", "above_or_equal", "below_or_equal", "equal", "not_equal"];

interface Rule {
	comparison: Comparison;
	limit: number;
	unit: Unit;
	color: string;
	on: "text" | "background";
	column: string;
}

function comparisonRules(saved: Saved, remarks: string[]): Rule[] {
	const rules: Rule[] = [];
	let unknown = 0;
	for (const threshold of saved.thresholds) {
		const limit = toFiniteNumber(threshold.value);
		const color = asString(threshold.color).trim();
		if (limit === null || color === "") {
			continue;
		}
		// The saved-panel schema defaults to "above" and "text".
		const named = threshold.operator === undefined || threshold.operator === null || threshold.operator === "" ? "above" : threshold.operator;
		const comparison = COMPARISONS.find((candidate) => candidate === named);
		if (comparison === undefined) {
			unknown += 1;
			continue;
		}
		rules.push({ comparison, limit, unit: asString(threshold.unit), color, on: threshold.format === "background" ? "background" : "text", column: asString(threshold.columnName) });
	}
	if (unknown > 0) {
		remarks.push(`${unknown === 1 ? "One saved threshold uses" : `${unknown} saved thresholds use`} a comparison this view does not know, so ${unknown === 1 ? "it colors" : "they color"} nothing here.`);
	}
	return rules;
}

/** The panel editor stores "none" for an unset unit. */
function unitless(unit: Unit): boolean {
	return unit === "" || unit === "none";
}

// SigNoz uses the first matching rule. Convert to the rule's unit if compatible,
// otherwise compare the raw numbers.
function paintFor(value: number | null, unit: Unit, rules: Rule[]): Paint | null {
	if (value === null) {
		return null;
	}
	for (const rule of rules) {
		const converted = !unitless(unit) && !unitless(rule.unit) ? convertUnit(value, unit, rule.unit) : null;
		const compared = converted ?? value;
		const met = {
			above: compared > rule.limit,
			below: compared < rule.limit,
			above_or_equal: compared >= rule.limit,
			below_or_equal: compared <= rule.limit,
			equal: compared === rule.limit,
			not_equal: compared !== rule.limit,
		}[rule.comparison];
		if (met) {
			// A unitless limit inherits the value's unit.
			return { color: rule.color, on: rule.on, comparison: rule.comparison, limit: rule.limit, unit: unitless(rule.unit) ? unit : rule.unit, compared, plain: !unitless(rule.unit) && converted === null };
		}
	}
	return null;
}

const COMPARISON_WORDS: Record<Comparison, string> = {
	above: "above",
	below: "below",
	above_or_equal: "at or above",
	below_or_equal: "at or below",
	equal: "equal to",
	not_equal: "not equal to",
};

/** Keep the saved unit label but skip scaling when SigNoz compared plain numbers. */
export function ruleText(paint: Paint, locale?: string): string {
	const limit = paint.plain ? `${formatExact(paint.limit, "", locale)} ${paint.unit}` : formatExact(paint.limit, paint.unit, locale);
	return `${COMPARISON_WORDS[paint.comparison]} the saved threshold of ${limit}${paint.plain ? ", compared as plain numbers" : ""}`;
}

// Rounding can make a threshold read as "7% is above 7%". When 14 significant digits
// cannot distinguish the values, preserve every digit without scaling.
export function verdictText(paint: Paint, locale?: string): string {
	const unit = paint.plain ? "" : paint.unit;
	const alike = paint.compared !== paint.limit && Number(paint.compared.toPrecision(14)) === Number(paint.limit.toPrecision(14));
	const [value, limit] = [paint.compared, paint.limit].map((number) => (!alike ? formatExact(number, unit, locale) : unit === "" ? String(number) : `${number} ${unit}`));
	const rule = `${value} is ${COMPARISON_WORDS[paint.comparison]} the saved threshold of ${limit}`;
	return paint.plain ? `As plain numbers, ${rule} ${paint.unit}` : rule;
}

// SigNoz keys table thresholds by SQL alias or query name. Multiple builder aggregations
// append the expression to the query name.
function columnId(column: Json, saved: Saved): string {
	const queryName = asString(column.queryName);
	const query = saved.queries.get(queryName);
	if (query?.sql) {
		return asString(column.name);
	}
	const aggregations = query?.aggregations ?? [];
	const aggregation = aggregations[toFiniteNumber(column.aggregationIndex) ?? 0];
	const expression = isObject(aggregation) ? asString(aggregation.expression) : "";
	return aggregations.length > 1 && expression !== "" ? `${queryName}.${expression}` : queryName;
}

/** Match getColName for pie slice labels with multiple value columns. */
function signozColumnName(column: Json, saved: Saved): string {
	const queryName = asString(column.queryName);
	const query = saved.queries.get(queryName);
	const legend = asString(query?.legend);
	const aggregations = asArray(query?.aggregations);
	const aggregation = aggregations[toFiniteNumber(column.aggregationIndex) ?? 0];
	const alias = isObject(aggregation) ? asString(aggregation.alias) : "";
	const expression = isObject(aggregation) ? asString(aggregation.expression) : "";
	if (aggregations.length === 1) {
		return alias || legend || expression || queryName;
	}
	if (aggregations.length > 1) {
		return alias || expression || queryName;
	}
	return query?.sql ? asString(column.name) : legend || queryName;
}

/** Skip and report thresholds that cannot be converted to the chart's axis unit. */
function thresholdLines(saved: Saved, axisUnit: Unit, remarks: string[]): Threshold[] {
	const lines: Threshold[] = [];
	let unconverted = 0;
	for (const threshold of saved.thresholds) {
		let value = toFiniteNumber(threshold.value);
		if (value === null) {
			continue;
		}
		const unit = asString(threshold.unit);
		// The value is drawn as saved when either side has no unit.
		if (!unitless(unit) && !unitless(axisUnit)) {
			value = convertUnit(value, unit, axisUnit);
			if (value === null || !Number.isFinite(value)) {
				unconverted += 1;
				continue;
			}
		}
		lines.push({ value, label: asString(threshold.label).trim(), color: asString(threshold.color).trim() });
	}
	if (unconverted > 0) {
		remarks.push(`${unconverted === 1 ? "One threshold is" : `${unconverted} thresholds are`} left out: this chart cannot write ${unconverted === 1 ? "it" : "them"} in the chart's unit, ${axisUnit}.`);
	}
	return lines;
}

function savedDetails(saved: Saved): string[] {
	return [`Dashboard: ${saved.dashboardTitle}`, `Panel: ${saved.title} (${saved.kind.replace("signoz/", "")})`, JSON.stringify(saved.query, null, 2)];
}

function callDetails(call: ToolInput): string[] {
	return typeof call.queryTool === "string" ? [call.queryTool, JSON.stringify(call.queryArguments ?? {}, null, 2)] : [];
}

function renderLegend(legend: string, labels: RawSeries["labels"]): string {
	return legend.replace(/\{\{\s*([^}]+?)\s*\}\}/g, (_match, key: string) => labels.find((label) => label.key === key)?.value ?? "").trim();
}

/** SigNoz draws all queries in a saved panel on shared axes. */
function buildSavedChart(saved: Saved, data: Json, warnings: string[], notes: string[]): View {
	const expressions = expressionsByQuery(saved.call);
	const meta = isObject(data.meta) ? data.meta : {};
	const stepIntervals = isObject(meta.stepIntervals) ? meta.stepIntervals : {};

	const streams: { id: string; query: string; index: number; name: string; legend: string; step: number | null; series: RawSeries[] }[] = [];
	let unreadable = 0;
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
			const listed = asArray(aggregation.series);
			const read = readListed(listed);
			unreadable += read.unread;
			const series = read.series.filter((candidate) => candidate.points.size > 0);
			if (series.length === 0) {
				continue;
			}
			const expression = named[index] ?? "";
			streams.push({
				id: `${queryName}:${index}`,
				query: queryName,
				index,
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
	// A gap duration shorter than a bucket would break the line at every value,
	// so the SigNoz UI raises it to the smallest step of any query (minStepInterval).
	const steps = Object.values(stepIntervals).map(toFiniteNumber).filter((value): value is number => value !== null);
	const line = saved.line && typeof saved.line.spans === "number" && steps.length > 0 ? { ...saved.line, spans: Math.max(Math.min(...steps), saved.line.spans) } : saved.line;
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
			const color = (): string | null => {
				const base = saved.colors.size === 0 ? null : signozBaseLabel(series.raw, stream.query, asString(saved.queries.get(stream.query)?.legend));
				return base === null ? null : (saved.colors.get(signozSeriesLabel(base, stream.query, stream.index, saved.builders)) ?? null);
			};
			all.push({ ...series, label, color, key: `${stream.id}\u0000${series.identity}` });
		}
	}

	const remarks: string[] = [];
	const drawingRemarks: string[] = [...saved.lineRemarks];
	let mark: Mark = "line";
	let stack: Stack = "none";
	if (saved.kind === AREA_PANEL) {
		mark = "area";
		stack = all.length > 1 || saved.stack === "percent" ? saved.stack : "none";
	} else if (saved.kind === "signoz/BarChartPanel") {
		if (saved.stackedBars || all.length <= 1) {
			mark = "bars";
			stack = saved.stackedBars && all.length > 1 ? "normal" : "none";
		} else {
			drawingRemarks.push(`This bar chart panel is not stacked, so its ${all.length} series are drawn as lines to keep each one readable.`);
		}
	}
	// Stack heights accumulate from zero and cannot represent negative bands.
	if (stack !== "none" && all.some((series) => [...series.points.values()].some((point) => point.value !== null && point.value < 0))) {
		stack = "none";
		mark = mark === "bars" ? "line" : mark;
		drawingRemarks.push("Some values are below zero, so the series are drawn as they are, not stacked.");
	}

	if (all.length === 0) {
		return { kind: "empty", title, context, details, warnings, notes, unread: unread(unreadable, "series") };
	}
	const unit = saved.unit ?? (streams.every((stream) => unitForExpression(stream.name) === "ns") ? "ns" : "");
	let thresholds = thresholdLines(saved, unit, remarks);
	if (saved.kind === AREA_PANEL && saved.stack === "percent" && thresholds.length > 0) {
		// Share thresholds stay hidden even if negative values disabled stacking.
		drawingRemarks.push(`The panel's ${thresholds.length === 1 ? "threshold is" : `${thresholds.length} thresholds are`} not drawn, because the panel is saved as shares of each bucket's total.`);
		thresholds = [];
	}

	const panel = buildPanel("panel", title, step, all, { unit, decimals: saved.decimals, mark, stack, remarks, drawingRemarks, thresholds, line });
	return { kind: "chart", title, panels: [panel], colorOrder: panel.series.map((series) => series.key), omittedPanels: 0, context, details, warnings, notes, unread: unread(unreadable, "series") };
}

// Half a bucket of padding fits centered bars and prevents uPlot from widening a lone
// timestamp by years when it treats a day in milliseconds as seconds.
export function timeAxisRange(panel: Pick<Panel, "times">, zoom: Zoom | null, stepSeconds: number, bars: boolean): [number, number] {
	const [min, max] = zoom ? [zoom.from, zoom.to] : [panel.times[0], panel.times[panel.times.length - 1]];
	return bars || min === max ? [min - stepSeconds / 2, max + stepSeconds / 2] : [min, max];
}

/** Expects ascending Unix seconds and inclusive bounds. */
export function bucketsWithin(times: number[], from: number, to: number): { first: number; last: number } | null {
	const first = times.findIndex((time) => time >= from);
	if (first === -1 || times[first] > to) {
		return null;
	}
	let last = first;
	while (last + 1 < times.length && times[last + 1] <= to) {
		last += 1;
	}
	return { first, last };
}

/** Shared across charts, with inclusive bucket start times in Unix seconds. */
export interface Zoom {
	from: number;
	to: number;
}

// Snap to the outermost selected buckets across panels. A useful zoom must narrow
// the range and leave at least one panel with two buckets to compare.
export function zoomTo(panels: Pick<Panel, "times">[], from: number, to: number): Zoom | null {
	const [low, high] = from <= to ? [from, to] : [to, from];
	let start = Infinity;
	let end = -Infinity;
	let pair = false;
	let narrower = false;
	for (const { times } of panels) {
		const inside = bucketsWithin(times, low, high);
		if (!inside) {
			continue;
		}
		pair ||= inside.last > inside.first;
		narrower ||= inside.first > 0 || inside.last < times.length - 1;
		start = Math.min(start, times[inside.first]);
		end = Math.max(end, times[inside.last]);
	}
	return pair && narrower ? { from: start, to: end } : null;
}

export function shownBuckets(panel: Pick<Panel, "times">, zoom: Zoom | null): { first: number; last: number } | null {
	if (panel.times.length === 0) {
		return null;
	}
	return zoom ? bucketsWithin(panel.times, zoom.from, zoom.to) : { first: 0, last: panel.times.length - 1 };
}

/** Snap synthetic breaks to the nearer bucket and exclude values outside the zoom. */
export function cursorBucket(panel: Pick<Panel, "times">, plot: Pick<Plot, "buckets">, x: number, at: number, zoom: Zoom | null): number | null {
	let bucket = plot.buckets[x];
	if (bucket === undefined) {
		return null;
	}
	if (bucket === -1) {
		const [before, after] = [plot.buckets[x - 1], plot.buckets[x + 1]];
		bucket = at - panel.times[before] <= panel.times[after] - at ? before : after;
	}
	const shown = shownBuckets(panel, zoom);
	return shown !== null && bucket >= shown.first && bucket <= shown.last ? bucket : null;
}

export function nextBucket(panel: Pick<Panel, "times">, zoom: Zoom | null, current: number | null, step: 1 | -1): number | null {
	const shown = shownBuckets(panel, zoom);
	if (!shown) {
		return null;
	}
	const { first, last } = shown;
	const from = current === null || current < first || current > last ? (step === 1 ? first - 1 : last + 1) : current;
	return Math.min(Math.max(from + step, first), last);
}

export function emptyNote(panel: Pick<Panel, "times">, zoom: Zoom | null): string | null {
	return zoom !== null && shownBuckets(panel, zoom) === null ? "None of this chart's buckets is in the zoomed range." : null;
}

export function partialNote(panel: Panel, state: PanelState = WHOLE): string | null {
	const shown = shownBuckets(panel, state.zoom);
	if (shown === null) {
		return null;
	}
	const flagged = (bucket: number): boolean => panel.series.some((series) => !state.hidden.has(series.key) && series.partial[bucket]);
	const first = flagged(shown.first);
	const final = shown.last > shown.first && flagged(shown.last);
	let inside = false;
	for (let bucket = shown.first + 1; bucket < shown.last; bucket += 1) {
		inside ||= flagged(bucket);
	}
	const mark = panel.mark === "bars" ? "Dashed outline" : "Dashed ring";
	if (inside) {
		return `${mark}: buckets that cover only part of their interval, so they do not compare with full ones.`;
	}
	if (first && final) {
		return `${mark}: the first and last buckets cover only part of their interval, so they do not compare with full ones.`;
	}
	if (first) {
		return `${mark}: the first bucket covers only part of its interval, so it does not compare with a full one.`;
	}
	if (final) {
		return `${mark}: the last bucket covers only part of its interval, so it does not compare with a full one.`;
	}
	return null;
}

export const TABLE_COLUMNS = 12;

export function notDrawnText(panel: Panel): string {
	const lead = "This chart could not be drawn in this client.";
	if (panel.series.length <= TABLE_COLUMNS) {
		return `${lead} Its values are in the data table below.`;
	}
	return `${lead} The data table below shows ${TABLE_COLUMNS} of its ${panel.series.length} series. The tool result has them all.`;
}

/** Zoom changes the visible bucket count, but the announced averages cover the whole result. */
export function chartLabel(panel: Panel, state: PanelState, where: Locale, thresholds: string | null): string {
	const form = `${panel.stack === "none" ? "" : "stacked "}${panel.mark === "bars" ? "bar" : panel.mark === "area" ? "area" : "line"} chart`;
	const shown = shownBuckets(panel, state.zoom);
	let buckets = `${panel.times.length} buckets`;
	if (state.zoom) {
		buckets = shown === null ? `zoomed to a range with none of its ${panel.times.length} buckets` : `zoomed to ${shown.last - shown.first + 1} of ${panel.times.length} buckets`;
	}
	const visible = panel.series.filter((series) => !state.hidden.has(series.key));
	const series = visible.length === panel.series.length ? `${panel.series.length} series` : `${visible.length} of ${panel.series.length} series shown`;
	const parts = [`${form[0].toUpperCase()}${form.slice(1)} of ${panel.title}, ${buckets}, ${series}.`];
	const averages = visible
		.slice(0, 5)
		.map((entry) => `${entry.label} averages ${formatValue(Number.isFinite(entry.mean) ? entry.mean : null, panel.unit, where.locale, panel.decimals)}`)
		.join("; ");
	if (averages !== "") {
		parts.push(state.zoom ? `Over every bucket of the result, not only the zoomed ones: ${averages}.` : `${averages}.`);
	}
	const crossing = bridgeNote(panel, state);
	parts.push(...[thresholds, crossing].filter((part): part is string => part !== null));
	parts.push(`Use the left and right arrow keys to read each bucket. The data table below shows up to ${TABLE_COLUMNS} series.`);
	return parts.join(" ");
}

/** Announce bucket counts only when they agree across charts. */
export function zoomText(panels: Panel[], zoom: Zoom, where: Locale): { bar: string; announcement: string } {
	const [panel] = panels;
	const step = panel?.stepSeconds ?? (panel && panel.times.length > 1 ? panel.times[1] - panel.times[0] : 0);
	const end = zoom.to + step;
	const range = formatWindow(zoom.from, end, where, step < 60 || zoom.from % 60 !== 0 || end % 60 !== 0);
	const counts = panels.map((entry) => {
		const shown = shownBuckets(entry, zoom);
		return `${shown ? shown.last - shown.first + 1 : 0} of ${entry.times.length} buckets`;
	});
	const count = counts.length > 0 && counts.every((entry) => entry === counts[0]) ? `, ${counts[0]}` : "";
	return {
		bar: `Zoomed to ${range}. Drag across a chart to zoom further; double-click it to reset.`,
		announcement: `Zoomed to ${range}${count}. The data table still has every bucket.`,
	};
}

export type DisplayMode = "inline" | "fullscreen" | "pip";

// MCP Apps requires checking the host's available modes before each request.
// Keep previously refused modes hidden.
export function screenControl(mode: DisplayMode, available: readonly string[] | undefined, refused: ReadonlySet<DisplayMode>): { target: DisplayMode; label: string } | null {
	const target: DisplayMode = mode === "fullscreen" ? "inline" : "fullscreen";
	if (!available?.includes(target) || refused.has(target)) {
		return null;
	}
	return { target, label: target === "fullscreen" ? "Full screen" : "Exit full screen" };
}

/** A failed request supplies null and leaves the current mode unchanged. */
export function modeAnswered(asked: DisplayMode, current: DisplayMode, answer: DisplayMode | null): { mode: DisplayMode; refused: boolean } {
	const mode = answer ?? current;
	return { mode, refused: mode !== asked };
}

// Use only an explicit mode change. A host can grant full screen in its answer alone,
// leaving the previous mode in the SDK's merged context.
export function modeAfterChange(mode: DisplayMode, change: { displayMode?: DisplayMode; [field: string]: unknown }): DisplayMode {
	return change.displayMode ?? mode;
}

/** Keep times and durations typed until the host's formatting settings are available. */
export type ListCell = { kind: "time"; ms: number | null } | { kind: "duration"; nanoseconds: number | null } | { kind: "text"; text: string };

/** ListPanel/columns.tsx displays these trace fields in milliseconds. */
const LIST_DURATION_FIELDS = new Set(["durationNano", "duration_nano"]);

/** Match SigNoz's coerceToString. */
function cellText(value: unknown): string {
	if (value === null || value === undefined) {
		return "";
	}
	return typeof value === "string" ? value : typeof value === "object" ? JSON.stringify(value) : String(value);
}

/** SigNoz infers epoch units from magnitude. */
function epochToMillis(value: number): number {
	return value >= 1e18 ? Math.floor(value / 1e6) : value >= 1e15 ? Math.floor(value / 1e3) : value >= 1e12 ? value : value >= 1e9 ? value * 1e3 : value;
}

function listTime(value: unknown): number | null {
	if (typeof value === "number" && Number.isFinite(value)) {
		return epochToMillis(value);
	}
	if (typeof value !== "string" || value.trim() === "") {
		return null;
	}
	const trimmed = value.trim();
	if (/^\d+$/.test(trimmed)) {
		return epochToMillis(Number(trimmed));
	}
	// List cells display only millisecond precision.
	const parsed = Date.parse(trimmed.replace(/(\.\d{3})\d+/, "$1"));
	return Number.isFinite(parsed) ? parsed : null;
}

/** SigNoz's getBodyDisplay unwraps a sole message field. */
function bodyText(value: unknown): string {
	if (isObject(value) && Object.keys(value).length === 1 && "message" in value) {
		return typeof value.message === "string" ? value.message : JSON.stringify(value.message);
	}
	return cellText(value);
}

// Follow prepareRawTable and ListPanel/columns.tsx for the first nonempty result.
// When flattening maps, give the record's own fields precedence so a scope's name
// cannot replace a span's name.
function buildListView(saved: Saved, pagination: Json | null, data: Json, warnings: string[], notes: string[]): View {
	const title = saved.title || "List";
	const results = asArray(isObject(data.data) ? data.data.results : undefined).filter(isObject);
	const result = results.find((entry) => asArray(entry.rows).length > 0);
	const unreadable = unread(asArray(result?.rows).filter((row) => !isObject(row)).length, "rows");
	const signal = asString(saved.builders[0]?.signal) || "logs";
	const rows: Json[] = asArray(result?.rows)
		.filter(isObject)
		.map((row) => {
			const record = isObject(row.data) ? row.data : {};
			const flat: Json = { ...(row.timestamp ? { timestamp: row.timestamp } : {}), ...record };
			const own = new Set(Object.keys(flat));
			for (const value of Object.values(record)) {
				if (isObject(value)) {
					for (const [name, child] of Object.entries(value)) {
						if (!own.has(name)) {
							flat[name] = child;
						}
					}
				}
			}
			return flat;
		});
	let columns = saved.selectFields;
	if (columns.length === 0) {
		const seen = new Set<string>();
		for (const row of rows) {
			for (const [key, value] of Object.entries(row)) {
				if (!isObject(value)) {
					seen.add(key);
				}
			}
		}
		columns = [...seen];
	}
	const rest = columns.filter((column) => column !== "timestamp");
	columns = rows.some((row) => row.timestamp !== null && row.timestamp !== undefined) ? ["timestamp", ...rest] : rest;

	const cells = rows.map((row) =>
		columns.map((column): ListCell => {
			const value = row[column];
			if (column === "timestamp") {
				return { kind: "time", ms: listTime(value) };
			}
			if (signal === "traces") {
				if (value === null || value === undefined || value === "") {
					return { kind: "text", text: "N/A" };
				}
				if (LIST_DURATION_FIELDS.has(column)) {
					const nanoseconds = Number(value);
					return { kind: "duration", nanoseconds: Number.isFinite(nanoseconds) ? nanoseconds : null };
				}
			}
			return { kind: "text", text: column === "body" ? bodyText(value) : cellText(value) };
		}),
	);
	const page = pagination
		? {
				hasMore: pagination.hasMore === true,
				rowsReturned: toFiniteNumber(pagination.rowsReturned) ?? rows.length,
				rowsShown: toFiniteNumber(pagination.rowsShown) ?? rows.length,
				limit: toFiniteNumber(pagination.limit) ?? 0,
				nextOffset: toFiniteNumber(pagination.nextOffset) ?? 0,
				firstRowOmittedFields: toFiniteNumber(pagination.firstRowOmittedFields) ?? 0,
			}
		: null;
	if (rows.length === 0) {
		return { kind: "empty", title, context: saved.dashboardTitle, details: savedDetails(saved), warnings, notes, unread: unreadable };
	}
	return { kind: "list", title, context: saved.dashboardTitle, details: savedDetails(saved), window: windowOf(saved.call, notes), columns, rows: cells, pagination: page, warnings, notes, unread: unreadable };
}

export function listCellText(cell: ListCell, where: Locale): string {
	if (cell.kind === "text") {
		return cell.text;
	}
	if (cell.kind === "duration") {
		// Keep the full duration. SigNoz's getMs drops whole seconds.
		return cell.nanoseconds === null ? "N/A" : `${(cell.nanoseconds / 1e6).toFixed(2)}ms`;
	}
	if (cell.ms === null) {
		return "";
	}
	const parts = Object.fromEntries(
		new Intl.DateTimeFormat("en-US", { timeZone: where.timeZone, year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23" })
			.formatToParts(new Date(cell.ms))
			.map((part) => [part.type, part.value]),
	);
	const millis = String(((cell.ms % 1000) + 1000) % 1000).padStart(3, "0");
	return `${parts.year}-${parts.month}-${parts.day} ${parts.hour}:${parts.minute}:${parts.second}.${millis}`;
}

export function listRowsNote(view: Extract<View, { kind: "list" }>): string {
	const shown = view.rows.length;
	const page = view.pagination;
	if (!page) {
		return `${shown} ${shown === 1 ? "row" : "rows"}.`;
	}
	const fit = page.rowsShown < page.rowsReturned ? ` of the ${page.rowsReturned} SigNoz returned; the rest did not fit the result` : "";
	const more = page.hasMore ? ` More may exist: the panel's query asks for at most ${page.limit}, and SigNoz has the rest from row ${page.nextOffset + 1}.` : "";
	const preview = page.firstRowOmittedFields > 0 ? ` Row 1 is a preview: ${page.firstRowOmittedFields} of its fields did not fit the result.` : "";
	return `${shown} ${shown === 1 ? "row" : "rows"}${fit}.${more}${preview}`;
}

export function pendingTitle(input: ToolInput | undefined): string {
	const title = input ? asString(input.title).trim() || asString(input.panel).trim() : "";
	return title === "" ? DEFAULT_TITLE : title;
}

/** The host mounts a view even for failed calls. Unknown shapes must yield an unsupported view without throwing. */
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
		// Some hosts forward only structured content, including notes.
		notes = asArray(first.notes).filter((note): note is string => typeof note === "string" && note.trim() !== "");
	}
	const warnings = resultWarnings(data);
	if (data.type === "raw" && saved?.kind === LIST_PANEL) {
		return buildListView(saved, isObject(first?.pagination) ? first.pagination : null, data, warnings, notes);
	}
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
	let unreadable = 0;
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
			const listed = asArray(aggregation.series);
			const { series: rawSeries, unread: unreadHere } = readListed(listed);
			unreadable += unreadHere;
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
		return { kind: "empty", title: requestedTitle || defaultTitle(call, []), context: "", details, warnings, notes, unread: unread(unreadable, "series") };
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
		unread: unread(unreadable, "series"),
	};
}
