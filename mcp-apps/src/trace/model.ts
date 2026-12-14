// Turns a signoz_render_trace call (its arguments and its result) into the
// rows of a waterfall. Plain data in and out, so it runs under `node --test`.
//
// The result is SigNoz's trace waterfall response (POST /api/v4/traces/{id}/waterfall,
// pkg/types/spantypes/waterfall_trace.go and waterfall_span.go at v0.151.0):
// the spans in tree order, each with its depth, either the whole trace or,
// above SigNoz's span limit, a window of it from the root down.
//
//   data.spans[]                               in tree order: each span, then its shown children
//     .span_id, .parent_span_id, .trace_id     "" for the parent of a root
//     .level                                   0 at the top
//     .has_children, .sub_tree_node_count      whether it has children, and its subtree's spans, itself included
//     .time_unix                               its start, Unix milliseconds
//     .name, .kind_string, .duration_nano, .has_error, .status_code_string, .status_message
//     .resource["service.name"], .attributes   maps
//     .events[]   {name, timeUnixNano, attributeMap}
//     .references[]  {traceId, spanId, refType}
//   data.totalSpansCount, .totalErrorSpansCount   the whole trace
//   data.startTimestampMillis, .endTimestampMillis
//   data.hasMore                               set for a window: the response is not the whole trace
//   data.hasMissingSpans                       some span names a parent SigNoz has no record of; SigNoz
//                                              lists that parent as a span named "Missing Span"
//
// A SigNoz without that endpoint gets what signoz_get_trace_details returns:
// SigNoz's raw query_range envelope, one row per span, newest first, at most 1,000 rows.
//
//   data.type                                  "raw"
//   data.data.results[].nextCursor             "" when there are no more rows
//   data.data.results[].rows[].data            one span:
//     .timestamp                               its start, RFC 3339 with nanoseconds
//     .span_id, .parent_span_id, .trace_id     "" for the parent of a root
//     .name, .kind_string (or .kind), .duration_nano
//     .has_error, .status_code_string, .status_message
//     .resource["service.name"], .attributes   maps
//     .events[]   {name, timeUnixNano, attributes}
//     .links[]    {traceId, spanId}

import { formatDuration, formatNumber } from "../chart/format.ts";

export interface ToolInput {
	traceId?: unknown;
}

export interface ToolResult {
	content?: unknown;
	structuredContent?: unknown;
	isError?: unknown;
}

export interface SpanEvent {
	name: string;
	/** Nanoseconds from the span's start, or null when the event has no time. */
	offset: number | null;
	attributes: [string, string][];
}

export interface SpanLink {
	traceId: string;
	spanId: string;
	/** How the span refers to it, such as CHILD_OF, or "" when the result does not say. */
	refType: string;
}

export interface Span {
	/** Place in the result, unique even when two spans share an id. */
	index: number;
	id: string;
	parentId: string;
	traceId: string;
	name: string;
	service: string;
	kind: string;
	/** The start as SigNoz wrote it. */
	timestamp: string;
	/** Nanoseconds from the start of the trace's first span. */
	start: number;
	/** Set when the start could not be read: the span is drawn at the start of the trace. */
	unknownStart: boolean;
	/** Nanoseconds. */
	duration: number;
	error: boolean;
	status: string;
	statusMessage: string;
	attributes: [string, string][];
	resource: [string, string][];
	events: SpanEvent[];
	links: SpanLink[];
	/** The span's parent, as an index into Trace.spans, or null for a span drawn at the top level. */
	parent: number | null;
	/** Set when the result has no span with the id of this span's parent. */
	orphan: boolean;
	/** Where the span runs outside its parent's time. */
	outside: "before" | "after" | "both" | null;
	/** Indexes into Trace.spans, by start time. */
	children: number[];
	/** 0 at the top level. */
	depth: number;
	/** The span's place among its siblings, from 1, and how many there are. */
	position: number;
	siblings: number;
	/**
	 * Spans the result leaves out below this one, counted where they are cut off:
	 * under its children that the result does not hold. 0 when it holds every
	 * child, null when it holds none and SigNoz gave no count.
	 */
	unloaded: number | null;
	/** Set for SigNoz's stand-in for a parent span it has no record of. */
	placeholder: boolean;
}

export interface Trace {
	traceId: string;
	/** In tree order: each span, then its children by start time. index is the place in this list. */
	spans: Span[];
	/** Nanoseconds from the first start to the last end. */
	total: number;
	/** The first start as SigNoz wrote it, and in Unix seconds, or null when no start could be read. */
	startText: string;
	startSeconds: number | null;
	/** Services in the order the tree first shows them. */
	services: string[];
	/** Spans in the whole trace: SigNoz's count when it gave one, else the spans in the result. */
	totalSpans: number;
	/** Set when the result is a window of a larger trace, which this view cannot load more of. */
	partial: boolean;
	/** What a reader should know about what the waterfall shows and leaves out. */
	notes: string[];
}

