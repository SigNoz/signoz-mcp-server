// signoz_render_thread returns AI spans in time order, with time_unix in milliseconds
// and duration_nano in nanoseconds. summary.ai covers the whole trace even on a partial page.
// Only the first span can lose messages to the size limit (omittedMessages).

import { formatDuration, formatNumber } from "../chart/format.ts";

export interface ToolInput {
	traceId?: unknown;
}

export interface ToolResult {
	content?: unknown;
	structuredContent?: unknown;
	isError?: unknown;
}

/** Match FINISH_REASON_TONES in SigNoz's AIThreadMessage/utils.ts. */
export type Tone = "success" | "warning" | "error" | "info";

/** Keep these preview limits in sync with the SigNoz thread UI. */
export const MAX_TEXT_LENGTH = 1000;
export const MAX_INLINE_RESULT_LENGTH = 80;
export const MAX_JSON_LINES = 10;

export interface Text {
	text: string;
	preview: string | null;
	/** Original character count before server truncation, independent of the local preview. */
	cutFrom: number | null;
	json: boolean;
}

export interface ToolResultView {
	content: Text;
	inline: boolean;
}

export interface ToolRun {
	card: number;
	name: string;
	duration: number;
	error: boolean;
	statusMessage: string;
}

export interface CallPart {
	kind: "call";
	server: boolean;
	id: string;
	name: string;
	args: Text | null;
	result: ToolResultView | null;
	ran: ToolRun | null;
}

export interface ResultPart {
	kind: "result";
	server: boolean;
	id: string;
	result: ToolResultView;
	callName: string;
	/** A conflicting result stays in place. Only matching results can be replaced with a marker. */
	shownWithCall: boolean;
}

export type Part =
	| { kind: "text"; content: Text }
	| { kind: "thinking"; label: string; content: Text | null }
	| CallPart
	| ResultPart
	| { kind: "media"; words: string }
	| { kind: "other"; type: string; content: Text }
	| { kind: "empty" };

export interface Message {
	role: string;
	label: string;
	name: string;
	finishReason: string;
	tone: Tone;
	/** System and developer messages start closed, as in the SigNoz UI. */
	closed: boolean;
	parts: Part[];
}

export type CardKind = "llm" | "tool" | "agent" | "span";

export interface Tokens {
	input: number | null;
	output: number | null;
	cacheRead: number | null;
	cacheWrite: number | null;
	reasoning: number | null;
}

export interface Card {
	index: number;
	id: string;
	name: string;
	service: string;
	kind: CardKind;
	model: string;
	toolName: string;
	agentName: string;
	tokens: Tokens | null;
	cost: number | null;
	/** Nanoseconds from the start of the trace. */
	start: number;
	duration: number;
	error: boolean;
	statusMessage: string;
	/** Keep the matching prefix available as expandable context. */
	repeated: Message[];
	input: Message[];
	output: Message[];
	warnings: string[];
	/** True even when the server omitted every recorded message to fit the result. */
	recorded: boolean;
	/** Merged spans appear on their tool call and must not get a second row. */
	merged: boolean;
	omitted: { input: number; output: number };
	/** Count each malformed message once, even if several parts are unreadable. */
	unread: number;
}

export interface Turn {
	/** Includes the system and developer messages sent with a new prompt. */
	prompt: Message[];
	work: Card[];
	answer: Card | null;
}

export interface Totals {
	/** Without summary.ai, token, cost and call totals cover only the displayed spans. */
	scope: "trace" | "shown";
	more: boolean;
	llmCalls: number;
	toolCalls: number;
	tokens: Tokens;
	cost: number | null;
	/** Whole trace duration in nanoseconds. */
	duration: number | null;
	/** Includes errors on non-AI spans. */
	traceErrors: number | null;
	shownErrors: number;
	/** Shown spans only, in first-use order. */
	models: string[];
}

export interface Thread {
	traceId: string;
	/** Unix milliseconds. Card offsets use this origin. */
	startMillis: number | null;
	cards: Card[];
	turns: Turn[];
	totals: Totals;
	/** When available, pagination.nextCall lets the assistant read later spans via signoz_get_trace_details. */
	more: boolean;
	/** Includes unreadable spans on this page. */
	spanCount: number;
	webUrl: string | null;
	notes: string[];
}

export type View =
	| { kind: "thread"; title: string; thread: Thread }
	| { kind: "empty"; title: string; message: string }
	| { kind: "error"; title: string; message: string }
	| { kind: "unsupported"; title: string; message: string };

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

/** Match the SigNoz UI's numeric coercion of span attributes. */
function asNumber(value: unknown): number | null {
	if (value === undefined || value === null || value === "" || typeof value === "boolean") {
		return null;
	}
	const number = Number(value);
	return Number.isFinite(number) ? number : null;
}

function plural(count: number, one: string, many: string, locale?: string): string {
	return `${formatNumber(count, locale, "exact")} ${count === 1 ? one : many}`;
}

function textBlocks(result: ToolResult): string[] {
	return asArray(result.content).flatMap((block) => (isObject(block) && block.type === "text" && typeof block.text === "string" ? [block.text] : []));
}

function parseJsonValue(text: string): object | null {
	try {
		const parsed: unknown = JSON.parse(text);
		return typeof parsed === "object" && parsed !== null ? parsed : null;
	} catch {
		return null;
	}
}

/** Match signoz_render_thread, including W3C traceparent input. */
export function cleanTraceId(raw: string): string {
	const value = raw.trim().toLowerCase();
	const header = /^[0-9a-f]{2}-([0-9a-f]{32})-[0-9a-f]{16}-[0-9a-f]{2}$/.exec(value);
	return header ? header[1] : value.replaceAll("-", "");
}

/** The server appends this suffix when a value exceeds the result budget. */
const CUT_MARK = /… \[cut: (\d+) characters\]$/;

