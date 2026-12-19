// Turns a signoz_render_thread call (its arguments and its result) into the
// conversation the page draws. Plain data in and out, so it runs under
// `node --test`.
//
// The result holds SigNoz's thread route as signoz_get_trace_details reads it
// (pkg/types/spantypes thread.go and pkg/types/aiobservabilitytypes at the
// pinned release), each span cut to what this view reads:
//
//   traceId                     the trace, as the server cleaned the argument
//   summary                     GET /traces/{id}/summary
//     .startTimestampMillis, .endTimestampMillis   the whole trace, Unix milliseconds
//     .totalErrorSpansCount
//     .ai                       present when any span is an AI span: the whole trace's
//       .llmCallCount, .toolCallCount, .tokens{input, output, cacheRead, cacheWrite, reasoning}, .totalCost
//   spans[]                     the trace's AI spans in time order: LLM calls, tool calls, agent spans
//     .span_id, .name, service.name, .time_unix (Unix ms), .duration_nano,
//     .has_error, .status_code_string, .status_message
//     .attributes               only gen_ai.request.model, gen_ai.tool.name, gen_ai.agent.name,
//                               the gen_ai.usage.* token counts, and signoz.gen_ai.usage.tokens.cost
//     .formattedInput[]         messages: {role, name?, parts[]}
//     .formattedOutput[]        messages: {role, name?, parts[], finish_reason?}
//     .formatterWarnings[]      what SigNoz could not read of the span's messages
//   pagination                  hasMore, and nextCall: the signoz_get_trace_details call that
//                               reads the spans after the last one
//   omittedMessages             set when the first span left messages out to fit:
//                               {spanId, formattedInput?, formattedOutput?} counts
//   truncatedFieldCount         how many values were cut short; each ends in "… [cut: N characters]"
//   webUrl                      the trace's Thread tab in SigNoz, absent when the server knows no SigNoz address
//
// A part is {type, ...}: text {content}, reasoning {content}, compaction
// {content?}, tool_call {id?, name, arguments}, tool_call_response {id?,
// response}, server_tool_call {id?, name, server_tool_call},
// server_tool_call_response {id?, server_tool_call_response}, blob {modality,
// content (base64), mime_type?}, file {modality, file_id, mime_type?}, uri
// {modality, uri, mime_type?}, or any other type as sent.
//
// Message text is the user's data: this file returns it as strings, and the
// page puts strings into text nodes only. No part is ever loaded: a blob, a
// file, or a URI is named in words.

import { formatDuration, formatNumber } from "../chart/format.ts";

export interface ToolInput {
	traceId?: unknown;
}

export interface ToolResult {
	content?: unknown;
	structuredContent?: unknown;
	isError?: unknown;
}

/** How a finish reason reads: SigNoz's tones (FINISH_REASON_TONES in its AIThreadMessage/utils.ts). */
export type Tone = "success" | "warning" | "error" | "info";

/** Text longer than this shows its start and a control for the rest, as the SigNoz UI does (MAX_TEXT_LENGTH). */
export const MAX_TEXT_LENGTH = 1000;
/** A tool result this short, and not JSON, sits on its label line (SigNoz's MAX_INLINE_RESULT_LENGTH). */
export const MAX_INLINE_RESULT_LENGTH = 80;
/** Lines of a JSON value shown before a control for the rest; the SigNoz UI clamps a JSON tree at 10 rows. */
export const MAX_JSON_LINES = 10;

/** Text to show, with what of it is shown before the reader asks for the rest. */
export interface Text {
	text: string;
	/** The start shown first, or null when the whole text is short enough to show. */
	preview: string | null;
	/** How long the value was when the server cut it to fit the result, or null when it is whole. */
	cutFrom: number | null;
	/** Whether the text is JSON, written out with indentation. */
	json: boolean;
}

export interface ToolResultView {
	/** What the tool returned, as text. */
	content: Text;
	/** Whether it is short and plain enough to sit on the label line. */
	inline: boolean;
}

/** A tool span that ran a call, drawn on the call. */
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
	/** The call's result, from wherever in the conversation it was recorded, or null. */
	result: ToolResultView | null;
	ran: ToolRun | null;
}