export type View =
	| { kind: "trace"; title: string; trace: Trace }
	| { kind: "empty"; title: string; message: string }
	| { kind: "error"; title: string; message: string }
	| { kind: "unsupported"; title: string; message: string };

/** The most spans signoz_get_trace_details reads; a result this long may be cut. */
export const SPAN_LIMIT = 1000;

/**
 * Rows the waterfall draws. Each row is a few elements; past a few hundred a
 * long trace scrolls for a long time and a reader collapses subtrees anyway.
 */
export const MAX_ROWS = 500;

/** Attributes the details of one span list before saying how many more there are. */
export const MAX_ATTRIBUTES = 200;

type Json = Record<string, unknown>;

function isObject(value: unknown): value is Json {
	return typeof value === "object" && value !== null && !Array.isArray(value);
}

function asArray(value: unknown): unknown[] {
	return Array.isArray(value) ? value : [];
}

function asString(value: unknown): string {
	return typeof value === "string" ? value : typeof value === "number" || typeof value === "boolean" ? String(value) : "";
}

function textBlocks(result: ToolResult): string[] {
	return asArray(result.content).flatMap((block) => (isObject(block) && block.type === "text" && typeof block.text === "string" ? [block.text] : []));
}

function parseJsonObject(text: string): Json | null {
	try {
		const parsed: unknown = JSON.parse(text);
		return isObject(parsed) ? parsed : null;
	} catch {
		return null;
	}
}

/** An instant as whole Unix seconds and nanoseconds, so two of them subtract without losing a nanosecond. */
interface Instant {
	seconds: number;
	nanos: number;
}

const RFC3339 = /^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:[.,](\d+))?(Z|[+-]\d\d:\d\d)$/i;

/**
 * A span's start. Epoch nanoseconds are past what a number holds exactly
 * (2^53), so a string is split into seconds and nanoseconds instead.
 */
export function parseInstant(value: unknown): Instant | null {
	if (typeof value === "string") {
		const match = RFC3339.exec(value.trim());
		if (!match) {
			return null;
		}
		const millis = Date.parse(`${match[1]}${match[3].toUpperCase()}`);
		if (!Number.isFinite(millis)) {
			return null;
		}
		const fraction = (match[2] ?? "").slice(0, 9).padEnd(9, "0");
		return { seconds: millis / 1000, nanos: Number(fraction) };
	}
	if (typeof value === "number" && Number.isFinite(value) && value > 0) {
		// A number is taken as epoch nanoseconds, the unit SigNoz stores.
		const seconds = Math.floor(value / 1e9);
		return { seconds, nanos: value - seconds * 1e9 };
	}
	return null;
}

function between(from: Instant, to: Instant): number {
	return (to.seconds - from.seconds) * 1e9 + (to.nanos - from.nanos);
}

function nonNegative(value: unknown): number {
	const number = typeof value === "number" ? value : typeof value === "string" && value.trim() !== "" ? Number(value) : Number.NaN;
	return Number.isFinite(number) && number > 0 ? number : 0;
}

function pairs(value: unknown): [string, string][] {
	if (!isObject(value)) {
		return [];
	}
	return Object.entries(value)
		.map(([key, item]): [string, string] => [key, typeof item === "string" ? item : JSON.stringify(item) ?? ""])
		.sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0));
}

/** SigNoz sends events and links as objects; an older release sent each as JSON text. */
function records(value: unknown): Json[] {
	const list = typeof value === "string" ? (parseJsonArray(value) ?? []) : asArray(value);
	return list.flatMap((item) => {
		if (typeof item === "string") {
			const parsed = parseJsonObject(item);
			return parsed ? [parsed] : [];
		}
		return isObject(item) ? [item] : [];
	});
}

function parseJsonArray(text: string): unknown[] | null {
	try {
		const parsed: unknown = JSON.parse(text);
		return Array.isArray(parsed) ? parsed : null;
	} catch {
		return null;
	}
}

const KINDS = ["Unspecified", "Internal", "Server", "Client", "Producer", "Consumer"];

interface Raw {
	span: Omit<Span, "index" | "start" | "parent" | "orphan" | "outside" | "children" | "depth" | "position" | "siblings" | "unloaded" | "placeholder">;
	instant: Instant | null;
	epochNanos: number | null;
	rawEvents: Json[];
}

/** A row this view reads: an object that holds its span in an object, data, as SigNoz's raw rows do. The server logs any other row. */
function readable(row: unknown): row is Json & { data: Json } {
	return isObject(row) && isObject(row.data);
}

