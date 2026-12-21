// Turns a signoz_render_trace call (its arguments and its result) into the
// rows of a waterfall. Plain data in and out, so it runs under `node --test`.
//
// The result holds SigNoz's trace detail routes as signoz_get_trace_details
// reads them (pkg/types/spantypes trace_summary.go, trace_span_list.go and
// span.go at the pinned release):
//
//   traceId                                    the trace, as the server cleaned the argument
//   summary                                    GET /traces/{id}/summary
//     .startTimestampMillis, .endTimestampMillis   the whole trace, Unix milliseconds
//     .totalSpansCount, .totalErrorSpansCount, .hasMissingSpans
//   traceSpanCount                             the spans of the whole trace
//   items[]                                    a span list in tree order: each span, then the spans below it,
//                                              each compact: what the waterfall draws and nothing else
//     .span   .span_id, .parent_span_id, .name, service.name, .kind_string, .time_unix (Unix ms),
//             .duration_nano, .has_error, .status_code_string, .status_message
//     .treeStats  .level (0 for a root), .subtreeSpanCount (spans below it), .childCount
//     .unmarkedFailureKind                     set when a span reports a failure without the error flag
//   pagination                                 hasMore, and nextCall: the signoz_get_trace_details call
//                                              that lists the spans after the last item
//   with spanId:
//   spanId, span                               the span whole (attributes, resource, events, references),
//                                              or as much as fits
//   spanPagination                             hasMore, omitted (entries left out of each part), cutValues,
//                                              and nextCall, which returns the span whole or in parts
//   ancestors[], ancestorCount                 the nearest parents, compact, listed from the root down
//   ancestorPagination                         hasMore, and nextCall for the parents above them
//   descendantCount                            the spans below the span; items lists the first of them
//   highlights                                 only when items leaves spans out: SigNoz's highlights of the
//                                              whole trace, each a list of compact items with its total
//     .errorOrigins       error spans with no failing direct child
//     .unmarkedFailures   failures not marked as errors (.unmarkedFailureKind)
//     .timeSpent          the longest span of each group of same-name siblings, most summed own time
//                         first (.treeStats.sameNameSiblings.spanCount and .ownTimeNano; a span
//                         without sameNameSiblings is a group of one, with .treeStats.ownTimeNano)
//
// SigNoz puts a span at the top of its tree (level 0), keeping the parent's id
// in parent_span_id, when it has no record of the parent or when it cuts the
// span out of a loop of parents.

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
	/** Set for the span the result holds with its details: its attributes and events. A compact span has none. */
	detailsLoaded: boolean;
	/** The span's parent, as an index into Trace.spans, or null for a span drawn at the top level. */
	parent: number | null;
	/**
	 * Why SigNoz puts a span that names a parent at the top of its tree, or null
	 * for a span that does not: SigNoz has no record of the parent ("missing"),
	 * the parent is in the trace, so SigNoz cut the span out of a loop of
	 * parents ("loop"), or this result cannot tell ("unknown").
	 */
	rootReason: "missing" | "loop" | "unknown" | null;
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
	/** What the focused span gave up to fit the result, or null when the result holds it whole. */
	focusCut: FocusCut | null;
	/** Whether the result names the call that lists the spans after its last item, and the parents above its first. */
	listContinues: boolean;
	ancestorsContinue: boolean;
	/** What a reader should know about what the waterfall shows and leaves out. */
	notes: string[];
	/** SigNoz's highlights of the whole trace, drawn above the tree, or null when the result has none. */
	highlights: Highlights | null;
	/**
	 * Set when the result should hold highlights and does not: the server asks
	 * SigNoz for them for a drawing from the root that leaves spans out, and
	 * sends the drawing without them when SigNoz cannot give them.
	 */
	highlightsUnread: boolean;
}

/** What the focused span gave up to fit the result, as spanPagination says. */
export interface FocusCut {
	/** Entries left out of each part of the span, such as attributes or events. */
	omitted: Record<string, number>;
	/** Values cut short. */
	cutValues: number;
	/** Set when the call that returns the span whole returns its JSON in parts. */
	inParts: boolean;
}