export interface ResultPart {
	kind: "result";
	server: boolean;
	id: string;
	result: ToolResultView;
	/** The name of the call it answers, when that call is shown. */
	callName: string;
	/** Whether the result is drawn with its call, so only a mark stays here. */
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
	/** SigNoz's label for the role, or the role as sent when SigNoz has none. */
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

/** One span of the conversation. */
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
	/** Leading input messages that repeat a conversation shown above, kept for a reader who opens them. */
	repeated: Message[];
	input: Message[];
	output: Message[];
	warnings: string[];
	/** False when the span has no input or output messages at all. */
	recorded: boolean;
	/** A tool span drawn on the call it ran, not as a card of its own. */
	merged: boolean;
	/** Messages the result left out of this span to fit, by side. */
	omitted: { input: number; output: number };
	/** Messages of the span not in a shape this view reads, in whole or in part. */
	unread: number;
}

export interface Turn {
	/** The user's messages that start the turn, and the system messages sent with them. */
	prompt: Message[];
	/** The cards before the answer: model steps, tool calls, agent spans. */
	work: Card[];
	/** The model call whose output answers the turn, or null when no call in it does. */
	answer: Card | null;
}

export interface Totals {
	/** "trace" when the counts are SigNoz's for the whole trace, "shown" when they are added up from the spans shown. */
	scope: "trace" | "shown";
	more: boolean;
	llmCalls: number;
	toolCalls: number;
	tokens: Tokens;
	cost: number | null;
	/** Nanoseconds from the trace's first start to its last end, or null. */
	duration: number | null;
	/** Error spans in the whole trace, AI or not, or null when the summary gives none. */
	traceErrors: number | null;
	shownErrors: number;
	/** Models of the spans shown, in first-use order. */
	models: string[];
}