function readSpan(row: Json & { data: Json }): Raw {
	const data = row.data;
	const resource = isObject(data.resource) ? data.resource : {};
	const timestamp = data.timestamp ?? row.timestamp;
	const instant = parseInstant(timestamp);
	const kind = asString(data.kind_string) || KINDS[Number(data.kind)] || "";
	const status = asString(data.status_code_string);
	return {
		span: {
			id: asString(data.span_id),
			parentId: asString(data.parent_span_id),
			traceId: asString(data.trace_id),
			name: asString(data.name) || "(no name)",
			service: asString(data["service.name"]) || asString(resource["service.name"]) || "(unknown service)",
			kind,
			timestamp: asString(timestamp),
			unknownStart: instant === null,
			duration: nonNegative(data.duration_nano),
			error: data.has_error === true || status.toLowerCase() === "error",
			status,
			statusMessage: asString(data.status_message),
			attributes: pairs(data.attributes),
			resource: pairs(resource),
			events: [],
			links: records(data.links).map((link) => ({ traceId: asString(link.traceId ?? link.TraceId), spanId: asString(link.spanId ?? link.SpanId), refType: "" })),
		},
		instant,
		epochNanos: instant ? instant.seconds * 1e9 + instant.nanos : null,
		rawEvents: records(data.events),
	};
}

function plural(count: number, one: string, many: string): string {
	return `${formatNumber(count)} ${count === 1 ? one : many}`;
}

/**
 * The spans of a result as a tree. A span's parent is the first span with its
 * parent's id. A span whose parent is not in the result is drawn at the top
 * level and marked. Spans that name each other as parents in a loop have no
 * way up to the top; the earliest of each loop is drawn at the top level.
 */
export function buildTrace(rows: (Json & { data: Json })[], traceId: string, cut: boolean): Trace {
	const raws = rows.map(readSpan);
	const known = raws.flatMap((raw) => (raw.instant ? [raw.instant] : []));
	const first = known.reduce<Instant | null>((earliest, instant) => (earliest === null || between(instant, earliest) > 0 ? instant : earliest), null);

	const starts = raws.map((raw) => (raw.instant && first ? between(first, raw.instant) : 0));
	const byId = new Map<string, number>();
	let duplicates = 0;
	raws.forEach((raw, index) => {
		if (raw.span.id === "" || byId.has(raw.span.id)) {
			duplicates += raw.span.id === "" ? 0 : 1;
			return;
		}
		byId.set(raw.span.id, index);
	});

	const parentOf = raws.map((raw): number | null => (raw.span.parentId === "" ? null : (byId.get(raw.span.parentId) ?? null)));
	const orphan = raws.map((raw, index) => raw.span.parentId !== "" && parentOf[index] === null);
	const byStart = (a: number, b: number): number => starts[a] - starts[b] || a - b;

	// Follow each span's parents up. A walk that comes back to a span it passed
	// is a loop, which has no way up to the top: it is broken at its earliest span.
	let loops = 0;
	let selfParents = 0;
	const state = raws.map(() => 0);
	for (const from of raws.map((_raw, index) => index).sort(byStart)) {
		const path: number[] = [];
		let at: number | null = from;
		while (at !== null && state[at] === 0) {
			state[at] = 1;
			path.push(at);
			at = parentOf[at];
		}
		if (at !== null && state[at] === 1) {
			const loop = path.slice(path.indexOf(at));
			parentOf[[...loop].sort(byStart)[0]] = null;
			if (loop.length === 1) {
				selfParents += 1;
			} else {
				loops += 1;
			}
		}
		for (const passed of path) {
			state[passed] = 2;
		}
	}
	const children = raws.map((): number[] => []);
	parentOf.forEach((parent, index) => parent !== null && children[parent].push(index));
	for (const list of children) {
		list.sort(byStart);
	}

	// Walk the tree from its top-level spans in start order.
	const order: number[] = [];
	const depth = raws.map(() => 0);
	const seen = raws.map(() => false);
	const walk = (root: number): void => {
		const stack = [root];
		seen[root] = true;
		while (stack.length > 0) {
			const at = stack.pop() as number;
			order.push(at);
			const next = children[at].filter((child) => !seen[child]);
			for (const child of next) {
				seen[child] = true;
				depth[child] = depth[at] + 1;
			}
			stack.push(...next.reverse());
		}
	};
	const roots = raws
		.map((_raw, index) => index)
		.filter((index) => parentOf[index] === null)
		.sort(byStart);
	for (const root of roots) {
		walk(root);
	}

	// Indexes from here on are places in tree order.
	const place = new Map(order.map((index, at) => [index, at]));
	const spans: Span[] = order.map((index, at) => {
		const raw = raws[index];
		const parent = parentOf[index] === null ? null : (place.get(parentOf[index] as number) as number);
		const siblings = parent === null ? roots : children[parentOf[index] as number];
		return {
			...raw.span,
			index: at,
			start: starts[index],
			events: raw.rawEvents.map((event) => {
				const time = nonNegative(event.timeUnixNano);
				return {
					name: asString(event.name) || "(no name)",
					offset: time > 0 && raw.epochNanos !== null ? time - raw.epochNanos : null,
					attributes: pairs(event.attributes ?? event.attributeMap),
				};
			}),
			parent,
			orphan: orphan[index],
			outside: null,
			children: children[index].map((child) => place.get(child) as number),
			depth: depth[index],
			position: Math.max(1, siblings.indexOf(index) + 1),
			siblings: Math.max(1, siblings.length),
			unloaded: 0,
			placeholder: false,
		};
	});
	markOutside(spans, 0);

	const total = Math.max(0, ...spans.map((span) => span.start + span.duration));
	const firstText = first ? (raws.find((raw) => raw.instant && between(first, raw.instant) === 0)?.span.timestamp ?? "") : "";
	const notes: string[] = [];
	if (cut) {
		const why =
			rows.length >= SPAN_LIMIT
				? `SigNoz returned ${formatNumber(rows.length)} spans, the most signoz_get_trace_details reads, newest first, so the trace may have more.`
				: `SigNoz returned ${plural(rows.length, "span", "spans")}, newest first, and says the trace has more.`;
		notes.push(`${why} Its earliest spans, often the root, can be missing, and how many is not known.`);
	}
	const orphans = spans.filter((span) => span.orphan).length;
	if (orphans > 0) {
		notes.push(`${plural(orphans, "span has a parent", "spans have a parent")} that is not in this result, so ${orphans === 1 ? "it is" : "they are"} drawn at the top level and marked.`);
	}
	if (loops > 0) {
		notes.push(`${plural(loops, "group of spans names", "groups of spans name")} each other as parents. The earliest span of each group is drawn at the top level.`);
	}
	if (selfParents > 0) {
		notes.push(`${plural(selfParents, "span names itself as its parent, so it is", "spans name themselves as their parents, so they are")} drawn at the top level.`);
	}
	if (duplicates > 0) {
		notes.push(`${plural(duplicates, "span has", "spans have")} the same id as another span. Children of that id are drawn under the one SigNoz returned first.`);
	}
	const unknown = spans.filter((span) => span.unknownStart).length;
	if (unknown > 0) {
		notes.push(`${plural(unknown, "span has a start time", "spans have a start time")} this view cannot read, drawn at the start of the trace.`);
	}

	return {
		traceId,
		spans,
		total,
		startText: firstText,
		startSeconds: first ? first.seconds + first.nanos / 1e9 : null,
		services: [...new Set(spans.map((span) => span.service))],
		totalSpans: spans.length,
		partial: false,
		notes,
	};
}

