// Turns a signoz_render_trace call (its arguments and its result) into the
// rows of a waterfall. Plain data in and out, so it runs under `node --test`.
//
// The result holds SigNoz's trace detail routes as signoz_get_trace_details
// reads them (pkg/types/spantypes trace_summary.go, trace_span_list.go and
// span.go at the pinned release):
//
//   summary                                    GET /traces/{id}/summary
//     .startTimestampMillis, .endTimestampMillis   the whole trace, Unix milliseconds
//     .totalSpansCount, .totalErrorSpansCount, .hasMissingSpans
//   items[]                                    a span list in tree order: each span, then the spans below it
//     .span   .span_id, .parent_span_id, .trace_id, .name, .kind_string, .time_unix (Unix ms),
//             .duration_nano, .has_error, .status_code_string, .status_message,
//             .resource (service.name only), .attributes and .events (empty: not selected), .references
//     .treeStats  .level (0 for a root), .subtreeSpanCount (spans below it), .childCount
//     .unmarkedFailureKind                     set when a span reports a failure without the error flag
//   total                                      the spans items was cut from
//   spanId, ancestors[], span                  with spanId: the span's parents from the root down
//                                              (list items), and the span with every attribute and event
//   pagination.nextCall                        the signoz_get_trace_details call that reads the rest
//
// SigNoz puts a span whose parent it has no record of at the top of its tree
// (level 0) and keeps that parent's id in parent_span_id.

import { formatDuration, formatNumber } from "../chart/format.ts";

export interface ToolInput {
	traceId?: unknown;
	spanId?: unknown;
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
	/** Place in Trace.spans, unique even when two spans share an id. */
	index: number;
	id: string;
	parentId: string;
	traceId: string;
	name: string;
	service: string;
	kind: string;
	/** The start as an ISO time, or "" when the result has none. */
	timestamp: string;
	/** Nanoseconds from the start of the trace. */
	start: number;
	/** Set when the start could not be read: the span is drawn at the start of the trace. */
	unknownStart: boolean;
	/** Nanoseconds. */
	duration: number;
	error: boolean;
	status: string;
	statusMessage: string;
	/** Why SigNoz calls the span a failure it is not marked as, such as http_5xx, or "". */
	unmarkedFailure: string;
	attributes: [string, string][];
	resource: [string, string][];
	events: SpanEvent[];
	links: SpanLink[];
	/** Set for the span the result holds whole: its attributes and events. A listed span has service.name only. */
	detailsLoaded: boolean;
	/** The span's parent, as an index into Trace.spans, or null for a span drawn at the top level. */
	parent: number | null;
	/** Set when SigNoz has no record of the parent the span names, so it puts the span at the top of its tree. */
	missingParent: boolean;
	/** Set when the span's parent is in the trace but not in this result. */
	parentNotLoaded: boolean;
	/** Where the span runs outside its parent's time. */
	outside: "before" | "after" | "both" | null;
	/** Indexes into Trace.spans, in tree order. */
	children: number[];
	/** 0 at the top level of the drawing. */
	depth: number;
	/** The span's place among its siblings in the drawing, from 1, and how many there are. */
	position: number;
	siblings: number;
	/**
	 * Spans below this one that the result leaves out, counted where they are
	 * cut off: under its children the result does not hold. 0 when it holds
	 * every span below it, null when SigNoz gave no count.
	 */
	unloaded: number | null;
}

export interface Trace {
	traceId: string;
	/** In tree order: each span, then the spans below it. index is the place in this list. */
	spans: Span[];
	/** Nanoseconds from the trace's start to its end. */
	total: number;
	/** The trace's start as an ISO time and in Unix seconds, or null when no start could be read. */
	startText: string;
	startSeconds: number | null;
	/** Services in the order the tree first shows them. */
	services: string[];
	/** Spans in the whole trace: SigNoz's count when it gave one, else the spans in the result. */
	totalSpans: number;
	/** Set when the result holds part of the trace, which this view cannot load more of. */
	partial: boolean;
	/** The span the call centered the waterfall on, as an index into spans, or null. The view opens on it. */
	focus: number | null;
	/** What a reader should know about what the waterfall shows and leaves out. */
	notes: string[];
}

export type View =
	| { kind: "trace"; title: string; trace: Trace }
	| { kind: "empty"; title: string; message: string }
	| { kind: "error"; title: string; message: string }
	| { kind: "unsupported"; title: string; message: string };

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

