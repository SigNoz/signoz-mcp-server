// What both views do when the host or the browser does not give them what a
// drawing needs: a result that does not come, and an error nothing caught.
// Each ends in words on the page. Nothing is sent anywhere: the model does not
// see these messages, so they speak to the reader only.

/**
 * How long a view waits, after the host connects or sends a call's arguments,
 * before it says the result has not arrived. A render tool's query takes
 * seconds; the MCP TypeScript SDK times a request out after 60 s by default,
 * so a result may still come after this, and the view draws it when it does.
 */
export const RESULT_WAIT_MS = 20_000;

/** A timer for the result: start() on connect and on each call's arguments, stop() when the result or a cancellation comes. */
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

/** What a view says when the result has not come within the wait. */
export const LATE_RESULT = {
	chart: "The result has not arrived yet. It may still come, and the chart draws when it does. If it does not, ask for the chart again.",
	trace: "The result has not arrived yet. It may still come, and the waterfall draws when it does. If it does not, ask for the trace again.",
} as const;

/**
 * Reports a view's state, such as a late result, in its one persistent live
 * region, the readout, and writes the region only when that state changes: a
 * redraw of the same state, after a theme change for one, announces nothing
 * again. The last state is remembered, not read back, because other messages,
 * such as a tooltip read aloud, also use the readout.
 */
export function stateReadout(readout: HTMLElement): (state: string) => void {
	let reported = "";
	return (state) => {
		if (state !== reported) {
			reported = state;
			readout.textContent = state;
		}
	};
}

/** What a view says when an error stopped part of it from drawing. */
export const FAULT_LABEL = "Display error";
export const FAULT_TEXT = "Part of this view could not be drawn, so what is shown may be incomplete. The tool result still has the data.";

/**
 * Calls onFault for an exception nothing caught: in an event handler, an
 * observer, a timer, or a microtask, such as the one a chart draws in, and for
 * a promise left rejected, such as one a host's answer settles. A notice with
 * no error, such as the one a ResizeObserver loop raises, is not a fault. The
 * error still reaches the console.
 */
export function watchFaults(onFault: () => void): void {
	window.addEventListener("error", (event) => {
		if (event.error !== null && event.error !== undefined) {
			onFault();
		}
	});
	window.addEventListener("unhandledrejection", () => onFault());
}

/**
 * A host message handler that ends in onFault when it throws. The SDK runs
 * each handler in a promise chain and drops what it throws, so without this an
 * error there leaves the page as it was, without a word.
 */
export function guarded<T extends unknown[]>(onFault: () => void, handler: (...args: T) => void): (...args: T) => void {
	return (...args) => {
		try {
			handler(...args);
		} catch {
			onFault();
		}
	};
}