/**
 * Sets where each span runs outside its parent's time. `slack` is how far a
 * start may be off: SigNoz's waterfall gives starts in whole milliseconds, so
 * an end within a millisecond past its parent's may not be past it at all.
 */
function markOutside(spans: Span[], slack: number): void {
	for (const span of spans) {
		if (span.parent === null) {
			continue;
		}
		const parent = spans[span.parent];
		const before = span.start < parent.start;
		const past = span.start + span.duration - (parent.start + parent.duration);
		const after = slack === 0 ? past > 0 : past >= slack;
		span.outside = before && after ? "both" : before ? "before" : after ? "after" : null;
	}
}

/** The name SigNoz gives its stand-in for a parent it has no record of (NewMissingWaterfallSpan). */
const MISSING_SPAN = "Missing Span";

function finiteNumber(value: unknown): number | null {
	return typeof value === "number" && Number.isFinite(value) ? value : null;
}

/** A waterfall span this view reads: an object with its id and its depth. The server logs any other. */
function readableWaterfallSpan(value: unknown): value is Json & { span_id: string; level: number } {
	return isObject(value) && typeof value.span_id === "string" && value.span_id !== "" && finiteNumber(value.level) !== null && (value.level as number) >= 0;
}

/**
 * The spans of a waterfall response, drawn as SigNoz returned them: in its
 * order, at its depths, each under the nearest span above it one level up.
 * A span with children the result does not hold says how many are missing.
 */
