// signoz_render_trace results as the server builds them from SigNoz's trace
// detail routes: the summary, compact span list items ({span, treeStats}) in
// tree order, and with spanId the span's parents and the span whole. The
// fields are those of pkg/types/spantypes at the pinned release; names are
// synthetic, and test_render_trace.py checks the fields against it.
//
// The view model's tests and the browser tests (mcp-apps/browser) both build
// their results here. No view imports it.

import type { ToolResult } from "./model.ts";

export const TRACE = "4bf92f3577b34da6a3ce929d0e0e4736";
/** 10:00:00 UTC on 2026-12-14, in Unix milliseconds. */
export const T0 = Date.UTC(2026, 11, 14, 10);

export interface SpanSpec {
	id: string;
	parent?: string;
	level: number;
	/** Spans below it in the whole trace. */
	below?: number;
	name?: string;
	service?: string;
	/** Milliseconds after T0. */
	at: number;
	/** Milliseconds. */
	took: number;
	error?: boolean;
	unmarked?: string;
}

/** A compact span list item as the server sends it: what the waterfall draws, and nothing else. */
export function item(spec: SpanSpec): Record<string, unknown> {
	return {
		span: {
			span_id: spec.id,
			parent_span_id: spec.parent ?? "",
			name: spec.name ?? `op-${spec.id}`,
			"service.name": spec.service ?? "checkout-svc",
			kind_string: "Server",
			time_unix: T0 + spec.at,
			duration_nano: spec.took * 1e6,
			has_error: spec.error === true,
			status_code_string: spec.error ? "Error" : "Ok",
			status_message: spec.error ? "boom" : "",
		},
		treeStats: { level: spec.level, childCount: 0, subtreeSpanCount: spec.below ?? 0, ownTimeNano: 0, errorAncestorCount: 0 },
		...(spec.unmarked ? { unmarkedFailureKind: spec.unmarked } : {}),
	};
}

export function summary(totalSpans: number, endMs: number, extra: Record<string, unknown> = {}): Record<string, unknown> {
	return { startTimestampMillis: T0, endTimestampMillis: T0 + endMs, totalSpansCount: totalSpans, totalErrorSpansCount: 0, hasMissingSpans: false, rootServiceName: "checkout-svc", ...extra };
}

/** A result as signoz_render_trace returns it: block 0 is the structured content as JSON. */
export function result(envelope: Record<string, unknown>): ToolResult {
	return { content: [{ type: "text", text: JSON.stringify({ traceId: TRACE, ...envelope }) }] };
}

/** A whole trace or its first page, from the root. */
export function fromRoot(specs: SpanSpec[], totalSpans = specs.length, endMs?: number): ToolResult {
	const end = endMs ?? Math.max(0, ...specs.map((spec) => spec.at + spec.took));
	const more = specs.length < totalSpans;
	return result({ summary: summary(totalSpans, end), items: specs.map(item), traceSpanCount: totalSpans, pagination: more ? { hasMore: true, nextCall: { tool: "signoz_get_trace_details", arguments: { traceId: TRACE, scope: "all", cursor: "c" } } } : { hasMore: false } });
}