export function textOf(value: unknown): Text {
	let text = typeof value === "string" ? value : value === undefined || value === null ? "" : (JSON.stringify(value, null, 2) ?? "");
	const cut = CUT_MARK.exec(text);
	let json = typeof value === "object" && value !== null;
	if (typeof value === "string") {
		// The SigNoz UI also expands objects and arrays encoded as JSON strings.
		const parsed = parseJsonValue(text);
		if (parsed !== null) {
			text = JSON.stringify(parsed, null, 2);
			json = true;
		}
	}
	let preview: string | null = null;
	if (json) {
		const lines = text.split("\n");
		if (lines.length > MAX_JSON_LINES) {
			preview = `${lines.slice(0, MAX_JSON_LINES).join("\n")}\n…`;
		}
	} else if (text.length > MAX_TEXT_LENGTH) {
		preview = `${text.slice(0, MAX_TEXT_LENGTH)}…`;
	}
	return { text, preview, cutFrom: cut ? Number(cut[1]) : null, json };
}

const ROLE_LABELS: Record<string, string> = { system: "System", developer: "Developer", user: "User", assistant: "Assistant", tool: "Tool" };

const FINISH_TONES: Record<string, Tone> = { stop: "success", tool_call: "success", length: "warning", content_filter: "warning", compaction: "info", error: "error" };

/** Client and server tools can reuse the same call ID. */
function callKey(id: string, server: boolean): string {
	return `${server ? "server" : "client"}:${id}`;
}

function resultView(value: unknown): ToolResultView {
	const content = textOf(value);
	return { content, inline: !content.json && content.text.length <= MAX_INLINE_RESULT_LENGTH };
}

/** Describe media without loading blobs, files or URIs. */
function mediaWords(part: Json, locale?: string): string {
	const type = asString(part.type);
	const modality = asString(part.modality) || "content";
	const mime = asString(part.mime_type);
	const kind = `${modality.charAt(0).toUpperCase()}${modality.slice(1)}${mime ? ` (${mime})` : ""}`;
	if (type === "blob") {
		// The cut marker preserves the original base64 length.
		const data = asString(part.content);
		const cut = CUT_MARK.exec(data);
		return `${kind}: ${formatNumber(cut ? Number(cut[1]) : data.length, locale, "exact")} characters of inline base64 data, not shown.`;
	}
	if (type === "file") {
		return `${kind}: file ${asString(part.file_id) || "with no id"} uploaded to the provider, not shown.`;
	}
	return `${kind} at ${asString(part.uri) || "an address not recorded"}, not loaded.`;
}

function readPart(raw: unknown, locale?: string): Part | null {
	if (!isObject(raw) || typeof raw.type !== "string") {
		return null;
	}
	switch (raw.type) {
		case "text": {
			const content = asString(raw.content);
			return content.trim() === "" ? { kind: "empty" } : { kind: "text", content: textOf(content) };
		}
		case "reasoning":
		case "compaction":
			return { kind: "thinking", label: raw.type === "reasoning" ? "Thinking" : "Compaction", content: asString(raw.content) ? textOf(raw.content) : null };
		case "tool_call":
		case "server_tool_call": {
			const args = raw.type === "tool_call" ? raw.arguments : raw.server_tool_call;
			return { kind: "call", server: raw.type === "server_tool_call", id: asString(raw.id), name: asString(raw.name), args: args === undefined || args === null || args === "" ? null : textOf(args), result: null, ran: null };
		}
		case "tool_call_response":
		case "server_tool_call_response":
			return {
				kind: "result",
				server: raw.type === "server_tool_call_response",
				id: asString(raw.id),
				result: resultView(raw.type === "tool_call_response" ? raw.response : raw.server_tool_call_response),
				callName: "",
				shownWithCall: false,
			};
		case "blob":
		case "file":
		case "uri":
			return { kind: "media", words: mediaWords(raw, locale) };
		default: {
			const { type, ...rest } = raw;
			const content = textOf(type === "generic" && "content" in rest ? rest.content : rest);
			return content.text.trim() === "" || content.text === "{}" ? { kind: "empty" } : { kind: "other", type, content };
		}
	}
}

function readMessage(raw: unknown, locale?: string): { message: Message; unreadParts: number } | null {
	if (!isObject(raw) || typeof raw.role !== "string" || !Array.isArray(raw.parts)) {
		return null;
	}
	const parts = raw.parts.map((part) => readPart(part, locale));
	const read = parts.filter((part): part is Part => part !== null);
	const finishReason = asString(raw.finish_reason);
	return {
		message: {
			role: raw.role,
			// Trace data can name inherited properties such as "constructor".
			label: Object.hasOwn(ROLE_LABELS, raw.role) ? ROLE_LABELS[raw.role] : raw.role,
			name: asString(raw.name),
			finishReason,
			tone: Object.hasOwn(FINISH_TONES, finishReason.toLowerCase()) ? FINISH_TONES[finishReason.toLowerCase()] : "info",
			closed: raw.role === "system" || raw.role === "developer",
			parts: read.length === 0 ? [{ kind: "empty" }] : read,
		},
		unreadParts: parts.length - read.length,
	};
}

/** Replayed messages can omit name and finish_reason or reorder object keys. */
function fingerprint(raw: unknown): string {
	const sorted = (value: unknown): unknown => {
		if (Array.isArray(value)) {
			return value.map(sorted);
		}
		if (isObject(value)) {
			return Object.fromEntries(
				Object.keys(value)
					.sort()
					.map((key) => [key, sorted(value[key])]),
			);
		}
		return value;
	};
	return isObject(raw) ? JSON.stringify([raw.role, sorted(raw.parts)]) : JSON.stringify(raw) ?? "";
}