export function buildWaterfall(data: Json, traceId: string): View {
	const title = traceId === "" ? "Trace" : `Trace ${traceId}`;
	const all = asArray(data.spans);
	const items = all.filter(readableWaterfallSpan);
	const unread = all.length - items.length;
	if (items.length === 0) {
		return unread === 0
			? { kind: "empty", title, message: "SigNoz returned no spans for this trace ID." }
			: { kind: "unsupported", title, message: `SigNoz returned ${plural(unread, "span that is", "spans that are")} not in a shape this view can read.` };
	}

	const starts = items.map((item) => finiteNumber(item.time_unix));
	// A reduce, not a spread: a trace can hold more spans than a call takes arguments.
	const firstMillis = starts.reduce<number | null>((first, start) => (start !== null && (first === null || start < first) ? start : first), null);
	// SigNoz's trace bounds hold the whole trace, also the spans a window leaves out.
	const boundStart = finiteNumber(data.startTimestampMillis);
	const boundEnd = finiteNumber(data.endTimestampMillis);
	let startMillis = firstMillis;
	// The trace's length from its bounds, or null when they say nothing usable.
	let boundLength: number | null = null;
	if (boundStart !== null && boundEnd !== null && boundEnd >= boundStart) {
		if (firstMillis !== null && boundStart < firstMillis / 10) {
			// Bounds far below every span's start are a length, not Unix milliseconds; the SigNoz UI
			// reads them so too (getTraceV4.tsx), and draws them from the first span's start.
			boundLength = boundEnd - boundStart;
		} else if (firstMillis === null || boundStart <= firstMillis) {
			startMillis = boundStart;
			boundLength = boundEnd - boundStart;
		} else {
			boundLength = boundEnd - firstMillis;
		}
	}
	const missingSpans = data.hasMissingSpans === true;

	const spans: Span[] = [];
	// lastAt[level] is the latest span at that level: the parent of the next span one level down.
	const lastAt: number[] = [];
	items.forEach((item, index) => {
		const depth = item.level;
		const parent = depth > 0 && lastAt[depth - 1] !== undefined ? lastAt[depth - 1] : null;
		lastAt[depth] = index;
		lastAt.length = depth + 1;
		const resource = isObject(item.resource) ? item.resource : {};
		const status = asString(item.status_code_string);
		const start = starts[index];
		const startNanos = start === null ? null : start * 1e6;
		const placeholder = missingSpans && item.name === MISSING_SPAN && asString(item.parent_span_id) === "" && Object.keys(resource).length === 0 && asString(item.kind_string) === "";
		spans.push({
			index,
			id: item.span_id,
			parentId: asString(item.parent_span_id),
			traceId: asString(item.trace_id),
			name: asString(item.name) || "(no name)",
			service: placeholder ? "(no record)" : asString(resource["service.name"]) || "(unknown service)",
			kind: asString(item.kind_string),
			timestamp: start === null ? "" : new Date(start).toISOString(),
			start: start === null || startMillis === null ? 0 : (start - startMillis) * 1e6,
			unknownStart: start === null,
			duration: nonNegative(item.duration_nano),
			error: item.has_error === true || status.toLowerCase() === "error",
			status,
			statusMessage: asString(item.status_message),
			attributes: pairs(item.attributes),
			resource: pairs(resource),
			events: records(item.events).map((event) => {
				const time = nonNegative(event.timeUnixNano);
				return {
					name: asString(event.name) || "(no name)",
					offset: time > 0 && startNanos !== null ? time - startNanos : null,
					attributes: pairs(event.attributeMap ?? event.attributes),
				};
			}),
			links: records(item.references).map((ref) => ({ traceId: asString(ref.traceId), spanId: asString(ref.spanId), refType: asString(ref.refType) })),
			parent,
			orphan: depth > 0 && parent === null,
			outside: null,
			children: [],
			depth,
			position: 1,
			siblings: 1,
			unloaded: 0,
			placeholder,
		});
		if (parent !== null) {
			spans[parent].children.push(index);
		}
	});

	const roots = spans.filter((span) => span.parent === null).map((span) => span.index);
	const subtrees = items.map((item) => finiteNumber(item.sub_tree_node_count));
	spans.forEach((span, index) => {
		const siblings = span.parent === null ? roots : spans[span.parent].children;
		span.position = siblings.indexOf(index) + 1;
		span.siblings = siblings.length;
		// A subtree is the span and its children's subtrees: what the children here do not
		// account for is under children the result does not hold.
		const subtree = subtrees[index];
		const below = span.children.map((child) => subtrees[child]);
		if (subtree !== null && below.every((count) => count !== null)) {
			span.unloaded = Math.max(0, subtree - 1 - below.reduce<number>((sum, count) => sum + (count as number), 0));
		} else if (items[index].has_children === true && span.children.length === 0) {
			span.unloaded = null;
		}
	});
	markOutside(spans, 1e6);

	const lastEnd = spans.reduce((last, span) => Math.max(last, span.start + span.duration), 0);
	const bound = boundLength !== null && boundLength > 0 ? boundLength * 1e6 : 0;
	const totalSpans = finiteNumber(data.totalSpansCount) ?? spans.filter((span) => !span.placeholder).length;
	const partial = data.hasMore === true;

	const notes: string[] = [];
	if (partial) {
		const shown = spans.filter((span) => !span.placeholder).length;
		const missing = Math.max(0, totalSpans - shown);
		notes.push(
			`SigNoz returned ${formatNumber(shown, undefined, "exact")} of this trace's ${formatNumber(totalSpans, undefined, "exact")} spans, from the root down in tree order. ` +
				`The other ${formatNumber(missing, undefined, "exact")} are not loaded, and this view cannot load them; the SigNoz trace page can. ` +
				`A span marked with a count, such as “+12”, has that many spans below it that are not loaded.`,
		);
	}
	const placeholders = spans.filter((span) => span.placeholder).length;
	if (placeholders > 0) {
		notes.push(`SigNoz has no record of ${plural(placeholders, "span that other spans name as their parent; it is", "spans that other spans name as their parent; each is")} drawn as “${MISSING_SPAN}” and marked, with those spans under it.`);
	}
	const orphans = spans.filter((span) => span.orphan).length;
	if (orphans > 0) {
		notes.push(`${plural(orphans, "span has a parent", "spans have a parent")} that is not in this result, so ${orphans === 1 ? "it is" : "they are"} drawn at the top level and marked.`);
	}
	const unknown = spans.filter((span) => span.unknownStart).length;
	if (unknown > 0) {
		notes.push(`${plural(unknown, "span has a start time", "spans have a start time")} this view cannot read, drawn at the start of the trace.`);
	}
	if (unread > 0) {
		notes.push(`${plural(unread, "span of the result is", "spans of the result are")} not in a shape this view can read, so ${unread === 1 ? "it is" : "they are"} left out.`);
	}

	const trace: Trace = {
		traceId,
		spans,
		total: Math.max(bound, lastEnd),
		startText: startMillis === null ? "" : new Date(startMillis).toISOString(),
		startSeconds: startMillis === null ? null : startMillis / 1000,
		services: [...new Set(spans.filter((span) => !span.placeholder).map((span) => span.service))],
		totalSpans,
		partial,
		notes,
	};
	return { kind: "trace", title, trace };
}

