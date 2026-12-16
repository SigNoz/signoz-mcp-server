// The host side of a browser test: what an MCP Apps host does to show a view.
// It puts the page's HTML in a sandboxed iframe with no origin of its own,
// talks to it through the AppBridge of @modelcontextprotocol/ext-apps, and
// sends it the call's arguments and result. harness.ts bundles this file and
// serves it as the page the view's frame sits in; it is never part of a view.

import { AppBridge, PostMessageTransport } from "@modelcontextprotocol/ext-apps/app-bridge";
import type { McpUiHostContext } from "@modelcontextprotocol/ext-apps/app-bridge";

export interface Load {
	html: string;
	width: number;
	context: McpUiHostContext;
}

/** What the view asked of the host beyond showing itself: a view sends nothing anywhere, so a test expects none. */
const asked: string[] = [];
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
	// Every capability a view could use, so a view that tries one reaches a handler that records it.
	bridge = new AppBridge(
		null,
		{ name: "browser-test-host", version: "1.0.0" },
		{ openLinks: {}, downloadFile: {}, serverTools: {}, serverResources: {}, logging: {}, message: {}, updateModelContext: {} },
		{ hostContext: spec.context },
	);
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
	bridge.onopenlink = async () => record("ui/open-link");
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
