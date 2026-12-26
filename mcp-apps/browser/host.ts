// The harness bundles this test host separately from the sandboxed view.

import { AppBridge, PostMessageTransport } from "@modelcontextprotocol/ext-apps/app-bridge";
import type { McpUiHostCapabilities, McpUiHostContext } from "@modelcontextprotocol/ext-apps/app-bridge";

// By default, opening a link fails the test. Other modes record the URL in
// opened(), and "hold" defers the response until the test calls answer().
export type OpenLink = "refuse" | "open" | "isError" | "throw" | "hold";
export type Answer = "open" | "isError" | "throw";

export interface HostOptions {
	capabilities?: McpUiHostCapabilities;
	openLink?: OpenLink;
}

export interface Load {
	html: string;
	width: number;
	context: McpUiHostContext;
	host?: HostOptions;
}

/** Advertise every capability so unexpected requests reach the recording handlers. */
const EVERY_CAPABILITY: McpUiHostCapabilities = { openLinks: {}, downloadFile: {}, serverTools: {}, serverResources: {}, logging: {}, message: {}, updateModelContext: {} };

const asked: string[] = [];
const opened: string[] = [];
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
	// Full-screen tests expect a response even when the host keeps the current mode.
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
	// The ping completes only after the view has processed the answer.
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