/**
 * Builds the view for a finished call. It never throws: a host mounts the view
 * for every call, including ones that failed.
 */
export function buildView(input: ToolInput | undefined, result: ToolResult): View {
	const traceId = asString(input?.traceId).trim();
	const title = traceId === "" ? "Trace" : `Trace ${traceId}`;
	const blocks = textBlocks(result);
	if (result.isError === true) {
		return { kind: "error", title, message: blocks.join("\n\n").trim() || "The trace could not be read, and the result says nothing more." };
	}
	const envelope = isObject(result.structuredContent) ? result.structuredContent : parseJsonObject(blocks[0] ?? "");
	const data = envelope && isObject(envelope.data) ? envelope.data : null;
	if (data && (Array.isArray(data.spans) || (data.spans === null && "totalSpansCount" in data))) {
		return buildWaterfall(data, traceId);
	}
	const results = data && isObject(data.data) ? data.data.results : undefined;
	if (!data || data.type !== "raw" || !(Array.isArray(results) || results === null)) {
		return { kind: "unsupported", title, message: "This result holds no spans in a shape this view reads." };
	}
	const entries = asArray(results);
	// rows is null when SigNoz found no spans. A missing rows key, or another shape, is not an empty trace.
	if (!entries.every((entry) => isObject(entry) && (Array.isArray(entry.rows) || entry.rows === null))) {
		return { kind: "unsupported", title, message: "This result holds no spans in a shape this view reads." };
	}
	const all = entries.flatMap((entry) => asArray((entry as Json).rows));
	const rows = all.filter(readable);
	const unread = all.length - rows.length;
	if (rows.length === 0) {
		return unread === 0
			? { kind: "empty", title, message: "SigNoz returned no spans for this trace ID." }
			: { kind: "unsupported", title, message: `SigNoz returned ${plural(unread, "row that is", "rows that are")} not a span this view can read.` };
	}
	const cut = all.length >= SPAN_LIMIT || entries.some((entry) => asString((entry as Json).nextCursor) !== "");
	const trace = buildTrace(rows, traceId, cut);
	if (unread > 0) {
		trace.notes.push(`${plural(unread, "row of the result is not a span", "rows of the result are not spans")} this view can read, so ${unread === 1 ? "it is" : "they are"} left out.`);
	}
	return { kind: "trace", title, trace };
}

/** The title to show while the trace is still being read. */
export function pendingTitle(input: ToolInput | undefined): string {
	const traceId = asString(input?.traceId).trim();
	return traceId === "" ? "Trace" : `Trace ${traceId}`;
}