function finiteNumber(value: unknown): number | null {
	return typeof value === "number" && Number.isFinite(value) ? value : null;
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

function plural(count: number, one: string, many: string): string {
	return `${formatNumber(count, undefined, "exact")} ${count === 1 ? one : many}`;
}

/** A trace ID as signoz_render_trace reads it: lower case, without dashes, or the trace ID of a traceparent header. */
export function cleanTraceId(raw: string): string {
	const value = raw.trim().toLowerCase();
	const header = /^[0-9a-f]{2}-([0-9a-f]{32})-[0-9a-f]{16}-[0-9a-f]{2}$/.exec(value);
	return header ? header[1] : value.replaceAll("-", "");
}

/** One span of the result with its place in SigNoz's tree, before it is drawn. */
interface Entry {
	span: Json;
	level: number;
	/** Spans below it in the trace, or null when SigNoz gave no count. */
	subtree: number | null;
	unmarkedFailure: string;
	detailsLoaded: boolean;
}

/** A list item this view reads: a span with its id, and its level in SigNoz's tree. The server logs any other. */
function readItem(item: unknown): Entry | null {
	if (!isObject(item) || !isObject(item.span) || !isObject(item.treeStats)) {
		return null;
	}
	const level = finiteNumber(item.treeStats.level);
	if (asString(item.span.span_id) === "" || level === null || level < 0) {
		return null;
	}
	return { span: item.span, level, subtree: finiteNumber(item.treeStats.subtreeSpanCount), unmarkedFailure: asString(item.unmarkedFailureKind), detailsLoaded: false };
}

const FAILURE_WORDS: Record<string, string> = {
	http_4xx: "an HTTP 4xx response",
	http_5xx: "an HTTP 5xx response",
	grpc_status: "a gRPC status other than OK",
	exception_event: "an exception event",
};

/**
 * The waterfall of a signoz_render_trace result: its spans in SigNoz's tree
 * order, each under the nearest span above it one level up, placed against
 * the whole trace's time. A span with spans below it that the result does not
 * hold says how many.
 */
function buildTrace(envelope: Json, inputTraceId: string): View {
	const summary = isObject(envelope.summary) ? envelope.summary : {};
	const focusData = isObject(envelope.span) && asString(envelope.span.span_id) !== "" ? envelope.span : null;
	const listed = [...asArray(envelope.ancestors), ...asArray(envelope.items)];
	const entries: Entry[] = [];
	const ancestors = asArray(envelope.ancestors).map(readItem).filter((entry): entry is Entry => entry !== null);
	entries.push(...ancestors);
	const below = finiteNumber(envelope.total);
	if (focusData) {
		// The span's own place: one level below its nearest parent, with the spans below it that SigNoz counted.
		const parent = ancestors.at(-1);
		entries.push({ span: focusData, level: parent ? parent.level + 1 : 0, subtree: below, unmarkedFailure: "", detailsLoaded: true });
	}
	const items = asArray(envelope.items).map(readItem).filter((entry): entry is Entry => entry !== null);
	entries.push(...items);
	const unread = listed.length - ancestors.length - items.length;

	const traceId = asString(entries[0]?.span.trace_id) || cleanTraceId(inputTraceId);
	const title = traceId === "" ? "Trace" : `Trace ${traceId}`;
	if (entries.length === 0) {
		return unread === 0
			? { kind: "empty", title, message: "SigNoz returned no spans for this trace ID." }
			: { kind: "unsupported", title, message: `SigNoz returned ${plural(unread, "span that is", "spans that are")} not in a shape this view can read.` };
	}

	const starts = entries.map((entry) => finiteNumber(entry.span.time_unix));
	// Reductions, not spreads: a result can hold more spans than a call takes arguments.
	const firstMillis = starts.reduce<number | null>((first, start) => (start !== null && (first === null || start < first) ? start : first), null);
	const boundStart = finiteNumber(summary.startTimestampMillis);
	const boundEnd = finiteNumber(summary.endTimestampMillis);
	// SigNoz's bounds hold the whole trace, also the spans the result leaves out.
	const bounded = boundStart !== null && boundEnd !== null && boundEnd >= boundStart && (firstMillis === null || boundStart <= firstMillis);
	const startMillis = bounded ? boundStart : firstMillis;
	const top = entries.reduce((lowest, entry) => Math.min(lowest, entry.level), Number.POSITIVE_INFINITY);

	const spans: Span[] = [];
	// lastAt[depth] is the latest span at that depth: the parent of the next span one level down.
	const lastAt: number[] = [];
	entries.forEach((entry, index) => {
		const data = entry.span;
		const depth = entry.level - top;
		const parent = depth > 0 && lastAt[depth - 1] !== undefined ? lastAt[depth - 1] : null;
		lastAt[depth] = index;
		lastAt.length = depth + 1;
		const resource = isObject(data.resource) ? data.resource : {};
		const status = asString(data.status_code_string);
		const start = starts[index];
		const startNanos = start === null ? null : start * 1e6;
		const parentId = asString(data.parent_span_id);
		spans.push({
			index,
			id: asString(data.span_id),
			parentId,
			traceId: asString(data.trace_id),
			name: asString(data.name) || "(no name)",
			service: asString(resource["service.name"]) || "(unknown service)",
			kind: asString(data.kind_string),
			timestamp: start === null ? "" : new Date(start).toISOString(),
			start: start === null || startMillis === null ? 0 : (start - startMillis) * 1e6,
			unknownStart: start === null,
			duration: nonNegative(data.duration_nano),
			error: data.has_error === true || status.toLowerCase() === "error",
			status,
			statusMessage: asString(data.status_message),
			unmarkedFailure: entry.unmarkedFailure,
			attributes: pairs(data.attributes),
			resource: pairs(resource),
			events: asArray(data.events)
				.filter(isObject)
				.map((event) => {
					const time = nonNegative(event.timeUnixNano);
					return {
						name: asString(event.name) || "(no name)",
						offset: time > 0 && startNanos !== null ? time - startNanos : null,
						attributes: pairs(event.attributeMap ?? event.attributes),
					};
				}),
			links: asArray(data.references)
				.filter(isObject)
				.map((ref) => ({ traceId: asString(ref.traceId), spanId: asString(ref.spanId), refType: asString(ref.refType) })),
			detailsLoaded: entry.detailsLoaded,
			parent,
			missingParent: entry.level === 0 && parentId !== "",
			parentNotLoaded: entry.level > 0 && parent === null,
			outside: null,
			children: [],
			depth,
			position: 1,
			siblings: 1,
			unloaded: 0,
		});
		if (parent !== null) {
			spans[parent].children.push(index);
		}
	});

	const roots = spans.filter((span) => span.parent === null).map((span) => span.index);
	spans.forEach((span, index) => {
		const siblings = span.parent === null ? roots : spans[span.parent].children;
		span.position = siblings.indexOf(index) + 1;
		span.siblings = siblings.length;
		// What the children here do not account for is under spans the result does not hold.
		const subtree = entries[index].subtree;
		const counted = span.children.map((child) => entries[child].subtree);
		span.unloaded = subtree === null || counted.some((count) => count === null) ? null : Math.max(0, subtree - counted.reduce<number>((sum, count) => sum + 1 + (count as number), 0));
	});
	// Starts are whole milliseconds, so an end within a millisecond past its parent's may not be past it.
	for (const span of spans) {
		if (span.parent !== null) {
			const parent = spans[span.parent];
			const before = span.start < parent.start;
			const after = span.start + span.duration - (parent.start + parent.duration) >= 1e6;
			span.outside = before && after ? "both" : before ? "before" : after ? "after" : null;
		}
	}

	const lastEnd = spans.reduce((last, span) => Math.max(last, span.start + span.duration), 0);
	const boundLength = bounded ? ((boundEnd as number) - (boundStart as number)) * 1e6 : 0;
	const totalSpans = finiteNumber(summary.totalSpansCount) ?? spans.length;
	const focus = focusData ? ancestors.length : null;
	const missing = Math.max(0, totalSpans - spans.length);

	const notes: string[] = [];
	if (focus !== null) {
		const shown = spans[focus];
		notes.push(
			`The waterfall opens on ${shown.service}: ${shown.name}, with ${plural(ancestors.length, "parent", "parents")} above it and ${(below ?? items.length) === 0 ? "no spans below it" : `${formatNumber(items.length, undefined, "exact")} of the ${formatNumber(below ?? items.length, undefined, "exact")} spans below it`}. ` +
				`The trace has ${plural(totalSpans, "span", "spans")}; the other ${formatNumber(missing, undefined, "exact")} are not loaded, and this view cannot load them.`,
		);
	} else if (missing > 0) {
		notes.push(`${formatNumber(spans.length, undefined, "exact")} of this trace's ${formatNumber(totalSpans, undefined, "exact")} spans are loaded, from the root in tree order. The other ${formatNumber(missing, undefined, "exact")} are not, and this view cannot load them.`);
	}
	if (spans.some((span) => span.unloaded !== 0)) {
		notes.push("A span marked with a count, such as “+12”, has that many spans below it that are not loaded. signoz_render_trace with that span's ID draws them.");
	}
	const cutAbove = spans.filter((span) => span.parentNotLoaded).length;
	if (cutAbove > 0) {
		notes.push(`The waterfall starts below the root: the spans above ${cutAbove === 1 ? "its first span" : "its top spans"} are not loaded.`);
	}
	const orphans = spans.filter((span) => span.missingParent).length;
	if (orphans > 0) {
		notes.push(`${plural(orphans, "span names a parent", "spans name a parent")} SigNoz has no record of, so ${orphans === 1 ? "it is" : "they are"} drawn at the top level and marked.`);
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
		total: Math.max(boundLength, lastEnd),
		startText: startMillis === null ? "" : new Date(startMillis).toISOString(),
		startSeconds: startMillis === null ? null : startMillis / 1000,
		services: [...new Set(spans.map((span) => span.service))],
		totalSpans,
		partial: missing > 0,
		focus,
		notes,
	};
	return { kind: "trace", title, trace };
}

/**
 * Builds the view for a finished call. It never throws: a host mounts the view
 * for every call, including ones that failed.
 */
export function buildView(input: ToolInput | undefined, result: ToolResult): View {
	const inputTraceId = asString(input?.traceId);
	const title = pendingTitle(input);
	const blocks = textBlocks(result);
	if (result.isError === true) {
		return { kind: "error", title, message: blocks.join("\n\n").trim() || "The trace could not be read, and the result says nothing more." };
	}
	const envelope = isObject(result.structuredContent) ? result.structuredContent : parseJsonObject(blocks[0] ?? "");
	if (!envelope || !Array.isArray(envelope.items) || !isObject(envelope.summary)) {
		return { kind: "unsupported", title, message: "This result holds no spans in a shape this view reads." };
	}
	return buildTrace(envelope, inputTraceId);
}

/** The title to show while the trace is still being read. */
export function pendingTitle(input: ToolInput | undefined): string {
	const traceId = cleanTraceId(asString(input?.traceId));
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
	if (span.missingParent) {
		parts.push("SigNoz has no record of its parent span");
	}
	if (span.parentNotLoaded) {
		parts.push("its parent span is not loaded");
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
	const parentNote = span.missingParent ? " (SigNoz has no record of it)" : span.parentNotLoaded ? " (not loaded)" : parent ? ` (${parent.service}: ${parent.name})` : "";
	const details: [string, string][] = [
		["Service", span.service],
		["Span", span.name],
		["Duration", formatDuration(span.duration, locale)],
		["Start", `${span.unknownStart ? "unknown" : formatDuration(span.start, locale)} into the trace${span.timestamp === "" ? "" : ` (${span.timestamp})`}`],
		["Kind", span.kind || "not recorded"],
		["Status", `${span.status || "not recorded"}${span.statusMessage === "" ? "" : `: ${span.statusMessage}`}${span.error && span.status.toLowerCase() !== "error" ? " (marked as an error)" : ""}`],
		["Span ID", span.id || "none"],
		["Parent span ID", span.parentId === "" ? "none: a root span" : `${span.parentId}${parentNote}`],
		["Trace ID", span.traceId || trace.traceId],
	];
	if (span.unmarkedFailure !== "") {
		details.push(["Failure", `Not marked as an error, but SigNoz found ${FAILURE_WORDS[span.unmarkedFailure] ?? span.unmarkedFailure}.`]);
	}
	if (span.outside) {
		details.push(["Timing", `This span ${OUTSIDE_WORDS[span.outside]}.`]);
	}
	const traceId = span.traceId || trace.traceId;
	if (!span.detailsLoaded) {
		details.push(["Attributes and events", `Not in this result, which lists each span with its service only. signoz_get_trace_details with traceId ${traceId} and spanId ${span.id} returns them.`]);
	}
	const unloaded = unloadedWords(span, locale);
	if (unloaded) {
		details.push(["Not loaded", `${unloaded.charAt(0).toUpperCase()}${unloaded.slice(1)}. This view cannot load them; signoz_render_trace with traceId ${traceId} and spanId ${span.id} draws them.`]);
	}
	return details;
}