export interface Thread {
	traceId: string;
	/** The trace's start in Unix milliseconds, from the summary, or null. Card starts count from it. */
	startMillis: number | null;
	cards: Card[];
	turns: Turn[];
	totals: Totals;
	/** Whether more spans follow the ones in this result (pagination.hasMore): later messages, the final reply among them, may be missing. */
	more: boolean;
	/** How many spans the result holds, those this view cannot read among them: the banner says how many of them are shown, and a note says what is left out. */
	spanCount: number;
	/** The server's link to the conversation in SigNoz, as sent, when it is an absolute http or https URL; else null. */
	webUrl: string | null;
	/** Notes for the reader above the conversation: values shortened, entries this view cannot read. */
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

/** A number as the SigNoz UI reads an attribute: Number() of it, when finite. */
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

/** An object or a list parsed from JSON text, or null. */
function parseJsonValue(text: string): object | null {
	try {
		const parsed: unknown = JSON.parse(text);
		return typeof parsed === "object" && parsed !== null ? parsed : null;
	} catch {
		return null;
	}
}

/** A trace ID as signoz_render_thread reads it: lower case, without dashes, or the trace ID of a traceparent header. */
export function cleanTraceId(raw: string): string {
	const value = raw.trim().toLowerCase();
	const header = /^[0-9a-f]{2}-([0-9a-f]{32})-[0-9a-f]{16}-[0-9a-f]{2}$/.exec(value);
	return header ? header[1] : value.replaceAll("-", "");
}

/** The mark the server puts at the end of a value it cut to fit the result. */
const CUT_MARK = /… \[cut: (\d+) characters\]$/;

/** Text as the view shows it: JSON objects and lists written out, long text with its start first. */
export function textOf(value: unknown): Text {
	let text = typeof value === "string" ? value : value === undefined || value === null ? "" : (JSON.stringify(value, null, 2) ?? "");
	const cut = CUT_MARK.exec(text);
	let json = typeof value === "object" && value !== null;
	if (typeof value === "string") {
		// JSON text reads as a value: the SigNoz UI draws it as a tree.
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

/** The key that links a tool result to its call: server and client calls can share an id, so the kind is part of it. */
function callKey(id: string, server: boolean): string {
	return `${server ? "server" : "client"}:${id}`;
}

function resultView(value: unknown): ToolResultView {
	const content = textOf(value);
	return { content, inline: !content.json && content.text.length <= MAX_INLINE_RESULT_LENGTH };
}

/** Words for a part that holds or points at a file: never loaded, named instead. */
function mediaWords(part: Json, locale?: string): string {
	const type = asString(part.type);
	const modality = asString(part.modality) || "content";
	const mime = asString(part.mime_type);
	const kind = `${modality.charAt(0).toUpperCase()}${modality.slice(1)}${mime ? ` (${mime})` : ""}`;
	if (type === "blob") {
		// A blob cut to fit says the length SigNoz recorded, not the length left after the cut.
		const data = asString(part.content);
		const cut = CUT_MARK.exec(data);
		return `${kind}: ${formatNumber(cut ? Number(cut[1]) : data.length, locale, "exact")} characters of inline base64 data, not shown.`;
	}
	if (type === "file") {
		return `${kind}: file ${asString(part.file_id) || "with no id"} uploaded to the provider, not shown.`;
	}
	return `${kind} at ${asString(part.uri) || "an address not recorded"}, not loaded.`;
}

/** A part as the view draws it, or null when it is not an object with a type. */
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

/** A message as the view draws it, or null when it has no role or no list of parts. */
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
			// Own keys only: a role or a finish reason is text from the trace, and "constructor" is not a label.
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

/** A message's identity for spotting a repeat: its role and parts, keys in order, without finish_reason or name. */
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

/** The SigNoz UI's order (getAiSpanKind): a tool name makes a tool span, an agent name an agent span, a model or token count an LLM call. */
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

/**
 * Input tokens with cache reads and writes counted once, as the SigNoz UI
 * counts them (getTotalInputTokens): a provider that counts the cache inside
 * the input reports more input than cache, one that counts it apart less.
 */
export function totalInputTokens(tokens: Tokens): number {
	const input = tokens.input ?? 0;
	const cache = (tokens.cacheRead ?? 0) + (tokens.cacheWrite ?? 0);
	return input < cache ? input + cache : input;
}

/** The longest run of leading messages `input` shares with one of the conversations shown before it. */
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

/**
 * Reads the spans into cards, in the result's time order. A span's leading
 * input messages that repeat the start of a conversation shown before it (an
 * earlier span's input and output, in order) are kept apart as repeated: an
 * LLM call usually sends the whole conversation so far again. Only an exact
 * run from the first message counts, so a message is never hidden for
 * looking like another.
 */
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
		// A tool span holds its own call, never the conversation again: the same tool run twice with the same arguments is two runs.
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

/**
 * Puts each tool result with its call, across the whole conversation: the
 * SigNoz UI links a result only to a call in its own span. A result whose call
 * is shown earlier moves under that call and leaves a mark where it was, unless
 * the call already has a result that reads differently. A tool span that only
 * repeats a call shown earlier and returns its result is drawn on that call.
 *
 * An id names a call only in its place: some agents use one again. A call in
 * a model's output is always a new call. A model's input sends the
 * conversation again in order, so the nth call of an id in it is the nth call
 * recorded with that id; a tool span runs the latest. A result answers the
 * call of its id last met in its own span, else the latest recorded.
 */
function linkCalls(cards: Card[]): void {
	const recorded = new Map<string, CallPart[]>();
	// A call sent again, folded or not, with the call it repeats.
	const replays: [CallPart, CallPart][] = [];
	// Calls a model call made. Each is a row of the turn's work, which has a place for its span's notes.
	const byModel = new Set<CallPart>();
	// Calls a tool span has run, drawn on the call or as a row of its own. A call takes one span: a later run under its id, such as a retry, is a run of its own.
	const spanned = new Set<CallPart>();
	for (const card of cards) {
		const asked = partsOf(card.input);
		const answered = partsOf(card.output);
		// SigNoz's tool formatter leaves the id out when a tool span has none: its one call and its one result go together.
		const looseCalls = asked.filter((part): part is CallPart => part.kind === "call" && part.id === "");
		const looseResults = answered.filter((part): part is ResultPart => part.kind === "result" && part.id === "");
		if (card.kind === "tool" && looseCalls.length === 1 && looseResults.length === 1 && looseCalls[0].server === looseResults[0].server) {
			looseCalls[0].result = looseResults[0].result;
			looseResults[0].callName = looseCalls[0].name;
			looseResults[0].shownWithCall = true;
		}
		const only = asked.length === 1 && asked[0].kind === "call" && asked[0].id !== "" ? asked[0] : null;
		const ran = only ? recorded.get(callKey(only.id, only.server))?.at(-1) : undefined;
		// A span with notes of its own is drawn on its call only where the call's row can show them: a call recorded in an agent span or an input has no row.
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
					// A later run of a call a span already ran. It takes the call's place, so the conversation
					// sent again after it pairs with this run's result, and the calls after it keep their order.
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
	// A call sent again reads as the one it repeats, result included, so the mark its result leaves points at something.
	for (const [part, known] of replays) {
		part.result = known.result;
		part.ran = known.ran;
	}
}

/** Whether a message is the user's own words: a user message with something other than tool results. */
function isPrompt(message: Message): boolean {
	return message.role === "user" && message.parts.some((part) => part.kind !== "result");
}

/** Whether a call's output answers the turn: text, and no tool call to wait on. */
function answers(card: Card): boolean {
	const parts = partsOf(card.output);
	return card.kind === "llm" && parts.some((part) => part.kind === "text") && !parts.some((part) => part.kind === "call");
}

/**
 * Lays the cards out by turn. A turn starts at a card whose new input holds
 * user's words not lifted before, once the turn before it has a prompt or a
 * model call; that prompt, and the system messages sent with it, are lifted
 * out of the card. Words lifted before do not start a turn: a call whose
 * input does not repeat the one before from its first message (a system
 * message with the time in it) sends them again. The same words are new
 * when a card's input holds them more times than they were asked before
 * ("Continue" twice). Its answer is its last
 * model call whose output is text with no tool call; the cards before that
 * are its work. A tool span drawn on its call is in no turn's list.
 */
function layTurns(cards: Card[]): Turn[] {
	const groups: { prompt: Message[]; cards: Card[] }[] = [];
	const asked = new Map<string, number>();
	const said = (message: Message): string => JSON.stringify([message.role, message.parts]);
	for (const card of cards) {
		// The nth time a card's input holds some words, folded history included, they are new if asked fewer than n times before.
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

/** What the view says when the result has not come within the wait. src/shared/fallbacks.ts holds the other views' words. */
export const LATE_RESULT = "The result has not arrived yet. It may still come, and the conversation draws when it does. If it does not, ask for the thread again.";

/** What a result that draws no conversation adds when more spans follow it. */
const MORE_UNSHOWN = "More spans follow these: ask the assistant to read the rest of this thread.";

/** What the view says of a trace with no AI spans, after the SigNoz UI's words (ThreadNoAiSpans). */
export const NO_AI_SPANS = "This trace has no spans from AI-related actions, so it has no conversation to show.";

/** The title to show while the conversation is still being read. */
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

/**
 * The server's link, unchanged, when it is an absolute http or https URL, or
 * null. The page hands it to the host to open and never builds or edits one,
 * so a relative path or another scheme (javascript:, data:) is no link at all.
 */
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

/**
 * Builds the view for a finished call. It never throws: a host mounts the view
 * for every call, including ones that failed.
 */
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

/**
 * Tokens as a card or the totals show them: in and out, then the reasoning
 * count SigNoz has. A card adds its cache counts; the totals give them an
 * entry of their own (cacheWords).
 */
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

/** The cache counts SigNoz has, zeros too: the totals then say that nothing was read from the cache or written to it. */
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

/** A cost in US dollars, with the digits a fraction of a cent needs. */
export function costWords(cost: number, locale?: string): string {
	const options: Intl.NumberFormatOptions = { style: "currency", currency: "USD", maximumSignificantDigits: 4 };
	try {
		return new Intl.NumberFormat(locale, options).format(cost);
	} catch {
		// A host can send a tag this browser does not know.
		return new Intl.NumberFormat(undefined, options).format(cost);
	}
}

/** What a card's header says after its name: model, tool, or agent, then duration, tokens, cost. */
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

/** The totals over the conversation, as label and value pairs. */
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

/** What a card says of messages it does not show in full: none recorded, messages left out, and messages it could not read. */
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

/** What a mark says where a tool result was, when the result is drawn with its call. */
export function movedResultWords(part: ResultPart): string {
	return `Result of ${part.callName || "the tool call"}: shown with its call.`;
}

/** What a value cut to fit the result says. */
export function cutWords(content: Text, locale?: string): string | null {
	return content.cutFrom === null ? null : `Shortened to fit: ${formatNumber(content.cutFrom, locale, "exact")} characters in all.`;
}

// The chat layout. Everything below derives what the page draws from a built
// thread: who speaks, when a turn starts, the agent's work as a timeline, and
// the receipt under a reply. It reads the cards and turns and changes neither.

/** What a span with no messages says, on its card and in the chat. */
export const NO_MESSAGES_NOTE = "This span has no input or output messages recorded.";

/** What the chat says once when no span of the result has a message to show. */
export const SILENT_NOTE = "These spans record no messages, so there is no conversation text to show. This is what the agent did.";

/** Who the conversation is with: the agent's name, else the service's, else the title. */
export interface Persona {
	name: string;
	/** One or two letters for the avatar. */
	initials: string;
}

/** One or two capital letters from a name: the first letters of its first two words, else its first two letters. */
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

/** The agent of the first agent span, else the first span's service, else the fallback (the page's title). */
export function persona(thread: Thread, fallback: string): Persona {
	const name = thread.cards.find((card) => card.kind === "agent" && card.agentName)?.agentName || thread.cards.find((card) => card.service)?.service || fallback;
	return { name, initials: initials(name) };
}

/** The cards a turn holds, the tool spans drawn on its calls included. */
function turnCards(thread: Thread, turn: Turn): Card[] {
	const own = [...turn.work, ...(turn.answer ? [turn.answer] : [])];
	// Only calls a card made: a call in its input is the conversation sent again, and its span ran in an earlier turn.
	const ran = own.flatMap((card) => card.output.flatMap((message) => message.parts)).flatMap((part) => (part.kind === "call" && part.ran ? [thread.cards[part.ran.card]] : []));
	return [...own, ...ran].filter((card): card is Card => card !== undefined);
}

/** When a turn starts: its earliest span, in nanoseconds from the start of the trace, or null for a turn with no span. */
export function turnStart(thread: Thread, turn: Turn): number | null {
	const cards = turnCards(thread, turn);
	return cards.length === 0 ? null : cards.reduce((earliest, card) => Math.min(earliest, card.start), Number.POSITIVE_INFINITY);
}

/** The clock time a turn starts, in Unix seconds, for the divider above it, or null when the trace's start is not known. */
export function turnClock(thread: Thread, turn: Turn): number | null {
	const start = turnStart(thread, turn);
	return thread.startMillis === null || start === null ? null : (thread.startMillis + start / 1e6) / 1000;
}

/** Where a message sits in the chat, and who it is from in words. */
export interface Speaker {
	/** user: a bubble on the right; agent: a bubble on the left; system: a closed pill in the middle. */
	side: "user" | "agent" | "system";
	/** Who speaks, for assistive tech: "User", "Assistant", or the role as sent. */
	who: string;
	/** The sender's own name, shown small above the bubble, or "". */
	name: string;
}

export function speaker(message: Message): Speaker {
	const side = message.closed ? "system" : message.role === "user" ? "user" : "agent";
	return { side, who: message.label || "Unknown sender", name: message.name };
}

/** What a closed system or developer message says on its pill. */
export function pillLabel(message: Message): string {
	return message.role === "developer" ? "Developer message" : message.role === "system" ? "System prompt" : `${message.label} message`;
}

export type StepKind = "model" | "tool" | "agent" | "span";

/** One row of the agent's work: a model call, a tool call, or another span. */
export interface Step {
	kind: StepKind;
	/** Nanoseconds from the start of the turn, or null when no span gives a time. */
	offset: number | null;
	name: string;
	/** What the row says after its name: model, duration, tokens, cost. */
	facts: string[];
	failed: boolean;
	/** Whether a span of the result ran this step: a call with none is only what the model asked for. */
	ran: boolean;
	/** The span's status message, shown when it failed. */
	error: string;
	/** For a tool step, the call with its arguments and its result, or null. */
	call: CallPart | null;
	/** For a model step, what it said and did other than call tools, in order. */
	parts: Part[];
	/** Messages of the span drawn on the row: a lone tool span's that are not its call. */
	messages: Message[];
	/** The messages a model call sent again or received from above, folded behind a disclosure, or null. */
	context: Context | null;
	notes: string[];
}

/** The input a model call sent that the chat has already shown: the conversation again, and results drawn with their calls. */
export interface Context {
	words: string;
	messages: Message[];
}

/** The input of a model call that the chat shows elsewhere, or null when it sent nothing more than its prompt. */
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

/** A span's name on a tool's row, unless it only repeats the tool's name, as the usual "execute_tool name" does. */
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
		// The span drawn on this call has no card of its own: what SigNoz could not read of it is said here.
		notes: ran ? cardNotes(ran, locale).filter((note) => note !== NO_MESSAGES_NOTE) : [],
	};
}

/**
 * The agent's work in a turn, as rows in time order: each model call, then
 * each tool it called (at the time the tool span started, with its result
 * and its error), and each other span. A tool span that is a card of its own
 * is one tool row with its call when it holds one call. In a thread where no
 * span records messages, the rows do not each say so: the chat says it once.
 */
export function workSteps(thread: Thread, turn: Turn, locale?: string): Step[] {
	// Without the trace's start no span has a time, so no step has an offset.
	const from = thread.startMillis === null ? null : turnStart(thread, turn);
	const silent = silentThread(thread);
	// An agent span rarely records messages, and a silent thread says it once: neither repeats the note on its row.
	const notesOf = (card: Card): string[] => cardNotes(card, locale).filter((note) => !((silent || card.kind === "agent") && note === NO_MESSAGES_NOTE));
	const steps: Step[] = [];
	for (const card of turn.work) {
		const base = { offset: from === null ? null : card.start - from, name: card.name, failed: card.error, ran: true, error: card.error ? card.statusMessage : "", call: null, parts: [], messages: [], context: null, notes: notesOf(card) };
		if (card.kind === "llm") {
			const outputParts = card.output.flatMap((message) => message.parts);
			// A step cut short or filtered says so on its row, as a reply does under its bubble.
			const stopped = card.output.flatMap((message) => finishWarning(message) ?? []);
			const calls = outputParts.filter((part): part is CallPart => part.kind === "call");
			// A model that calls a tool often sends an empty text beside the call: that is not "no content".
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
			// The row is named for the tool, so its facts do not open with the tool's name again.
			const facts = cardFacts(card, locale);
			steps.push({ ...base, kind: "tool", name, facts: [...(call?.server ? ["server tool"] : []), ...spanFacts(card.name, name), ...(facts[0] === name ? facts.slice(1) : facts)], call, messages });
			continue;
		}
		steps.push({ ...base, kind: card.kind === "agent" ? "agent" : "span", facts: cardFacts(card, locale), messages: [...card.repeated, ...card.input, ...card.output] });
	}
	// The rail reads in time order: tools called at once, and model calls that overlap, are listed as they
	// started. A step with no time (a call no span ran) stays after the step it followed.
	let latest = Number.NEGATIVE_INFINITY;
	const timed = steps.map((step) => {
		latest = step.offset ?? latest;
		return { step, at: latest };
	});
	return timed.sort((a, b) => a.at - b.at).map(({ step }) => step);
}

/** A tool as the work's one-line summary names it: done, failed, or with no result in the spans shown. */
export interface ToolMark {
	name: string;
	state: "done" | "failed" | "unknown";
	/** The mark to draw, so color is not the only sign. */
	mark: string;
	/** The state in words, for assistive tech. */
	words: string;
}

export interface WorkSummary {
	/** How long the agent worked before its reply, or before its last step ended, in nanoseconds, or null. */
	worked: number | null;
	tools: ToolMark[];
	/** Model calls among the steps. */
	models: number;
	failed: number;
	/** Failed steps that are not tools: no tool mark shows them, so the line then counts every failed step in words. */
	failedOther: number;
	/** The work starts open when a step failed or when no reply follows it. */
	open: boolean;
}

// "In the spans shown": when more spans follow, the result may be in one of them.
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
			// A tool span that ended without an error ran; a call with no span and no result recorded is not known.
			const state = step.failed ? "failed" : step.call?.result || step.ran ? "done" : "unknown";
			const [mark, words] = MARKS[state];
			return { name: step.name, state, mark, words };
		});
	const failed = steps.filter((step) => step.failed).length;
	const failedOther = steps.filter((step) => step.failed && step.kind !== "tool").length;
	return { worked, tools, models: steps.filter((step) => step.kind === "model").length, failed, failedOther, open: failed > 0 || turn.answer === null };
}

/** The words of the work's one-line summary before its tools: how long, and what ran when no tool did. */
export function workWords(summary: WorkSummary, locale?: string): string {
	const time = summary.worked === null ? "Worked" : `Worked for ${formatDuration(summary.worked, locale)}`;
	const what = summary.tools.length === 0 && summary.models > 0 ? `: ${plural(summary.models, "model call", "model calls", locale)}` : "";
	return `${time}${what}${summary.failedOther > 0 ? `, ${plural(summary.failed, "step", "steps", locale)} failed` : ""}`;
}

/** A step's offset from the start of its turn, as the rail shows it: "+1.9 s". */
export function offsetWords(offset: number | null, locale?: string): string {
	if (offset === null) {
		return "";
	}
	return offset <= 0 ? "+0" : `+${formatDuration(offset, locale)}`;
}

/** The step's kind in words, for assistive tech and the rail's row name. */
export function stepKindWords(kind: StepKind): string {
	return { model: "Model call", tool: "Tool call", agent: "Agent span", span: "Span" }[kind];
}

/** The quiet line under a reply: model, how long the call took, tokens, cost. */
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

/** A finish reason that is neither an ordinary stop nor a warning, such as one this view does not know: shown as sent, quietly. */
function finishFacts(card: Card): string[] {
	return card.output.flatMap((message) => (message.finishReason && message.tone === "info" ? [`finish reason ${message.finishReason}`] : []));
}

/** What a reply says of how it ended, only when it did not end in an ordinary stop: a cut-off answer, a filter, an error. */
export function finishWarning(message: Message): string | null {
	if (!message.finishReason || (message.tone !== "warning" && message.tone !== "error")) {
		return null;
	}
	const why: Record<string, string> = { length: "it reached its output limit", content_filter: "a content filter stopped it", error: "it ended in an error" };
	const reason = message.finishReason.toLowerCase();
	return `The reply stopped early: ${why[reason] ?? reason} (finish reason ${message.finishReason}).`;
}

/** How a message inside a step ended, when not in an ordinary stop: the warning a reply gives, or the reason as sent. */
export function finishWords(message: Message): string | null {
	return finishWarning(message) ?? (message.finishReason && message.tone === "info" ? `Finish reason ${message.finishReason}` : null);
}

/** Whether no span of the thread records a message: the chat then shows what the agent did instead of a conversation. */
export function silentThread(thread: Thread): boolean {
	return thread.cards.length > 0 && thread.cards.every((card) => !card.recorded);
}

/** The banner above a partial conversation: a heading, then what is shown and how to read the rest. */
export interface PartialBanner {
	heading: string;
	lines: string[];
}

/**
 * What the page says above the conversation when more spans follow, or null
 * when the result holds all of it. It counts the spans of the result, saying
 * how many of them are shown when some cannot be read, and claims no total. linkable is whether the page shows the button that opens the
 * thread in SigNoz.
 */
export function partialBanner(thread: Thread, linkable: boolean, locale?: string): PartialBanner | null {
	if (!thread.more) {
		return null;
	}
	// With spans this view cannot read, it says how many of those sent it shows.
	const sent = formatNumber(thread.spanCount, locale, "exact");
	const shown = thread.spanCount === 1 ? "Showing only the first span." : thread.cards.length < thread.spanCount ? `Showing ${formatNumber(thread.cards.length, locale, "exact")} of the first ${sent} spans.` : `Showing the first ${sent} spans.`;
	return {
		heading: "Partial conversation",
		lines: [`${shown} Later messages, including the final reply, may be missing.`, `To read the rest, ask the assistant to read the remaining spans of this thread${linkable ? ", or open the thread in SigNoz with the button above" : ""}.`],
	};
}

/** What ends the transcript when more of the conversation follows the spans shown, or null. */
export function endNote(thread: Thread): string | null {
	return thread.more ? "The conversation continues past this point. Later messages are not shown." : null;
}

/** The button's label and what the page says when the host does not open the link. */
export const OPEN_LABEL = "Open thread in SigNoz";
export const OPEN_FAILED = "The thread could not be opened from here. Copy this address into your browser:";