/** Preserve the precedence of getAiSpanKind in the SigNoz UI. */
function kindOf(attributes: Json): CardKind {
	if (attributes["gen_ai.tool.name"] !== undefined) {
		return "tool";
	}
	if (attributes["gen_ai.agent.name"] !== undefined) {
		return "agent";
	}
	const llm = ["gen_ai.request.model", "gen_ai.usage.input_tokens", "gen_ai.usage.output_tokens", "gen_ai.usage.cache_read.input_tokens", "gen_ai.usage.cache_creation.input_tokens", "gen_ai.usage.reasoning.output_tokens"];
	return llm.some((key) => attributes[key] !== undefined) ? "llm" : "span";
}

function tokensOf(attributes: Json): Tokens | null {
	const tokens: Tokens = {
		input: asNumber(attributes["gen_ai.usage.input_tokens"]),
		output: asNumber(attributes["gen_ai.usage.output_tokens"]),
		cacheRead: asNumber(attributes["gen_ai.usage.cache_read.input_tokens"]),
		cacheWrite: asNumber(attributes["gen_ai.usage.cache_creation.input_tokens"]),
		reasoning: asNumber(attributes["gen_ai.usage.reasoning.output_tokens"]),
	};
	return Object.values(tokens).some((value) => value !== null) ? tokens : null;
}

// Some providers include cached tokens in input. Follow SigNoz's getTotalInputTokens
// heuristic and add the cache only when it exceeds the reported input.
export function totalInputTokens(tokens: Tokens): number {
	const input = tokens.input ?? 0;
	const cache = (tokens.cacheRead ?? 0) + (tokens.cacheWrite ?? 0);
	return input < cache ? input + cache : input;
}

function repeatedPrefix(input: string[], seen: string[][]): number {
	let longest = 0;
	for (const conversation of seen) {
		let at = 0;
		while (at < input.length && at < conversation.length && input[at] === conversation[at]) {
			at += 1;
		}
		longest = Math.max(longest, at);
	}
	return longest;
}

interface ReadSpans {
	cards: Card[];
	unreadSpans: number;
	unreadMessages: number;
}

// Model calls often resend the conversation. Fold only an exact prefix of an earlier
// span's input and output so a matching message later in the input stays visible.
function readCards(spans: unknown[], startMillis: number | null, omitted: Json | null, locale?: string): ReadSpans {
	const cards: Card[] = [];
	const seen: string[][] = [];
	let unreadSpans = 0;
	let unreadMessages = 0;
	for (const raw of spans) {
		if (!isObject(raw) || typeof raw.span_id !== "string" || raw.span_id === "") {
			unreadSpans += 1;
			continue;
		}
		const attributes = isObject(raw.attributes) ? raw.attributes : {};
		const rawInput = asArray(raw.formattedInput);
		const rawOutput = asArray(raw.formattedOutput);
		const prints = rawInput.map(fingerprint);
		const kind = kindOf(attributes);
		// Identical tool spans still represent distinct executions.
		const repeatedCount = kind === "tool" ? 0 : repeatedPrefix(prints, seen);
		seen.push([...prints, ...rawOutput.map(fingerprint)]);
		let unread = 0;
		const read = (list: unknown[]): Message[] =>
			list.flatMap((item) => {
				const message = readMessage(item, locale);
				if (message === null) {
					unread += 1;
					return [];
				}
				unread += message.unreadParts > 0 ? 1 : 0;
				return [message.message];
			});
		const start = asNumber(raw.time_unix);
		const own = omitted !== null && omitted.spanId === raw.span_id;
		const left = { input: own ? (asNumber(omitted.formattedInput) ?? 0) : 0, output: own ? (asNumber(omitted.formattedOutput) ?? 0) : 0 };
		const repeated = read(rawInput.slice(0, repeatedCount));
		const input = read(rawInput.slice(repeatedCount));
		const output = read(rawOutput);
		cards.push({
			index: cards.length,
			id: raw.span_id,
			name: asString(raw.name) || "(no name)",
			service: asString(raw["service.name"]),
			kind,
			model: asString(attributes["gen_ai.request.model"]),
			toolName: asString(attributes["gen_ai.tool.name"]),
			agentName: asString(attributes["gen_ai.agent.name"]),
			tokens: tokensOf(attributes),
			cost: asNumber(attributes["signoz.gen_ai.usage.tokens.cost"]),
			start: start !== null && startMillis !== null ? Math.max(0, start - startMillis) * 1e6 : 0,
			duration: Math.max(0, asNumber(raw.duration_nano) ?? 0),
			error: raw.has_error === true || asString(raw.status_code_string) === "Error",
			statusMessage: asString(raw.status_message),
			repeated,
			input,
			output,
			warnings: asArray(raw.formatterWarnings).map(asString).filter(Boolean),
			recorded: rawInput.length > 0 || rawOutput.length > 0 || left.input + left.output > 0,
			merged: false,
			omitted: left,
			unread,
		});
		unreadMessages += unread;
	}
	return { cards, unreadSpans, unreadMessages };
}

function partsOf(messages: Message[]): Part[] {
	return messages.flatMap((message) => message.parts);
}

