// These notices stay in the view. The model never receives them.

/** The MCP TypeScript SDK times out after 60 seconds by default. Warn sooner and still render late results. */
export const RESULT_WAIT_MS = 20_000;

/** Start on connect and each tool input. Stop on result or cancellation. */
export function resultWait(onLate: () => void): { start(): void; stop(): void } {
	let timer: ReturnType<typeof setTimeout> | undefined;
	return {
		start() {
			clearTimeout(timer);
			timer = setTimeout(onLate, RESULT_WAIT_MS);
		},
		stop() {
			clearTimeout(timer);
			timer = undefined;
		},
	};
}

export const LATE_RESULT = {
	chart: "The result has not arrived yet. It may still come, and the chart draws when it does. If it does not, ask for the chart again.",
	trace: "The result has not arrived yet. It may still come, and the waterfall draws when it does. If it does not, ask for the trace again.",
} as const;

// Remember state separately because tooltips share the live region. Redrawing the
// same state must not trigger a second announcement.
export function stateReadout(readout: HTMLElement): (state: string) => void {
	let reported = "";
	return (state) => {
		if (state !== reported) {
			reported = state;
			readout.textContent = state;
		}
	};
}

export const FAULT_LABEL = "Display error";
export const FAULT_TEXT = "Part of this view could not be drawn, so what is shown may be incomplete. The tool result still has the data.";

/** ResizeObserver loop notices have no error object. Leave those to the console. */
export function watchFaults(onFault: () => void): void {
	window.addEventListener("error", (event) => {
		if (event.error !== null && event.error !== undefined) {
			onFault();
		}
	});
	window.addEventListener("unhandledrejection", () => onFault());
}

/** The SDK catches exceptions from host handlers before global error listeners see them. */
export function guarded<T extends unknown[]>(onFault: () => void, handler: (...args: T) => void): (...args: T) => void {
	return (...args) => {
		try {
			handler(...args);
		} catch {
			onFault();
		}
	};
}