/** Why SigNoz highlights a span: the view it is in, and what that view says of it. */
export type HighlightReason =
	| { view: "errorOrigins" }
	| { view: "unmarkedFailures"; kind: string }
	/** The span is the longest of a group of same-name siblings: how many, and their own time in all, in nanoseconds (null when not given). */
	| { view: "timeSpent"; spanCount: number; ownTime: number | null };

/** A span SigNoz highlights, once however many views name it. */
export interface Highlight {
	id: string;
	parentId: string;
	name: string;
	service: string;
	kind: string;
	/** Nanoseconds from the start of the trace, and whether the start could be read. */
	start: number;
	unknownStart: boolean;
	timestamp: string;
	duration: number;
	error: boolean;
	status: string;
	statusMessage: string;
	/** Every view that names the span, in the order of HIGHLIGHT_VIEWS. */
	reasons: HighlightReason[];
	/** The span's place in Trace.spans when the result loads it, else null. */
	loaded: number | null;
}

/** A view of the highlights: how many of its spans the result holds, of SigNoz's total. */
export interface HighlightList {
	view: HighlightReason["view"];
	shown: number;
	total: number;
}

export interface Highlights {
	/** In the order the views name them: error origins, then unmarked failures, then time spent. */
	items: Highlight[];
	lists: HighlightList[];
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

/** Words as a sentence lists them: "a", "a and b", "a, b, and c". */
function joinWords(words: string[]): string {
	return words.length <= 2 ? words.join(" and ") : `${words.slice(0, -1).join(", ")}, and ${words[words.length - 1]}`;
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

/** The same failures, short, for a highlight's label. */
const FAILURE_LABELS: Record<string, string> = { http_4xx: "HTTP 4xx", http_5xx: "HTTP 5xx", grpc_status: "gRPC status", exception_event: "exception event" };

/** The highlights views, in the order a span's reasons and the rows are listed, with their words. */
const HIGHLIGHT_VIEWS: { view: HighlightReason["view"]; one: string; many: string }[] = [
	{ view: "errorOrigins", one: "error origin", many: "error origins" },
	{ view: "unmarkedFailures", one: "unmarked failure", many: "unmarked failures" },
	{ view: "timeSpent", one: "time-spent group", many: "time-spent groups" },
];

/** The highlights a result holds, before they are placed: each span's data with its reasons, and each view's counts. */
interface MarkedSpans {
	entries: { span: Json; reasons: HighlightReason[] }[];
	lists: HighlightList[];
}

/** Reads the result's highlights, or null when it has none. A span without an id is left out. */
function readHighlights(value: unknown): MarkedSpans | null {
	if (!isObject(value)) {
		return null;
	}
	const byId = new Map<string, { span: Json; reasons: HighlightReason[] }>();
	const lists: HighlightList[] = [];
	for (const { view } of HIGHLIGHT_VIEWS) {
		const list = isObject(value[view]) ? value[view] : null;
		if (!list) {
			continue;
		}
		const items = asArray(list.items).filter((item): item is Json => isObject(item) && isObject(item.span) && asString(item.span.span_id) !== "");
		lists.push({ view, shown: items.length, total: Math.max(items.length, nonNegative(list.total)) });
		for (const item of items) {
			const span = item.span as Json;
			const stats = isObject(item.treeStats) ? item.treeStats : {};
			const group = isObject(stats.sameNameSiblings) ? stats.sameNameSiblings : null;
			const reason: HighlightReason =
				view === "errorOrigins"
					? { view }
					: view === "unmarkedFailures"
						? { view, kind: asString(item.unmarkedFailureKind) }
						: { view, spanCount: group ? Math.max(1, nonNegative(group.spanCount)) : 1, ownTime: finiteNumber(group ? group.ownTimeNano : stats.ownTimeNano) };
			const id = asString(span.span_id);
			const known = byId.get(id);
			if (known) {
				known.reasons.push(reason);
			} else {
				byId.set(id, { span, reasons: [reason] });
			}
		}
	}
	return { entries: [...byId.values()], lists };
}

/** Places each highlighted span against the trace's start, and finds it among the spans the result loads. */
function placeHighlights(marked: MarkedSpans, spans: Span[], startMillis: number | null): Highlights {
	const loadedAt = new Map<string, number>();
	for (const span of spans) {
		if (!loadedAt.has(span.id)) {
			loadedAt.set(span.id, span.index);
		}
	}
	const items = marked.entries.map(({ span, reasons }): Highlight => {
		const start = finiteNumber(span.time_unix);
		const status = asString(span.status_code_string);
		const resource = isObject(span.resource) ? span.resource : {};
		const id = asString(span.span_id);
		return {
			id,
			parentId: asString(span.parent_span_id),
			name: asString(span.name) || "(no name)",
			service: asString(span["service.name"]) || asString(resource["service.name"]) || "(unknown service)",
			kind: asString(span.kind_string),
			start: start === null || startMillis === null ? 0 : Math.max(0, (start - startMillis) * 1e6),
			unknownStart: start === null,
			timestamp: start === null ? "" : new Date(start).toISOString(),
			duration: nonNegative(span.duration_nano),
			error: span.has_error === true || status.toLowerCase() === "error",
			status,
			statusMessage: asString(span.status_message),
			reasons,
			loaded: loadedAt.get(id) ?? null,
		};
	});
	return { items, lists: marked.lists };
}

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
	const below = finiteNumber(envelope.descendantCount);
	if (focusData) {
		// The span's own place: one level below its nearest parent, with the spans below it that SigNoz counted.
		// With no parent listed, its level is how many parents it has: a parent page SigNoz returned empty
		// leaves it below parents not loaded, not at the top of the trace.
		const parent = ancestors.at(-1);
		const level = parent ? parent.level + 1 : (finiteNumber(envelope.ancestorCount) ?? 0);
		entries.push({ span: focusData, level, subtree: below, unmarkedFailure: "", detailsLoaded: true });
	}
	const items = asArray(envelope.items).map(readItem).filter((entry): entry is Entry => entry !== null);
	entries.push(...items);
	const unread = listed.length - ancestors.length - items.length;

	const traceId = asString(envelope.traceId) || asString(entries[0]?.span.trace_id) || cleanTraceId(inputTraceId);
	const title = traceId === "" ? "Trace" : `Trace ${traceId}`;
	if (entries.length === 0) {
		return unread === 0
			? { kind: "empty", title, message: "SigNoz returned no spans for this trace ID." }
			: { kind: "unsupported", title, message: `SigNoz returned ${plural(unread, "span that is", "spans that are")} not in a shape this view can read.` };
	}

	const starts = entries.map((entry) => finiteNumber(entry.span.time_unix));
	const marked = readHighlights(envelope.highlights);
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
			// A compact span has its service.name on the span; a whole one in its resource.
			service: asString(data["service.name"]) || asString(resource["service.name"]) || "(unknown service)",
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
			rootReason: null,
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

	const highlights = marked ? placeHighlights(marked, spans, startMillis) : null;
	// The server's own test (trace_render.go): from the root, SigNoz listed spans, and the result holds fewer than the trace has.
	// The count is of the items the result lists, read or not, as the server counts them.
	const listedItems = asArray(envelope.items).length;
	// Highlights sit against SigNoz's bounds of the whole trace, as the spans do. Those bounds are whole
	// milliseconds, so the ruler also reaches the end of a highlighted span the tree does not hold.
	const lastEnd = Math.max(
		spans.reduce((last, span) => Math.max(last, span.start + span.duration), 0),
		(highlights?.items ?? []).reduce((last, item) => Math.max(last, item.start + item.duration), 0),
	);
	const boundLength = bounded ? ((boundEnd as number) - (boundStart as number)) * 1e6 : 0;
	const totalSpans = finiteNumber(envelope.traceSpanCount) ?? finiteNumber(summary.totalSpansCount) ?? spans.length;
	const highlightsUnread = focusData === null && asString(envelope.spanId) === "" && listedItems > 0 && listedItems < totalSpans && !isObject(envelope.highlights);
	const focus = focusData ? ancestors.length : null;
	const missing = Math.max(0, totalSpans - spans.length);

	// SigNoz cuts a loop of parents into roots that keep their parent's id, and puts a span whose parent it
	// has no record of at the top too. A parent the result holds, or the span itself, can only be a loop;
	// so can any parent when SigNoz says no span lacks one. Otherwise only a whole trace tells them apart.
	const ids = new Set(spans.map((span) => span.id));
	for (const [index, span] of spans.entries()) {
		if (entries[index].level !== 0 || span.parentId === "") {
			continue;
		}
		span.rootReason = ids.has(span.parentId) || summary.hasMissingSpans === false ? "loop" : missing === 0 ? "missing" : "unknown";
	}

	const spanPagination = isObject(envelope.spanPagination) ? envelope.spanPagination : null;
	const omitted = isObject(spanPagination?.omitted) ? spanPagination.omitted : {};
	const nextSpan = isObject(spanPagination?.nextCall) && isObject(spanPagination.nextCall.arguments) ? spanPagination.nextCall.arguments : {};
	const focusCut: FocusCut | null =
		focus !== null && spanPagination?.hasMore === true
			? {
					omitted: Object.fromEntries(Object.entries(omitted).flatMap(([part, count]) => (typeof count === "number" && count > 0 ? [[part, count]] : []))),
					cutValues: nonNegative(spanPagination.cutValues),
					inParts: asString(nextSpan.cursor) !== "",
				}
			: null;
	const continues = (pagination: unknown): boolean => isObject(pagination) && pagination.hasMore === true && isObject(pagination.nextCall);
	const listContinues = continues(envelope.pagination);
	const ancestorsContinue = continues(envelope.ancestorPagination);

	const notes: string[] = [];
	if (focus !== null) {
		const shown = spans[focus];
		notes.push(
			`The waterfall opens on ${shown.service}: ${shown.name}, with ${plural(ancestors.length, "parent", "parents")} above it and ${(below ?? items.length) === 0 ? "no spans below it" : `${formatNumber(items.length, undefined, "exact")} of the ${formatNumber(below ?? items.length, undefined, "exact")} spans below it`}. ` +
				`The trace has ${plural(totalSpans, "span", "spans")}${missing === 0 ? "." : `; the other ${formatNumber(missing, undefined, "exact")} are not loaded, and this view cannot load them.`}`,
		);
	} else if (missing > 0) {
		notes.push(`${formatNumber(spans.length, undefined, "exact")} of this trace's ${formatNumber(totalSpans, undefined, "exact")} spans are loaded, from the root in tree order. The other ${formatNumber(missing, undefined, "exact")} are not, and this view cannot load them.`);
	}
	if (spans.some((span) => span.unloaded !== 0)) {
		const after = listContinues ? (focus === null ? " The tool result's pagination.nextCall lists the spans after the last one drawn." : " The tool result's pagination.nextCall lists the rest of the spans below the span it opens on.") : "";
		notes.push(`A span marked with a count, such as “+12”, has that many spans below it that are not loaded.${after} signoz_render_trace with another span's ID draws the spans below that span.`);
	}
	const cutAbove = spans.filter((span) => span.parentNotLoaded).length;
	if (cutAbove > 0) {
		notes.push(`The waterfall starts below the root: the spans above ${cutAbove === 1 ? "its first span" : "its top spans"} are not loaded.${ancestorsContinue ? " The tool result's ancestorPagination.nextCall lists them." : ""}`);
	}
	const orphans = spans.filter((span) => span.rootReason !== null);
	const missed = orphans.filter((span) => span.rootReason === "missing").length;
	if (missed > 0) {
		notes.push(`${plural(missed, "span names a parent", "spans name a parent")} SigNoz has no record of, so ${missed === 1 ? "it is" : "they are"} drawn at the top level and marked.`);
	}
	const looped = orphans.filter((span) => span.rootReason === "loop").length;
	if (looped > 0) {
		notes.push(`${plural(looped, "span names a parent", "spans name parents")} in the trace, but SigNoz lists ${looped === 1 ? "it" : "them"} at the top level, as it does to break a loop of parents. ${looped === 1 ? "It is" : "They are"} drawn there and marked.`);
	}
	const unsure = orphans.filter((span) => span.rootReason === "unknown").length;
	if (unsure > 0) {
		notes.push(`${plural(unsure, "span names a parent", "spans name parents")} this result does not hold, and SigNoz lists ${unsure === 1 ? "it" : "them"} at the top level. ${unsure === 1 ? "It is" : "They are"} drawn there and marked.`);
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
		focusCut,
		listContinues,
		ancestorsContinue,
		notes,
		highlights,
		highlightsUnread,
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

/** What the waterfall says when the result should hold SigNoz's highlights of the whole trace and does not. */
export const HIGHLIGHTS_UNREAD = "SigNoz's highlights of the whole trace could not be read, so errors and slow spans outside the loaded spans are not marked.";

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
export function placement(span: { start: number; duration: number }, total: number): { left: number; width: number } {
	if (total <= 0) {
		return { left: 0, width: 0 };
	}
	const left = Math.min(1, Math.max(0, span.start / total));
	return { left, width: Math.min(1 - left, Math.max(0, span.duration / total)) };
}

/**
 * Where a bar's duration is written: after the bar when a third of the lane
 * is free there, else before it, else on the bar's middle, so the label never
 * covers where the bar ends.
 */
export function labelSide(span: { start: number; duration: number }, total: number): "after" | "before" | "inside" {
	const { left, width } = placement(span, total);
	if (1 - left - width >= 0.3) {
		return "after";
	}
	return left >= 0.3 ? "before" : "inside";
}

/** Units a ruler label is written in, as the chart view's formatDuration names them. */
const RULER_UNITS: { size: number; suffix: string }[] = [
	{ size: 1, suffix: "ns" },
	{ size: 1e3, suffix: "µs" },
	{ size: 1e6, suffix: "ms" },
	{ size: 1e9, suffix: "s" },
	{ size: 60e9, suffix: "min" },
	{ size: 3600e9, suffix: "h" },
	{ size: 86_400e9, suffix: "d" },
];

/**
 * The ruler's steps in nanoseconds, finest first: 1, 2, and 5 times a power of
 * ten below a second, then steps that are round on a clock, so a minute or an
 * hour is never split into thirds.
 */
function rulerStep(atLeast: number): number {
	const clock = [1, 2, 5, 10, 15, 20, 30].map((n) => n * 1e9).concat([1, 2, 5, 10, 15, 20, 30].map((n) => n * 60e9), [1, 2, 3, 6, 12].map((n) => n * 3600e9));
	if (atLeast <= 0.5e9) {
		const magnitude = 10 ** Math.floor(Math.log10(Math.max(atLeast, 1)));
		return [1, 2, 5, 10].map((factor) => factor * magnitude).find((candidate) => candidate >= atLeast * (1 - 1e-9)) ?? 10 * magnitude;
	}
	const step = clock.find((candidate) => candidate >= atLeast * (1 - 1e-9));
	if (step !== undefined) {
		return step;
	}
	// Days: 1, 2, 5, 10, 20, 50, ...
	const days = atLeast / 86_400e9;
	const magnitude = 10 ** Math.floor(Math.log10(days));
	return ([1, 2, 5, 10].map((factor) => factor * magnitude).find((candidate) => candidate >= days * (1 - 1e-9)) ?? 10 * magnitude) * 86_400e9;
}

function stepTicks(total: number, step: number): number[] {
	const ticks: number[] = [];
	for (let at = 0; at * step <= total + step * 1e-9; at += 1) {
		ticks.push(at * step);
	}
	return ticks;
}

/** Ticks of the time ruler, in nanoseconds from the trace's start: a round step, about five of them. */
export function rulerTicks(total: number): number[] {
	if (!(total > 0)) {
		return [0];
	}
	return stepTicks(total, rulerStep(total / 5));
}

/**
 * A ruler label: zero as 0, and every other tick in the largest unit that
 * divides the step, so each label is a whole number of that unit (20 min, not
 * 0.333 h; 90 s, not 1.5 min).
 */
function rulerLabel(at: number, step: number, locale?: string): string {
	if (at === 0) {
		return "0";
	}
	const unit = RULER_UNITS.reduce((best, candidate) => (step >= candidate.size && Math.abs(step / candidate.size - Math.round(step / candidate.size)) < 1e-6 ? candidate : best), RULER_UNITS[0]);
	return `${formatNumber(Math.round(at / unit.size), locale, "exact")} ${unit.suffix}`;
}

/** Pixels kept clear between two ruler labels. */
const RULER_GAP = 6;

/**
 * The ruler's labeled ticks for a lane `width` pixels wide, with `measure`
 * giving a label's width in pixels: the finest round step whose labels fit
 * without touching. A label sits right of its tick, or left of it (end) when
 * it would leave the lane; when that does not fit, every label but zero's
 * sits left of its tick, which fits a finer step in a narrow lane. 4 pixels of
 * tick and padding go with each label.
 */
export function rulerMarks(total: number, width: number, measure: (label: string) => number, locale?: string): { at: number; share: number; label: string; end: boolean }[] {
	type Mark = { at: number; share: number; label: string; end: boolean; left: number; right: number };
	const marks = (ticks: number[], step: number, allLeft: boolean): Mark[] =>
		ticks.map((at) => {
			const share = total > 0 ? at / total : 0;
			const label = rulerLabel(at, step, locale);
			const room = measure(label) + 4;
			const x = share * width;
			const end = x + room > width || (allLeft && at > 0);
			return { at, share, label, end, left: end ? x - room : x, right: end ? x : x + room };
		});
	const fits = (list: Mark[]): boolean => list.every((mark, index) => mark.left >= 0 && mark.right <= width && (index === 0 || mark.left >= list[index - 1].right + RULER_GAP));
	let ticks = rulerTicks(total);
	let step = ticks.length > 1 ? ticks[1] : 0;
	for (;;) {
		for (const allLeft of [false, true]) {
			const list = marks(ticks, step, allLeft);
			if (ticks.length <= 1 || fits(list)) {
				return list.map(({ at, share, label, end }) => ({ at, share, label, end }));
			}
		}
		step = rulerStep(step * (1 + 1e-6));
		ticks = stepTicks(total, step);
	}
}

/** Why a span that names a parent is drawn at the top level, in words. */
export const ROOT_WORDS: Record<NonNullable<Span["rootReason"]>, string> = {
	missing: "SigNoz has no record of its parent span",
	loop: "its parent span is in the trace, but SigNoz lists it at the top level to break a loop of parents",
	unknown: "SigNoz lists it at the top level, and its parent span is not in this result",
};

/** The parts of a span that give up entries to fit, in words. */
const PART_WORDS: Record<string, [string, string]> = {
	attributes: ["attribute", "attributes"],
	events: ["event", "events"],
	resource: ["resource attribute", "resource attributes"],
	references: ["link", "links"],
	fields: ["other field", "other fields"],
};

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
	if (span.rootReason !== null) {
		parts.push(ROOT_WORDS[span.rootReason]);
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

/** How many entries of a part of the focused span the result holds, of how many, or null when it holds them all. */
export function partCount(span: Span, trace: Trace, part: "attributes" | "events" | "resource" | "references"): { shown: number; total: number } | null {
	const left = span.index === trace.focus ? (trace.focusCut?.omitted[part] ?? 0) : 0;
	if (left === 0) {
		return null;
	}
	const shown = { attributes: span.attributes.length, events: span.events.length, references: span.links.length, resource: span.resource.length }[part];
	return { shown, total: shown + left };
}

/** The heading of the highlights: each view's count, of SigNoz's total when the result holds fewer. */
export function highlightsHeading(highlights: Highlights, locale?: string): string {
	return HIGHLIGHT_VIEWS.flatMap(({ view, one, many }) => {
		const list = highlights.lists.find((entry) => entry.view === view);
		if (!list) {
			return [];
		}
		if (list.total === 0) {
			return [`no ${many}`];
		}
		const noun = list.total === 1 ? one : many;
		return [list.shown < list.total ? `${formatNumber(list.shown, locale, "exact")} of ${formatNumber(list.total, locale, "exact")} ${noun}` : `${formatNumber(list.total, locale, "exact")} ${noun}`];
	}).join(" · ");
}

/** Why a span is highlighted, short, for the label on its row. */
export function reasonLabel(reason: HighlightReason, locale?: string): string {
	switch (reason.view) {
		case "errorOrigins":
			return "error origin";
		case "unmarkedFailures":
			return reason.kind === "" ? "unmarked failure" : `unmarked failure: ${FAILURE_LABELS[reason.kind] ?? reason.kind}`;
		case "timeSpent": {
			const own = reason.ownTime === null ? [] : [`${formatDuration(reason.ownTime, locale)} own`];
			// A group of one is the span itself: its count says nothing.
			const count = reason.spanCount > 1 ? [plural(reason.spanCount, "span", "spans")] : [];
			const parts = [...count, ...own];
			return parts.length === 0 ? "time spent" : `time spent: ${parts.join(", ")}`;
		}
	}
}

/** Why a span is highlighted, in a sentence's words. */
export function reasonWords(reason: HighlightReason, locale?: string): string {
	switch (reason.view) {
		case "errorOrigins":
			return "an error origin: an error span with no failing direct child, where an error starts";
		case "unmarkedFailures":
			return `a failure not marked as an error${reason.kind === "" ? "" : `: SigNoz found ${FAILURE_WORDS[reason.kind] ?? reason.kind}`}`;
		case "timeSpent": {
			const own = reason.ownTime === null ? "" : `, with ${formatDuration(reason.ownTime, locale)} of own time in all`;
			return reason.spanCount > 1 ? `where time went: the longest of a group of ${formatNumber(reason.spanCount, locale, "exact")} same-name sibling spans${own}` : `where time went: a span with no same-name sibling${own}`;
		}
	}
}

/** A highlight's row read aloud: what the span is, how long it took, why it is highlighted, and what selecting it does. */
export function highlightLabel(highlight: Highlight, locale?: string): string {
	const start = highlight.start === 0 ? "at the start of the trace" : `${formatDuration(highlight.start, locale)} into the trace`;
	const parts = [`${highlight.service}: ${highlight.name}`, `${formatDuration(highlight.duration, locale)}, starting ${start}`];
	if (highlight.error) {
		parts.push("error");
	}
	parts.push(`highlighted as ${joinWords(highlight.reasons.map((reason) => reasonLabel(reason, locale)))}`);
	parts.push(highlight.loaded === null ? "not loaded in the waterfall below" : "selects its row in the waterfall below");
	return parts.join(". ");
}

/** The details of a highlighted span the waterfall does not load, as label and value. */
export function highlightDetails(highlight: Highlight, trace: Trace, locale?: string): [string, string][] {
	return [
		["Service", highlight.service],
		["Span", highlight.name],
		["Duration", formatDuration(highlight.duration, locale)],
		["Start", `${highlight.unknownStart ? "unknown" : formatDuration(highlight.start, locale)} into the trace${highlight.timestamp === "" ? "" : ` (${highlight.timestamp})`}`],
		["Kind", highlight.kind || "not recorded"],
		["Status", `${highlight.status || "not recorded"}${highlight.statusMessage === "" ? "" : `: ${highlight.statusMessage}`}${highlight.error && highlight.status.toLowerCase() !== "error" ? " (marked as an error)" : ""}`],
		["Span ID", highlight.id],
		["Parent span ID", highlight.parentId === "" ? "none: a root span" : highlight.parentId],
		["Trace ID", trace.traceId],
		["Highlighted as", highlight.reasons.map((reason) => reasonWords(reason, locale)).join("; ")],
		[
			"Not loaded",
			`This span is not among the spans the waterfall loads. signoz_render_trace with traceId ${trace.traceId} and spanId ${highlight.id} draws the spans around it, and signoz_get_trace_details with the same traceId and spanId returns the span whole.`,
		],
	];
}

/** The details of one span, as label and value, for the panel a selection opens. */
export function spanDetails(span: Span, trace: Trace, locale?: string): [string, string][] {
	const parent = span.parent === null ? null : trace.spans[span.parent];
	const rootNote = span.rootReason === "missing" ? " (SigNoz has no record of it)" : span.rootReason === "loop" ? " (in the trace; SigNoz lists this span at the top level to break a loop of parents)" : span.rootReason === "unknown" ? " (not in this result)" : "";
	const parentNote = rootNote || (span.parentNotLoaded ? " (not loaded)" : parent ? ` (${parent.service}: ${parent.name})` : "");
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
	const marked = trace.highlights?.items.find((highlight) => highlight.loaded === span.index);
	if (marked) {
		details.push(["Highlighted as", marked.reasons.map((reason) => reasonWords(reason, locale)).join("; ")]);
	}
	const traceId = span.traceId || trace.traceId;
	const detailsCall = `signoz_get_trace_details with traceId ${traceId} and spanId ${span.id}`;
	if (!span.detailsLoaded) {
		details.push(["Attributes and events", `Not in this result, which holds this span compact: its ids, timing, and status. ${detailsCall} returns the span whole.`]);
	}
	const cut = span.index === trace.focus ? trace.focusCut : null;
	if (cut) {
		const parts = Object.entries(cut.omitted);
		const lost = parts.map(([part, left]) => {
			const count = part === "fields" ? null : partCount(span, trace, part as "attributes" | "events" | "resource" | "references");
			const [one, many] = PART_WORDS[part] ?? [part, part];
			if (count === null) {
				return plural(left, one, many);
			}
			if (count.shown === 0) {
				return left === 1 ? `its only ${one}` : `all ${plural(left, one, many)}`;
			}
			return `${formatNumber(left, locale, "exact")} of its ${plural(count.total, one, many)}`;
		});
		const values = cut.cutValues > 0 ? `${plural(cut.cutValues, "value is", "values are")} cut short` : "";
		const verb = parts.length === 1 && parts[0][1] === 1 ? "is" : "are";
		const what = [lost.length > 0 ? `${joinWords(lost)} ${verb} left out` : "", values].filter((part) => part !== "").join(", and ");
		details.push(["Not in this result", `${what.charAt(0).toUpperCase()}${what.slice(1)}, to fit the result. ${detailsCall} returns the span ${cut.inParts ? "as JSON in parts, each result with the cursor of the next" : "whole"}.`]);
	}
	const unloaded = unloadedWords(span, locale);
	if (unloaded) {
		// The spans below the focused span go on in the result's next call; drawing it again would draw the same ones.
		const where =
			span.index === trace.focus
				? trace.listContinues
					? "signoz_get_trace_details lists them from where this result stops, with the arguments in the tool result's pagination.nextCall."
					: "signoz_get_trace_details with scope descendants and this spanId lists them."
				: `signoz_render_trace with traceId ${traceId} and spanId ${span.id} draws them.`;
		details.push(["Not loaded", `${unloaded.charAt(0).toUpperCase()}${unloaded.slice(1)}. This view cannot load them; ${where}`]);
	}
	return details;
}