// Agents reuse IDs. Calls in model output are new, while replayed inputs match calls
// by occurrence. Tool spans run the latest matching call. Results prefer a match in
// their own span, then the most recent match across the conversation.
function linkCalls(cards: Card[]): void {
	const recorded = new Map<string, CallPart[]>();
	const replays: [CallPart, CallPart][] = [];
	const byModel = new Set<CallPart>();
	// A call can absorb only one tool span. Retries need separate rows.
	const spanned = new Set<CallPart>();
	for (const card of cards) {
		const asked = partsOf(card.input);
		const answered = partsOf(card.output);
		// SigNoz can omit the call ID. Only an unambiguous pair within a tool span is safe to link.
		const looseCalls = asked.filter((part): part is CallPart => part.kind === "call" && part.id === "");
		const looseResults = answered.filter((part): part is ResultPart => part.kind === "result" && part.id === "");
		if (card.kind === "tool" && looseCalls.length === 1 && looseResults.length === 1 && looseCalls[0].server === looseResults[0].server) {
			looseCalls[0].result = looseResults[0].result;
			looseResults[0].callName = looseCalls[0].name;
			looseResults[0].shownWithCall = true;
		}
		const only = asked.length === 1 && asked[0].kind === "call" && asked[0].id !== "" ? asked[0] : null;
		const ran = only ? recorded.get(callKey(only.id, only.server))?.at(-1) : undefined;
		// Only calls in model output have a row that can preserve a merged span's warnings.
		const placed = ran !== undefined && (byModel.has(ran) || (card.warnings.length === 0 && card.unread === 0));
		if (card.kind === "tool" && placed && only && ran && !spanned.has(ran) && ran.name === only.name && card.repeated.length === 0 && answered.every((part) => part.kind === "result" && part.id === only.id && part.server === only.server)) {
			card.merged = true;
			spanned.add(ran);
			ran.ran = { card: card.index, name: card.name, duration: card.duration, error: card.error, statusMessage: card.statusMessage };
			// The span may be the only place the arguments were recorded.
			ran.args ??= only.args;
			const first = answered[0];
			if (first?.kind === "result" && ran.result === null) {
				ran.result = first.result;
			}
			continue;
		}
		const met = new Map<string, number>();
		const current = new Map<string, CallPart>();
		const record = (key: string, part: CallPart): void => {
			recorded.set(key, [...(recorded.get(key) ?? []), part]);
			current.set(key, part);
		};
		const answer = (part: ResultPart): void => {
			const key = callKey(part.id, part.server);
			const linked = current.get(key) ?? recorded.get(key)?.at(-1);
			if (!linked) {
				return;
			}
			part.callName = linked.name;
			if (linked.result === null) {
				linked.result = part.result;
				part.shownWithCall = true;
			} else if (linked.result.content.text === part.result.content.text) {
				part.shownWithCall = true;
			}
		};
		for (const part of [...partsOf(card.repeated), ...asked]) {
			if (part.kind === "call" && part.id !== "") {
				const key = callKey(part.id, part.server);
				const nth = met.get(key) ?? 0;
				met.set(key, nth + 1);
				const calls = recorded.get(key);
				const known = card.kind === "tool" ? calls?.at(-1) : calls?.[nth];
				const same = known !== undefined && known.name === part.name;
				if (card.kind === "tool" && calls && same && spanned.has(known)) {
					// Replace the prior attempt so replays see the retry's result without shifting later calls.
					calls[calls.length - 1] = part;
					current.set(key, part);
					spanned.add(part);
				} else if (same) {
					replays.push([part, known]);
					current.set(key, known);
					if (card.kind === "tool") {
						spanned.add(known);
					}
				} else {
					record(key, part);
					if (card.kind === "tool") {
						spanned.add(part);
					}
				}
			} else if (part.kind === "result" && part.id !== "") {
				answer(part);
			}
		}
		for (const part of answered) {
			if (part.kind === "call" && part.id !== "") {
				record(callKey(part.id, part.server), part);
				if (card.kind === "llm") {
					byModel.add(part);
				}
			} else if (part.kind === "result" && part.id !== "") {
				answer(part);
			}
		}
	}
	// Resolve replays after all spans so they include results recorded later.
	for (const [part, known] of replays) {
		part.result = known.result;
		part.ran = known.ran;
	}
}

/** Some agents send tool results under the user role. Those alone do not start a turn. */
function isPrompt(message: Message): boolean {
	return message.role === "user" && message.parts.some((part) => part.kind !== "result");
}

/** A model can emit text while still waiting for a tool. */
function answers(card: Card): boolean {
	const parts = partsOf(card.output);
	return card.kind === "llm" && parts.some((part) => part.kind === "text") && !parts.some((part) => part.kind === "call");
}

// A changing system prompt can prevent prefix folding. Count prior prompts even in
// folded history so a replay stays in its turn but a second “Continue” starts a new one.
function layTurns(cards: Card[]): Turn[] {
	const groups: { prompt: Message[]; cards: Card[] }[] = [];
	const asked = new Map<string, number>();
	const said = (message: Message): string => JSON.stringify([message.role, message.parts]);
	for (const card of cards) {
		const met = new Map<string, number>();
		const count = (message: Message): number => {
			const times = (met.get(said(message)) ?? 0) + 1;
			met.set(said(message), times);
			return times;
		};
		card.repeated.filter(isPrompt).forEach(count);
		const fresh = card.input.filter((message) => isPrompt(message) && count(message) > (asked.get(said(message)) ?? 0));
		const lifts = fresh.length > 0;
		let current = groups.at(-1);
		const busy = current !== undefined && (current.prompt.length > 0 || current.cards.some((each) => each.kind === "llm"));
		if (current === undefined || (lifts && busy)) {
			current = { prompt: [], cards: [] };
			groups.push(current);
		}
		if (lifts) {
			const lifted = card.input.filter((message) => fresh.includes(message) || message.role === "system" || message.role === "developer");
			current.prompt.push(...lifted);
			card.input = card.input.filter((message) => !lifted.includes(message));
			for (const message of fresh) {
				asked.set(said(message), (asked.get(said(message)) ?? 0) + 1);
			}
		}
		current.cards.push(card);
	}
	return groups.map(({ prompt, cards: inTurn }) => {
		const last = inTurn.findLastIndex(answers);
		const answer = last === -1 ? null : inTurn[last];
		return { prompt, work: inTurn.filter((card) => card !== answer && !card.merged), answer };
	});
}