export interface Row {
	span: Span;
	/** Whether the span has children, and whether they are drawn under it. */
	parent: boolean;
	expanded: boolean;
}

/** The rows of the waterfall, in tree order: every span not under a collapsed one. It draws MAX_ROWS of them at a time (rowWindow). */
export function visibleRows(trace: Trace, collapsed: ReadonlySet<number>): Row[] {
	const rows: Row[] = [];
	let skipBelow = Infinity;
	for (const span of trace.spans) {
		if (span.depth > skipBelow) {
			continue;
		}
		skipBelow = Infinity;
		const expanded = !collapsed.has(span.index);
		if (!expanded && span.children.length > 0) {
			skipBelow = span.depth;
		}
		rows.push({ span, parent: span.children.length > 0, expanded });
	}
	return rows;
}

/**
 * The rows drawn, from `from` up to `to` (not included), of `total`: at most
 * `limit`, starting at `from` where it can, and moved as little as needed to
 * draw the focused row (a place in the rows, or null).
 */
export function rowWindow(total: number, from: number, focus: number | null, limit = MAX_ROWS): { from: number; to: number } {
	let start = Math.min(Math.max(0, from), Math.max(0, total - limit));
	if (focus !== null && focus < start) {
		start = focus;
	} else if (focus !== null && focus >= start + limit) {
		start = focus - limit + 1;
	}
	return { from: start, to: Math.min(total, start + limit) };
}

/** Says which rows are drawn and what reaches the others, or null when every row is drawn. */
export function windowNote(total: number, from: number, to: number, locale?: string): string | null {
	if (from === 0 && to >= total) {
		return null;
	}
	const controls = from > 0 && to < total ? "“Earlier rows”, “Later rows”," : from > 0 ? "“Earlier rows”" : "“Later rows”";
	return `Showing rows ${formatNumber(from + 1, locale)} to ${formatNumber(to, locale)} of ${formatNumber(total, locale)}. ${controls} and the arrow keys reach the rest.`;
}

/**
 * What a key does on the row at place `at` of the rows: move the focus to
 * another place, open or close the row's children, or select it. null for a
 * key the tree does not use.
 */
export function keyAction(rows: Row[], at: number, key: string): { focus: number } | { open: boolean } | { select: true } | null {
	const { span, parent, expanded } = rows[at];
	switch (key) {
		case "ArrowDown":
			return { focus: Math.min(at + 1, rows.length - 1) };
		case "ArrowUp":
			return { focus: Math.max(at - 1, 0) };
		case "Home":
			return { focus: 0 };
		case "End":
			return { focus: rows.length - 1 };
		case "ArrowRight":
			// An open span's first child is the row after it.
			return parent && !expanded ? { open: true } : { focus: parent ? at + 1 : at };
		case "ArrowLeft": {
			if (parent && expanded) {
				return { open: false };
			}
			const up = rows.findIndex((row) => row.span.index === span.parent);
			return { focus: up === -1 ? at : up };
		}
		case "Enter":
		case " ":
			return { select: true };
		default:
			return null;
	}
}

/** Where a span's bar sits on the trace's time line, as shares of its width. */
export function placement(span: Span, total: number): { left: number; width: number } {
	if (total <= 0) {
		return { left: 0, width: 0 };
	}
	const left = Math.min(1, Math.max(0, span.start / total));
	return { left, width: Math.min(1 - left, Math.max(0, span.duration / total)) };
}

/**
 * Where a bar's duration is written: after the bar when a third of the lane
 * is free there, else before it, else inside the bar's right end.
 */
export function labelSide(span: Span, total: number): "after" | "before" | "inside" {
	const { left, width } = placement(span, total);
	if (1 - left - width >= 0.3) {
		return "after";
	}
	return left >= 0.3 ? "before" : "inside";
}

/** Ticks of the time ruler, in nanoseconds from the trace's start: a round step, about five of them. */
export function rulerTicks(total: number): number[] {
	if (!(total > 0)) {
		return [0];
	}
	const rough = total / 5;
	const magnitude = 10 ** Math.floor(Math.log10(rough));
	const step = [1, 2, 5, 10].map((factor) => factor * magnitude).find((candidate) => candidate >= rough) ?? 10 * magnitude;
	const ticks: number[] = [];
	for (let tick = 0; tick <= total + step * 1e-9; tick += step) {
		ticks.push(tick);
	}
	return ticks;
}

/** Pixels kept clear between two ruler labels. */
const RULER_GAP = 6;

/**
 * The ruler's labeled ticks for a lane `width` pixels wide, with `measure`
 * giving a label's width in pixels: the finest round step whose labels fit
 * without touching. A label sits right of its tick, or left of it (end) when
 * it would leave the lane; 4 pixels of tick and padding go with each.
 */
