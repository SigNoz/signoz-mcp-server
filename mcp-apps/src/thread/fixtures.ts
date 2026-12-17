// signoz_render_thread results as the server builds them from SigNoz's thread
// route: the summary with its ai totals, and the trace's AI spans in time
// order, each with its formatted messages and the attributes the view reads.
// The shapes are those of pkg/types/spantypes thread.go and
// pkg/types/aiobservabilitytypes at the pinned release; names are synthetic,
// and test_render_thread.py checks the fields against it.
//
// The view model's tests and the browser tests (mcp-apps/browser) both build
// their results here. No view imports it.

import type { ToolResult } from "./model.ts";

export const TRACE = "95097b57a88e4bf7a28d424a9f13276c";
/** 10:00:00 UTC on 2026-12-14, in Unix milliseconds. */
export const T0 = Date.UTC(2026, 11, 14, 10);

type Json = Record<string, unknown>;

export function text(content: string): Json {
	return { type: "text", content };
}

export function call(id: string, name: string, args: unknown): Json {
	return { type: "tool_call", id, name, arguments: args };
}

export function answer(id: string, response: unknown): Json {
	return { type: "tool_call_response", id, response };
}

export function message(role: string, ...parts: Json[]): Json {
	return { role, parts };
}

export function output(finish: string, ...parts: Json[]): Json {
	return { role: "assistant", parts, finish_reason: finish };
}

export interface SpanSpec {
	id: string;
	name: string;
	/** Milliseconds after T0. */
	at: number;
	/** Milliseconds. */
	took: number;
	attributes?: Json;
	input?: Json[];
	output?: Json[];
	error?: string;
	warnings?: string[];
}

/** A thread span as the server sends it. */
export function span(spec: SpanSpec): Json {
	return {
		span_id: spec.id,
		parent_span_id: "a9e0c3f4d5b6a7c8",
		name: spec.name,
		kind_string: "Client",
		"service.name": "support-agent",
		time_unix: T0 + spec.at,
		duration_nano: spec.took * 1e6,
		has_error: spec.error !== undefined,
		status_code_string: spec.error !== undefined ? "Error" : "Ok",
		status_message: spec.error ?? "",
		attributes: spec.attributes ?? {},
		formattedInput: spec.input ?? [],
		formattedOutput: spec.output ?? [],
		formatterWarnings: spec.warnings ?? [],
	};
}

export function llm(tokensIn: number, tokensOut: number, cost?: number): Json {
	return { "gen_ai.request.model": "gpt-4o", "gen_ai.usage.input_tokens": tokensIn, "gen_ai.usage.output_tokens": tokensOut, ...(cost === undefined ? {} : { "signoz.gen_ai.usage.tokens.cost": cost }) };
}

export function summary(extra: Json = {}): Json {
	return {
		startTimestampMillis: T0,
		endTimestampMillis: T0 + 9380,
		rootServiceName: "support-agent",
		rootServiceEntryPoint: "invoke_agent support-agent",
		rootSpanStatusCode: "Ok",
		totalSpansCount: 9,
		totalErrorSpansCount: 1,
		hasMissingSpans: false,
		ai: { llmCallCount: 4, toolCallCount: 2, tokens: { input: 4310, output: 380, cacheRead: 1024, cacheWrite: 0, reasoning: 0 }, totalCost: 0.01853 },
		...extra,
	};
}

/** A result as signoz_render_thread returns it: block 0 is the structured content as JSON. */
export function result(envelope: Json): ToolResult {
	return { content: [{ type: "text", text: JSON.stringify({ traceId: TRACE, summary: summary(), pagination: { hasMore: false }, ...envelope }) }] };
}

const SYSTEM = message("system", text("You are a support agent for Example Store. Use the tools to look up orders and issue refunds. Never refund more than the captured amount."));
const ASK = message("user", text("I was charged twice for order ord_7719, please refund the duplicate charge."));
const LOOKUP = output("tool_call", call("call_1", "lookup_order", { order_id: "ord_7719" }));
const ORDER = { order_id: "ord_7719", charges: [{ id: "ch_1", amount: 4200 }, { id: "ch_2", amount: 4200 }], status: "paid" };
const REFUND = output("tool_call", call("call_2", "refund_payment", { charge_id: "ch_2", amount: 4200 }));
const FAILED = "error: card network timeout";
const SORRY = output("stop", text("I could not refund the duplicate charge: the card network timed out. Please try again in a few minutes."));
const AGAIN = message("user", text("Please try again now."));