function readTotals(summary: Json, cards: Card[], more: boolean): Totals {
	const ai = isObject(summary.ai) ? summary.ai : null;
	const start = asNumber(summary.startTimestampMillis);
	const end = asNumber(summary.endTimestampMillis);
	const models: string[] = [];
	for (const card of cards) {
		if (card.model && !models.includes(card.model)) {
			models.push(card.model);
		}
	}
	const base = {
		more,
		duration: start !== null && end !== null && end >= start ? (end - start) * 1e6 : null,
		traceErrors: asNumber(summary.totalErrorSpansCount),
		shownErrors: cards.filter((card) => card.error).length,
		models,
	};
	if (ai) {
		const tokens = isObject(ai.tokens) ? ai.tokens : {};
		return {
			...base,
			scope: "trace",
			llmCalls: asNumber(ai.llmCallCount) ?? 0,
			toolCalls: asNumber(ai.toolCallCount) ?? 0,
			tokens: { input: asNumber(tokens.input), output: asNumber(tokens.output), cacheRead: asNumber(tokens.cacheRead), cacheWrite: asNumber(tokens.cacheWrite), reasoning: asNumber(tokens.reasoning) },
			cost: asNumber(ai.totalCost),
		};
	}
	const sum = (pick: (tokens: Tokens) => number | null): number | null => {
		const values = cards.flatMap((card) => {
			const value = card.tokens ? pick(card.tokens) : null;
			return value === null ? [] : [value];
		});
		return values.length === 0 ? null : values.reduce((total, value) => total + value, 0);
	};
	const costs = cards.flatMap((card) => (card.cost === null ? [] : [card.cost]));
	return {
		...base,
		scope: "shown",
		llmCalls: cards.filter((card) => card.kind === "llm").length,
		toolCalls: cards.filter((card) => card.kind === "tool").length,
		tokens: { input: sum((t) => t.input), output: sum((t) => t.output), cacheRead: sum((t) => t.cacheRead), cacheWrite: sum((t) => t.cacheWrite), reasoning: sum((t) => t.reasoning) },
		cost: costs.length === 0 ? null : costs.reduce((total, value) => total + value, 0),
	};
}

export const LATE_RESULT = "The result has not arrived yet. It may still come, and the conversation draws when it does. If it does not, ask for the thread again.";

const MORE_UNSHOWN = "More spans follow these: ask the assistant to read the rest of this thread.";

/** Match the SigNoz UI's ThreadNoAiSpans empty state. */
export const NO_AI_SPANS = "This trace has no spans from AI-related actions, so it has no conversation to show.";

export function pendingTitle(input: ToolInput | undefined): string {
	const traceId = cleanTraceId(asString(input?.traceId));
	return traceId === "" ? "Thread" : `Thread of trace ${traceId}`;
}

function buildThread(envelope: Json, title: string, locale?: string): View {
	const summary = isObject(envelope.summary) ? envelope.summary : {};
	const pagination = isObject(envelope.pagination) ? envelope.pagination : {};
	const more = pagination.hasMore === true;
	const omitted = isObject(envelope.omittedMessages) ? envelope.omittedMessages : null;
	const { cards, unreadSpans, unreadMessages } = readCards(asArray(envelope.spans), asNumber(summary.startTimestampMillis), omitted, locale);
	if (cards.length === 0) {
		const rest = more ? ` ${MORE_UNSHOWN}` : "";
		if (unreadSpans > 0) {
			return { kind: "unsupported", title, message: `SigNoz returned ${plural(unreadSpans, "span that is", "spans that are", locale)} not in a shape this view can read.${rest}` };
		}
		return { kind: "empty", title, message: more ? `This result holds no spans from AI-related actions.${rest}` : NO_AI_SPANS };
	}
	linkCalls(cards);
	const turns = layTurns(cards);
	const notes: string[] = [];
	const cut = asNumber(envelope.truncatedFieldCount) ?? 0;
	if (cut > 0) {
		notes.push(`${plural(cut, "long value is", "long values are", locale)} shortened to fit. Text that is cut says so where it ends. To see a value in full, ask the assistant to read that span.`);
	}
	if (unreadSpans > 0) {
		notes.push(`${plural(unreadSpans, "span of the result is", "spans of the result are", locale)} not in a shape this view can read, so ${unreadSpans === 1 ? "it is" : "they are"} left out.`);
	}
	if (unreadMessages > 0) {
		notes.push(`${plural(unreadMessages, "message is", "messages are", locale)} not in a shape this view can read, in whole or in part, so what cannot be read is left out.`);
	}
	return {
		kind: "thread",
		title,
		thread: { traceId: asString(envelope.traceId), startMillis: asNumber(summary.startTimestampMillis), cards, turns, totals: readTotals(summary, cards, more), more, spanCount: cards.length + unreadSpans, webUrl: linkTarget(envelope.webUrl), notes },
	};
}

/** Validate absolute HTTP(S) links without normalizing the server's URL before handing it to the host. */
export function linkTarget(value: unknown): string | null {
	if (typeof value !== "string") {
		return null;
	}
	try {
		const { protocol } = new URL(value);
		return protocol === "http:" || protocol === "https:" ? value : null;
	} catch {
		return null;
	}
}

/** Hosts mount the view even for failed calls. Return a displayable error instead of throwing. */
export function buildView(input: ToolInput | undefined, result: ToolResult, locale?: string): View {
	const blocks = textBlocks(result);
	let title = pendingTitle(input);
	if (result.isError === true) {
		return { kind: "error", title, message: blocks.join("\n\n").trim() || "The conversation could not be read, and the result says nothing more." };
	}
	const parsed = isObject(result.structuredContent) ? result.structuredContent : parseJsonValue(blocks[0] ?? "");
	const envelope = isObject(parsed) ? parsed : null;
	if (!envelope || !Array.isArray(envelope.spans) || !isObject(envelope.summary)) {
		return { kind: "unsupported", title, message: "This result holds no conversation in a shape this view reads." };
	}
	const traceId = asString(envelope.traceId);
	if (traceId !== "") {
		title = `Thread of trace ${traceId}`;
	}
	return buildThread(envelope, title, locale);
}

