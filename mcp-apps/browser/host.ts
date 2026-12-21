// The host side of a browser test: what an MCP Apps host does to show a view.
// It puts the page's HTML in a sandboxed iframe with no origin of its own,
// talks to it through the AppBridge of @modelcontextprotocol/ext-apps, and
// sends it the call's arguments and result. harness.ts bundles this file and
// serves it as the page the view's frame sits in; it is never part of a view.

import { AppBridge, PostMessageTransport } from "@modelcontextprotocol/ext-apps/app-bridge";
import type { McpUiHostCapabilities, McpUiHostContext } from "@modelcontextprotocol/ext-apps/app-bridge";

/**
 * How the host answers a view that asks it to open a link: refuse (the
 * default: the ask is recorded as a problem and throws, so a view that must
 * not ask fails its case), open it, answer isError, throw, or hold each ask
 * until the test answers it with answer(). Every mode but refuse records the
 * URL in opened() instead.
 */
export type OpenLink = "refuse" | "open" | "isError" | "throw" | "hold";
/** How a held ask ends. */
export type Answer = "open" | "isError" | "throw";

export interface HostOptions {
	/** The capabilities the host declares. Default: every capability a view could use. */
	capabilities?: McpUiHostCapabilities;
	openLink?: OpenLink;
}

export interface Load {
	html: string;
	width: number;
	context: McpUiHostContext;
	host?: HostOptions;
}

/** Every capability a view could use, so a view that tries one reaches a handler that records it. */
const EVERY_CAPABILITY: McpUiHostCapabilities = { openLinks: {}, downloadFile: {}, serverTools: {}, serverResources: {}, logging: {}, message: {}, updateModelContext: {} };

/** What the view asked of the host beyond showing itself: a view sends nothing anywhere, so a test expects none. */
const asked: string[] = [];
/** The URLs a view asked the host to open, in a case that lets it. */
const opened: string[] = [];
/** The asks a holding host has not answered yet, in the order they came. */
const held: ((answer: Answer) => void)[] = [];
let bridge: AppBridge | undefined;
let frame: HTMLIFrameElement | undefined;

function connected(): AppBridge {
	if (!bridge) {
		throw new Error("load() first");
	}
	return bridge;
}

async function load(spec: Load): Promise<void> {
	frame = document.createElement("iframe");
	frame.setAttribute("sandbox", "allow-scripts");
	frame.style.cssText = `width:${spec.width}px;height:200px;border:0;display:block`;
	document.body.append(frame);
	bridge = new AppBridge(null, { name: "browser-test-host", version: "1.0.0" }, spec.host?.capabilities ?? EVERY_CAPABILITY, { hostContext: spec.context });
	const shown = frame;
	bridge.onsizechange = ({ height }) => {
		if (height !== undefined) {
			shown.style.height = `${Math.ceil(height)}px`;
		}
	};
	// Answered, so a view that asks goes on, and recorded: a case that asks for full screen on purpose expects it.
	bridge.onrequestdisplaymode = async () => {
		asked.push("ui/request-display-mode");
		return { mode: spec.context.displayMode ?? "inline" };
	};
	const record = (method: string) => {
		asked.push(method);
		throw new Error(`a view must not ask for ${method}`);
	};
	bridge.oncalltool = async () => record("tools/call");
	bridge.onlistresources = async () => record("resources/list");
	bridge.onreadresource = async () => record("resources/read");
	bridge.onlistprompts = async () => record("prompts/list");
	bridge.onmessage = async () => record("ui/message");
	const openLink = spec.host?.openLink ?? "refuse";
	bridge.onopenlink = async ({ url }) => {
		if (openLink === "refuse") {
			return record("ui/open-link");
		}
		opened.push(url);
		const answer = openLink === "hold" ? await new Promise<Answer>((resolve) => held.push(resolve)) : openLink;
		if (answer === "throw") {
			throw new Error("the host could not open the link, as the test asked");
		}
		return answer === "isError" ? { isError: true } : {};
	};
	bridge.ondownloadfile = async () => record("ui/download-file");
	bridge.onupdatemodelcontext = async () => record("ui/update-model-context");
	bridge.oncreatesamplingmessage = async () => record("sampling/createMessage");
	bridge.onloggingmessage = () => {
		asked.push("notifications/message");
	};
	const initialized = new Promise<void>((resolve) => {
		connected().oninitialized = () => resolve();
	});
	await bridge.connect(new PostMessageTransport(frame.contentWindow as Window, frame.contentWindow as Window));
	frame.srcdoc = spec.html;
	await initialized;
}

const host = {
	load,
	asked: () => [...asked],
	opened: () => [...opened],
	// Resolves once the view has handled the answer: the host sends it, then a ping, and the view answers the ping after it.
	answer: async (at: number, answer: Answer) => {
		held[at](answer);
		await new Promise((sent) => setTimeout(sent, 0));
		await connected().request({ method: "ping" });
	},
	input: (args: Record<string, unknown>) => connected().sendToolInput({ arguments: args }),
	result: (result: Record<string, unknown>) => connected().sendToolResult(result as Parameters<AppBridge["sendToolResult"]>[0]),
	cancel: (reason?: string) => connected().sendToolCancelled(reason === undefined ? {} : { reason }),
	change: (context: McpUiHostContext) => connected().sendHostContextChange(context),
};

declare global {
	interface Window {
		host: typeof host;
	}
}

window.host = host;
