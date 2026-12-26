// Synthetic names, with span shapes from SigNoz's pkg/types/spantypes.
// test_render_trace.py checks the pinned release.

import type { ToolResult } from "./model.ts";

export const TRACE = "4bf92f3577b34da6a3ce929d0e0e4736";
export const T0 = Date.UTC(2026, 11, 14, 10);

export interface SpanSpec {
	id: string;
	parent?: string;
	level: number;
	/** Descendants in the whole trace, including those outside this page. */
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

/** signoz_render_trace puts the JSON envelope in the first text block. */
export function result(envelope: Record<string, unknown>): ToolResult {
	return { content: [{ type: "text", text: JSON.stringify({ traceId: TRACE, ...envelope }) }] };
}

export function fromRoot(specs: SpanSpec[], totalSpans = specs.length, endMs?: number): ToolResult {
	const end = endMs ?? Math.max(0, ...specs.map((spec) => spec.at + spec.took));
	const more = specs.length < totalSpans;
	return result({ summary: summary(totalSpans, end), items: specs.map(item), traceSpanCount: totalSpans, pagination: more ? { hasMore: true, nextCall: { tool: "signoz_get_trace_details", arguments: { traceId: TRACE, scope: "all", cursor: "c" } } } : { hasMore: false } });
}