/** Totals show the cache separately. Individual cards include it inline. */
export function tokenWords(tokens: Tokens, locale?: string, cache = true): string {
	const words: string[] = [];
	if (tokens.input !== null || tokens.cacheRead !== null || tokens.cacheWrite !== null) {
		words.push(`${formatNumber(totalInputTokens(tokens), locale, "exact")} in`);
	}
	if (tokens.output !== null) {
		words.push(`${formatNumber(tokens.output, locale, "exact")} out`);
	}
	const extra: string[] = [];
	if (cache && tokens.cacheRead) {
		extra.push(`${formatNumber(tokens.cacheRead, locale, "exact")} cache read`);
	}
	if (cache && tokens.cacheWrite) {
		extra.push(`${formatNumber(tokens.cacheWrite, locale, "exact")} cache write`);
	}
	if (tokens.reasoning) {
		extra.push(`${formatNumber(tokens.reasoning, locale, "exact")} reasoning`);
	}
	return `${words.join(" / ")}${extra.length > 0 ? ` (${extra.join(", ")})` : ""}`;
}

/** A reported zero is distinct from a missing cache count. */
export function cacheWords(tokens: Tokens, locale?: string): string {
	const words: string[] = [];
	if (tokens.cacheRead !== null) {
		words.push(`${formatNumber(tokens.cacheRead, locale, "exact")} read`);
	}
	if (tokens.cacheWrite !== null) {
		words.push(`${formatNumber(tokens.cacheWrite, locale, "exact")} write`);
	}
	return words.join(" / ");
}

/** Significant digits preserve costs below one cent. */
export function costWords(cost: number, locale?: string): string {
	const options: Intl.NumberFormatOptions = { style: "currency", currency: "USD", maximumSignificantDigits: 4 };
	try {
		return new Intl.NumberFormat(locale, options).format(cost);
	} catch {
		// A host can send a tag this browser does not know.
		return new Intl.NumberFormat(undefined, options).format(cost);
	}
}

export function cardFacts(card: Card, locale?: string): string[] {
	const facts: string[] = [];
	const what = card.model || (card.kind === "tool" ? card.toolName : card.kind === "agent" ? card.agentName : "");
	if (what && what !== card.name) {
		facts.push(what);
	}
	facts.push(formatDuration(card.duration, locale));
	if (card.tokens) {
		facts.push(`${tokenWords(card.tokens, locale)} tokens`);
	}
	if (card.cost !== null) {
		facts.push(costWords(card.cost, locale));
	}
	return facts;
}

export function totalsRows(totals: Totals, locale?: string): [string, string][] {
	const scope = totals.scope === "trace" ? "" : " (spans shown)";
	const rows: [string, string][] = [
		[`LLM calls${scope}`, formatNumber(totals.llmCalls, locale, "exact")],
		[`Tool calls${scope}`, formatNumber(totals.toolCalls, locale, "exact")],
	];
	if (totals.models.length > 0) {
		rows.push([totals.more ? "Models (spans shown)" : "Models", totals.models.join(", ")]);
	}
	const tokens = tokenWords(totals.tokens, locale, false);
	if (tokens !== "") {
		rows.push([`Tokens${scope}`, tokens]);
	}
	const cache = cacheWords(totals.tokens, locale);
	if (cache !== "") {
		rows.push([`Cache tokens${scope}`, cache]);
	}
	if (totals.cost !== null) {
		rows.push([`Cost${scope}`, costWords(totals.cost, locale)]);
	}
	if (totals.duration !== null) {
		rows.push(["Duration", formatDuration(totals.duration, locale)]);
	}
	if (totals.traceErrors !== null && totals.traceErrors > 0) {
		rows.push(["Errors", `${plural(totals.traceErrors, "span", "spans", locale)} in the trace${totals.shownErrors > 0 ? `, ${formatNumber(totals.shownErrors, locale, "exact")} shown here` : ""}`]);
	} else if (totals.shownErrors > 0) {
		rows.push(["Errors", `${plural(totals.shownErrors, "span", "spans", locale)} shown here`]);
	}
	return rows;
}

export function cardNotes(card: Card, locale?: string): string[] {
	const notes: string[] = [];
	if (!card.recorded) {
		notes.push(NO_MESSAGES_NOTE);
	}
	if (card.omitted.input > 0 || card.omitted.output > 0) {
		const parts: string[] = [];
		if (card.omitted.input > 0) {
			parts.push(`its ${plural(card.omitted.input, "earliest input message", "earliest input messages", locale)}`);
		}
		if (card.omitted.output > 0) {
			parts.push(`its ${plural(card.omitted.output, "last output message", "last output messages", locale)}`);
		}
		notes.push(`To fit, this span leaves out ${parts.join(" and ")}. To see them, ask the assistant to read span ${card.id} in full.`);
	}
	for (const warning of card.warnings) {
		notes.push(`SigNoz could not read all of this span's messages: ${warning}`);
	}
	if (card.unread > 0) {
		notes.push(`${plural(card.unread, "message of this span is", "messages of this span are", locale)} not in a shape this view can read, in whole or in part.`);
	}
	return notes;
}

export function movedResultWords(part: ResultPart): string {
	return `Result of ${part.callName || "the tool call"}: shown with its call.`;
}

export function cutWords(content: Text, locale?: string): string | null {
	return content.cutFrom === null ? null : `Shortened to fit: ${formatNumber(content.cutFrom, locale, "exact")} characters in all.`;
}

// Layout helpers must leave the parsed cards and turns intact.

export const NO_MESSAGES_NOTE = "This span has no input or output messages recorded.";

export const SILENT_NOTE = "These spans record no messages, so there is no conversation text to show. This is what the agent did.";

export interface Persona {
	name: string;
	initials: string;
}

export function initials(name: string): string {
	const words = name
		.replace(/([a-z])([A-Z])/g, "$1 $2")
		.split(/[^\p{L}\p{N}]+/u)
		.filter(Boolean);
	if (words.length === 0) {
		return "AI";
	}
	const letters = words.length === 1 ? [...words[0]].slice(0, 2) : [[...words[0]][0], [...words[1]][0]];
	return letters.join("").toUpperCase();
}