/** The final answer of the second turn: long enough that it shows its start first. */
export const LONG_ANSWER = `Done. ${"The duplicate charge ch_2 of 42.00 USD was refunded to the card ending 4242. ".repeat(16)}It can take five to ten business days to show.`;

/**
 * An agent's conversation over two turns: the agent span, then a model call
 * that asks for an order, the tool that looks it up, a model call that asks
 * for a refund, the tool that fails, the model's apology, and, after the
 * user asks again, a long answer. Each model call sends the conversation so far
 * again, as LLM calls do.
 */
export function conversation(): Json[] {
	return [
		span({ id: "agent", name: "invoke_agent support-agent", at: 0, took: 9380, attributes: { "gen_ai.agent.name": "support-agent" } }),
		span({ id: "llm1", name: "chat gpt-4o", at: 5, took: 1900, attributes: llm(812, 41, 0.00243), input: [SYSTEM, ASK], output: [LOOKUP] }),
		span({ id: "tool1", name: "execute_tool lookup_order", at: 1910, took: 120, attributes: { "gen_ai.tool.name": "lookup_order" }, input: [message("assistant", call("call_1", "lookup_order", { order_id: "ord_7719" }))], output: [message("tool", answer("call_1", ORDER))] }),
		span({ id: "llm2", name: "chat gpt-4o", at: 2040, took: 1600, attributes: llm(1010, 52), input: [SYSTEM, ASK, message("assistant", call("call_1", "lookup_order", { order_id: "ord_7719" })), message("tool", answer("call_1", ORDER))], output: [REFUND] }),
		span({ id: "tool2", name: "execute_tool refund_payment", at: 3650, took: 3000, attributes: { "gen_ai.tool.name": "refund_payment" }, error: "card network timeout", input: [message("assistant", call("call_2", "refund_payment", { charge_id: "ch_2", amount: 4200 }))], output: [message("tool", answer("call_2", FAILED))] }),
		span({ id: "llm3", name: "chat gpt-4o", at: 6660, took: 1200, attributes: llm(1180, 61), input: [SYSTEM, ASK, message("assistant", call("call_1", "lookup_order", { order_id: "ord_7719" })), message("tool", answer("call_1", ORDER)), message("assistant", call("call_2", "refund_payment", { charge_id: "ch_2", amount: 4200 })), message("tool", answer("call_2", FAILED))], output: [SORRY] }),
		span({
			id: "llm4",
			name: "chat gpt-4o",
			at: 7900,
			took: 1400,
			attributes: llm(1308, 226),
			input: [SYSTEM, ASK, message("assistant", call("call_1", "lookup_order", { order_id: "ord_7719" })), message("tool", answer("call_1", ORDER)), message("assistant", call("call_2", "refund_payment", { charge_id: "ch_2", amount: 4200 })), message("tool", answer("call_2", FAILED)), { role: "assistant", parts: SORRY.parts }, AGAIN],
			output: [output("stop", text(LONG_ANSWER))],
		}),
	];
}

/**
 * The same agent's work as spans that record no messages, as a workspace
 * whose instrumentation does not capture content sends it: model and tool
 * spans with their models, tokens, and times, and a failed tool call.
 */
export function silent(): Json[] {
	return conversation().map((each) => ({ ...each, formattedInput: [], formattedOutput: [] }));
}

/** A conversation the page meets in the middle: no user's words, a tool's result, then the answer. */
export function midway(): Json[] {
	return [
		span({ id: "tool9", name: "execute_tool lookup_order", at: 0, took: 80, attributes: { "gen_ai.tool.name": "lookup_order" }, input: [message("assistant", call("call_9", "lookup_order", { order_id: "ord_7719" }))], output: [message("tool", answer("call_9", ORDER))] }),
		span({ id: "llm9", name: "chat gpt-4o", at: 100, took: 900, attributes: llm(400, 30), input: [message("tool", answer("call_9", ORDER))], output: [output("stop", text("Order ord_7719 was charged twice; I can refund one charge."))] }),
	];
}

/** A turn that ends before any reply: the model asks for a tool, the tool fails, and the trace ends. */
export function unanswered(): Json[] {
	return conversation().slice(0, 5);
}