export function rulerMarks(total: number, width: number, measure: (label: string) => number, locale?: string): { at: number; share: number; label: string; end: boolean }[] {
	const marks = (ticks: number[]): { at: number; share: number; label: string; end: boolean; left: number; right: number }[] =>
		ticks.map((at) => {
			const share = total > 0 ? at / total : 0;
			const label = formatDuration(at, locale);
			const room = measure(label) + 4;
			const x = share * width;
			const end = x + room > width;
			return { at, share, label, end, left: end ? x - room : x, right: end ? x : x + room };
		});
	const fits = (list: ReturnType<typeof marks>): boolean => list.every((mark, index) => mark.left >= 0 && mark.right <= width && (index === 0 || mark.left >= list[index - 1].right + RULER_GAP));
	let ticks = rulerTicks(total);
	while (ticks.length > 1 && !fits(marks(ticks))) {
		// The next round step: 1, 2, 5, 10, 20, 50, ...
		const step = ticks[1];
		const magnitude = 10 ** Math.floor(Math.log10(step) + 1e-9);
		const next = [2, 5, 10].map((factor) => factor * magnitude).find((candidate) => candidate > step * (1 + 1e-9)) ?? 10 * magnitude;
		ticks = [];
		for (let tick = 0; tick <= total + next * 1e-9; tick += next) {
			ticks.push(tick);
		}
	}
	return marks(ticks).map(({ at, share, label, end }) => ({ at, share, label, end }));
}

const OUTSIDE_WORDS: Record<NonNullable<Span["outside"]>, string> = {
	before: "starts before its parent",
	after: "ends after its parent",
	both: "starts before its parent and ends after it",
};

/** A row read aloud: what the span is, how long it took, where it sits, and what is wrong with it. */
export function rowLabel(span: Span, locale?: string): string {
	const start = span.start === 0 ? "at the start of the trace" : `${formatDuration(span.start, locale)} into the trace`;
	const parts = [`${span.service}: ${span.name}`, `${formatDuration(span.duration, locale)}, starting ${start}`];
	if (span.error) {
		parts.push("error");
	}
	if (span.placeholder) {
		parts.push("SigNoz has no record of this span");
	}
	if (span.orphan) {
		parts.push("its parent span is not in this result");
	}
	if (span.outside) {
		parts.push(OUTSIDE_WORDS[span.outside]);
	}
	if (span.children.length > 0) {
		parts.push(plural(span.children.length, "child span", "child spans"));
	}
	const unloaded = unloadedWords(span, locale);
	if (unloaded) {
		parts.push(unloaded);
	}
	return parts.join(". ");
}

/** What a row says of the spans below it that the result does not hold, or "" when it holds them all. */
export function unloadedWords(span: Span, locale?: string): string {
	if (span.unloaded === null) {
		return "the spans below it are not loaded";
	}
	if (span.unloaded === 0) {
		return "";
	}
	return `${formatNumber(span.unloaded, locale, "exact")} ${span.unloaded === 1 ? "span below it is" : "spans below it are"} not loaded`;
}

/** The details of one span, as label and value, for the panel a selection opens. */
export function spanDetails(span: Span, trace: Trace, locale?: string): [string, string][] {
	const parent = span.parent === null ? null : trace.spans[span.parent];
	const details: [string, string][] = [
		["Service", span.service],
		["Span", span.name],
		["Duration", formatDuration(span.duration, locale)],
		["Start", `${span.unknownStart ? "unknown" : formatDuration(span.start, locale)} into the trace${span.timestamp === "" ? "" : ` (${span.timestamp})`}`],
		["Kind", span.kind || "not recorded"],
		["Status", `${span.status || "not recorded"}${span.statusMessage === "" ? "" : `: ${span.statusMessage}`}${span.error && span.status.toLowerCase() !== "error" ? " (marked as an error)" : ""}`],
		["Span ID", span.id || "none"],
		["Parent span ID", span.parentId === "" ? "none: a root span" : `${span.parentId}${span.orphan ? " (not in this result)" : parent ? ` (${parent.service}: ${parent.name})` : ""}`],
		["Trace ID", span.traceId || trace.traceId],
	];
	if (span.outside) {
		details.push(["Timing", `This span ${OUTSIDE_WORDS[span.outside]}.`]);
	}
	if (span.placeholder) {
		details[0] = ["Service", "none: SigNoz has no record of this span, only of the spans that name it as their parent"];
	}
	const unloaded = unloadedWords(span, locale);
	if (unloaded) {
		details.push(["Not loaded", `${unloaded.charAt(0).toUpperCase()}${unloaded.slice(1)}. This view cannot load them.`]);
	}
	return details;
}