export function persona(thread: Thread, fallback: string): Persona {
	const name = thread.cards.find((card) => card.kind === "agent" && card.agentName)?.agentName || thread.cards.find((card) => card.service)?.service || fallback;
	return { name, initials: initials(name) };
}

function turnCards(thread: Thread, turn: Turn): Card[] {
	const own = [...turn.work, ...(turn.answer ? [turn.answer] : [])];
	// Input can replay earlier turns. Only output calls contribute tool spans to this turn.
	const ran = own.flatMap((card) => card.output.flatMap((message) => message.parts)).flatMap((part) => (part.kind === "call" && part.ran ? [thread.cards[part.ran.card]] : []));
	return [...own, ...ran].filter((card): card is Card => card !== undefined);
}

/** Nanoseconds from trace start. */
export function turnStart(thread: Thread, turn: Turn): number | null {
	const cards = turnCards(thread, turn);
	return cards.length === 0 ? null : cards.reduce((earliest, card) => Math.min(earliest, card.start), Number.POSITIVE_INFINITY);
}

/** Unix seconds, as expected by formatTimestamp. */
export function turnClock(thread: Thread, turn: Turn): number | null {
	const start = turnStart(thread, turn);
	return thread.startMillis === null || start === null ? null : (thread.startMillis + start / 1e6) / 1000;
}

export interface Speaker {
	side: "user" | "agent" | "system";
	/** Screen reader label, independent of the sender's name. */
	who: string;
	name: string;
}

export function speaker(message: Message): Speaker {
	const side = message.closed ? "system" : message.role === "user" ? "user" : "agent";
	return { side, who: message.label || "Unknown sender", name: message.name };
}

export function pillLabel(message: Message): string {
	return message.role === "developer" ? "Developer message" : message.role === "system" ? "System prompt" : `${message.label} message`;
}

export type StepKind = "model" | "tool" | "agent" | "span";

export interface Step {
	kind: StepKind;
	/** Nanoseconds from turn start, unknown for calls without timing. */
	offset: number | null;
	name: string;
	facts: string[];
	failed: boolean;
	/** A model can request a tool without a recorded execution span. */
	ran: boolean;
	error: string;
	call: CallPart | null;
	parts: Part[];
	messages: Message[];
	context: Context | null;
	notes: string[];
}

export interface Context {
	words: string;
	messages: Message[];
}

export function contextOf(card: Card, locale?: string): Context | null {
	const messages = [...card.repeated, ...card.input];
	if (messages.length === 0) {
		return null;
	}
	const words: string[] = [];
	if (card.repeated.length > 0) {
		words.push(`${plural(card.repeated.length, "earlier message", "earlier messages", locale)} sent again`);
	}
	if (card.input.length > 0) {
		words.push(`${plural(card.input.length, "new message", "new messages", locale)}`);
	}
	return { words: words.join(", "), messages };
}

function spanFacts(spanName: string, toolName: string): string[] {
	return spanName === "" || spanName === toolName || spanName === `execute_tool ${toolName}` ? [] : [`span ${spanName}`];
}

function stepOfCall(thread: Thread, call: CallPart, turnFrom: number | null, locale?: string): Step {
	const ran = call.ran ? thread.cards[call.ran.card] : undefined;
	const name = call.name || "(no name)";
	return {
		kind: "tool",
		offset: ran && turnFrom !== null ? ran.start - turnFrom : null,
		name,
		facts: [...(call.server ? ["server tool"] : []), ...(call.ran ? [...spanFacts(call.ran.name, name), formatDuration(call.ran.duration, locale)] : [])],
		failed: call.ran?.error === true,
		ran: call.ran !== null,
		error: call.ran?.error ? call.ran.statusMessage : "",
		call,
		parts: [],
		messages: [],
		context: null,
		// Merged spans have no separate row for their warnings.
		notes: ran ? cardNotes(ran, locale).filter((note) => note !== NO_MESSAGES_NOTE) : [],
	};
}

export function workSteps(thread: Thread, turn: Turn, locale?: string): Step[] {
	const from = thread.startMillis === null ? null : turnStart(thread, turn);
	const silent = silentThread(thread);
	// Agent spans rarely record messages. Silent threads already explain missing messages once.
	const notesOf = (card: Card): string[] => cardNotes(card, locale).filter((note) => !((silent || card.kind === "agent") && note === NO_MESSAGES_NOTE));
	const steps: Step[] = [];
	for (const card of turn.work) {
		const base = { offset: from === null ? null : card.start - from, name: card.name, failed: card.error, ran: true, error: card.error ? card.statusMessage : "", call: null, parts: [], messages: [], context: null, notes: notesOf(card) };
		if (card.kind === "llm") {
			const outputParts = card.output.flatMap((message) => message.parts);
			const stopped = card.output.flatMap((message) => finishWarning(message) ?? []);
			const calls = outputParts.filter((part): part is CallPart => part.kind === "call");
			// Empty text often accompanies a tool call and would trigger a spurious “No content” label.
			const said = outputParts.filter((part) => part.kind !== "call" && !(part.kind === "empty" && calls.length > 0));
			steps.push({ ...base, kind: "model", facts: [...cardFacts(card, locale), ...finishFacts(card)], parts: said, context: contextOf(card, locale), notes: [...base.notes, ...stopped] });
			steps.push(...calls.map((part) => stepOfCall(thread, part, from, locale)));
			continue;
		}
		if (card.kind === "tool") {
			const calls = card.input.flatMap((message) => message.parts).filter((part): part is CallPart => part.kind === "call");
			const call = calls.length === 1 ? calls[0] : null;
			const messages = [...card.repeated, ...card.input, ...card.output].filter((message) => !(call && message.parts.every((part) => part === call || (part.kind === "result" && part.shownWithCall))));
			const name = card.toolName || call?.name || card.name;
			const facts = cardFacts(card, locale);
			steps.push({ ...base, kind: "tool", name, facts: [...(call?.server ? ["server tool"] : []), ...spanFacts(card.name, name), ...(facts[0] === name ? facts.slice(1) : facts)], call, messages });
			continue;
		}
		steps.push({ ...base, kind: card.kind === "agent" ? "agent" : "span", facts: cardFacts(card, locale), messages: [...card.repeated, ...card.input, ...card.output] });
	}
	// Sort overlapping calls by start time. Untimed calls inherit the preceding step's
	// sort key so they stay in order without inventing a displayed offset.
	let latest = Number.NEGATIVE_INFINITY;
	const timed = steps.map((step) => {
		latest = step.offset ?? latest;
		return { step, at: latest };
	});
	return timed.sort((a, b) => a.at - b.at).map(({ step }) => step);
}

export interface ToolMark {
	name: string;
	state: "done" | "failed" | "unknown";
	/** Distinguish states without relying on color. */
	mark: string;
	words: string;
}

export interface WorkSummary {
	/** Nanoseconds until the reply starts, or until the last step ends if there is no reply. */
	worked: number | null;
	tools: ToolMark[];
	models: number;
	failed: number;
	/** Tool marks cannot convey other failures, so include a count when any occur. */
	failedOther: number;
	open: boolean;
}

// A missing result may still appear on a later page.
const MARKS: Record<ToolMark["state"], [string, string]> = { done: ["✓", "done"], failed: ["✕", "failed"], unknown: ["…", "no result in the spans shown"] };

export function workSummary(thread: Thread, turn: Turn, steps: Step[]): WorkSummary {
	const from = thread.startMillis === null ? null : turnStart(thread, turn);
	let worked: number | null = null;
	if (from !== null && turn.answer) {
		worked = Math.max(0, turn.answer.start - from);
	} else if (from !== null) {
		const ends = turnCards(thread, turn).map((card) => card.start + card.duration);
		worked = Math.max(0, ...ends) - from;
	}
	const tools = steps
		.filter((step) => step.kind === "tool")
		.map((step): ToolMark => {
			// A successful span proves execution even without a recorded result.
			const state = step.failed ? "failed" : step.call?.result || step.ran ? "done" : "unknown";
			const [mark, words] = MARKS[state];
			return { name: step.name, state, mark, words };
		});
	const failed = steps.filter((step) => step.failed).length;
	const failedOther = steps.filter((step) => step.failed && step.kind !== "tool").length;
	return { worked, tools, models: steps.filter((step) => step.kind === "model").length, failed, failedOther, open: failed > 0 || turn.answer === null };
}

export function workWords(summary: WorkSummary, locale?: string): string {
	const time = summary.worked === null ? "Worked" : `Worked for ${formatDuration(summary.worked, locale)}`;
	const what = summary.tools.length === 0 && summary.models > 0 ? `: ${plural(summary.models, "model call", "model calls", locale)}` : "";
	return `${time}${what}${summary.failedOther > 0 ? `, ${plural(summary.failed, "step", "steps", locale)} failed` : ""}`;
}

export function offsetWords(offset: number | null, locale?: string): string {
	if (offset === null) {
		return "";
	}
	return offset <= 0 ? "+0" : `+${formatDuration(offset, locale)}`;
}

export function stepKindWords(kind: StepKind): string {
	return { model: "Model call", tool: "Tool call", agent: "Agent span", span: "Span" }[kind];
}

export function replyReceipt(card: Card, locale?: string): string[] {
	const facts: string[] = [];
	if (card.model) {
		facts.push(card.model);
	}
	facts.push(`answered in ${formatDuration(card.duration, locale)}`);
	if (card.tokens) {
		facts.push(`${tokenWords(card.tokens, locale)} tokens`);
	}
	if (card.cost !== null) {
		facts.push(costWords(card.cost, locale));
	}
	return [...facts, ...finishFacts(card)];
}

/** Preserve unknown finish reasons verbatim as informational text. */
function finishFacts(card: Card): string[] {
	return card.output.flatMap((message) => (message.finishReason && message.tone === "info" ? [`finish reason ${message.finishReason}`] : []));
}

export function finishWarning(message: Message): string | null {
	if (!message.finishReason || (message.tone !== "warning" && message.tone !== "error")) {
		return null;
	}
	const why: Record<string, string> = { length: "it reached its output limit", content_filter: "a content filter stopped it", error: "it ended in an error" };
	const reason = message.finishReason.toLowerCase();
	return `The reply stopped early: ${why[reason] ?? reason} (finish reason ${message.finishReason}).`;
}

export function finishWords(message: Message): string | null {
	return finishWarning(message) ?? (message.finishReason && message.tone === "info" ? `Finish reason ${message.finishReason}` : null);
}

export function silentThread(thread: Thread): boolean {
	return thread.cards.length > 0 && thread.cards.every((card) => !card.recorded);
}

export interface PartialBanner {
	heading: string;
	lines: string[];
}

/** A partial page gives no total for the conversation. Report only how many spans arrived and how many render. */
export function partialBanner(thread: Thread, linkable: boolean, locale?: string): PartialBanner | null {
	if (!thread.more) {
		return null;
	}
	const sent = formatNumber(thread.spanCount, locale, "exact");
	const shown = thread.spanCount === 1 ? "Showing only the first span." : thread.cards.length < thread.spanCount ? `Showing ${formatNumber(thread.cards.length, locale, "exact")} of the first ${sent} spans.` : `Showing the first ${sent} spans.`;
	return {
		heading: "Partial conversation",
		lines: [`${shown} Later messages, including the final reply, may be missing.`, `To read the rest, ask the assistant to read the remaining spans of this thread${linkable ? ", or open the thread in SigNoz with the button above" : ""}.`],
	};
}

export function endNote(thread: Thread): string | null {
	return thread.more ? "The conversation continues past this point. Later messages are not shown." : null;
}

export const OPEN_LABEL = "Open thread in SigNoz";
export const OPEN_FAILED = "The thread could not be opened from here. Copy this address into your browser:";
