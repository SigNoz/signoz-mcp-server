// The chart view: what an MCP Apps host shows for a signoz_render_chart or
// signoz_query_dashboard_panel call.
//
// The host loads this page in a sandboxed iframe and sends it the call's
// arguments and result over postMessage. The page draws them and asks the
// server for nothing: every number on screen came from the one tool result
// the model also received.
//
// A time series is drawn with uPlot as lines, areas, or bars, stacked when a
// saved panel asks for it. A scalar result is plain HTML: a headline number,
// one bar per row, or a table.

import { App, applyDocumentTheme, applyHostStyleVariables } from "@modelcontextprotocol/ext-apps";
import type { McpUiHostContext } from "@modelcontextprotocol/ext-apps";
import uPlot from "uplot";

import { formatFull, formatExact, formatNumber, formatStep, formatTableValue, formatTick, formatTimestamp, formatValue, formatWindow, isPlainUnit, isWrittenOut, unitLabel } from "./format.ts";
import type { Locale } from "./format.ts";
import { FAULT_LABEL, FAULT_TEXT, LATE_RESULT, guarded, resultWait, stateReadout, watchFaults } from "../shared/fallbacks.ts";
import { MAX_PANELS, TABLE_COLUMNS, bridgeNote, buildView, chartLabel, cursorBucket, donut, donutTotalSize, emptyMessage, listCellText, listRowsNote, emptyNote, modeAfterChange, modeAnswered, nextBucket, notDrawnText, partialNote, pendingTitle, plotPanel, ruleText, screenControl, shareText, timeAxisRange, unreadNote, verdictText, zoomText, zoomTo } from "./model.ts";
import type { DisplayMode, LineStyle, Paint, Panel, PanelState, PlotFill, Section, ToolInput, ToolResult, Unread, View, Zoom } from "./model.ts";

/** Categorical color slots defined in styles.css. Later series share one gray. */
const SERIES_SLOTS = 8;
const PANEL_HEIGHT = 240;
const PANEL_HEIGHT_STACKED = 180;
/** In full screen the plots get the room the host gives the view. */
const PANEL_HEIGHT_FULL = 480;
const PANEL_HEIGHT_STACKED_FULL = 320;
/** A drag shorter than this many pixels is a click, not a zoom. */
const ZOOM_MIN_DRAG = 6;
/** Rows a tooltip lists before it says how many it left out. */
const TOOLTIP_ROWS = 10;
/**
 * The marks below follow the SigNoz UI, so a chart here reads like the same
 * chart there: its grid, its ring around a point of a partial bucket, and its
 * dashed threshold line. Sizes are CSS pixels. The UI sizes a threshold line
 * in canvas pixels (2 wide, dashes of 10 and 5), so it is half as heavy on a
 * 2x display; the line here is one size, between the two.
 */
const GRID_WIDTH = 0.2;
const TICK_WIDTH = 0.3;
const PARTIAL_DOT_RADIUS = 2.5;
const PARTIAL_GAP = 3;
const PARTIAL_WIDTH = 1.5;
const PARTIAL_DASH = [2, 2];
const THRESHOLD_WIDTH = 1.5;
const THRESHOLD_DASH = [6, 3];
/** The color SigNoz gives a threshold that saves none. */
const THRESHOLD_COLOR = "red";
/** Characters of a threshold's label the chart draws at most: no plot is wide enough for more. */
const THRESHOLD_LABEL_LETTERS = 200;
/** Thresholds the note under a chart names before it says how many more there are. */
const THRESHOLD_NOTE_ROWS = 20;
/** Bars a section draws before it says how many rows it left to the table. */
const BAR_ROWS = 20;

const root = document.getElementById("app") as HTMLElement;

// Screen readers treat a chart with role="img" as one object. Announce keyboard
// selections outside it, without reading every pointer movement aloud.
const readout = el("div", "sr-only");
readout.setAttribute("role", "status");
readout.setAttribute("aria-live", "polite");
readout.setAttribute("aria-atomic", "true");
root.before(readout);
const report = stateReadout(readout);

function announceTooltip(tooltip: HTMLElement): void {
	readout.textContent = Array.from(tooltip.children, (line) =>
		Array.from(line.childNodes, (cell) => cell.textContent).filter(Boolean).join(" "),
	).join(". ");
}

let input: ToolInput | undefined;
let result: ToolResult | undefined;
let cancelled: string | undefined;
let where: Locale = {};
/** Series the reader switched off in the legend, by series key. */
const hidden = new Set<string>();
/** Sections the reader opened under the chart, so a redraw does not close them. */
const opened = new Set<string>();
/** The time range the reader zoomed the charts to, or null for the whole range. A redraw keeps it. */
let zoom: Zoom | null = null;
/** How the host shows the view. */
let displayMode: DisplayMode = "inline";
/** Gives the plots of the current render the height of the display mode. */
let fitPlots: (() => void) | undefined;
/** The full screen control of the current render, if the host offers full screen. */
let screenToggle: HTMLButtonElement | undefined;
/** Modes the host refused: the control never asks for one again in the life of the page. */
const refused = new Set<DisplayMode>();
/** Tears down the charts of the current render. */
let dispose: (() => void) | undefined;

function el<K extends keyof HTMLElementTagNameMap>(tag: K, className?: string, text?: string): HTMLElementTagNameMap[K] {
	const node = document.createElement(tag);
	if (className) {
		node.className = className;
	}
	// Titles, labels, and notes come from tool arguments and query results:
	// they go in as text, never as markup.
	if (text !== undefined) {
		node.textContent = text;
	}
	return node;
}

/**
 * A CSS color as one the canvas can paint. Host variables and the fallbacks
 * are light-dark() pairs, which a custom property hands back unresolved, so a
 * probe element resolves them through a real property.
 */
function paintable(color: string): string {
	const probe = el("span");
	probe.style.color = color;
	probe.style.display = "none";
	document.body.append(probe);
	const resolved = getComputedStyle(probe).color;
	probe.remove();
	return resolved;
}

function cssColor(variable: string): string {
	return paintable(`var(${variable})`);
}

/**
 * A color a panel saved, as the rgb() the browser computes for it, or null when
 * it is not a color. A canvas given other text keeps its last color without a
 * word, and saved text never goes into a style as written.
 */
function savedColor(color: string | null): string | null {
	return color !== null && color !== "" && CSS.supports("color", color) ? paintable(color) : null;
}

/**
 * The CSS color of each series, by key. A series the panel saved a color for
 * keeps it and takes no slot; the rest take the slots in order, then the gray.
 */
function seriesColors(view: Extract<View, { kind: "chart" }>): { colors: Map<string, string>; saved: number } {
	const own = new Map<string, string>();
	for (const panel of view.panels) {
		for (const series of panel.series) {
			const color = own.has(series.key) ? null : savedColor(series.color);
			if (color !== null) {
				own.set(series.key, color);
			}
		}
	}
	const colors = new Map<string, string>();
	let slot = 0;
	for (const key of view.colorOrder) {
		const color = own.get(key);
		if (color !== undefined) {
			colors.set(key, color);
			continue;
		}
		slot += 1;
		colors.set(key, slot <= SERIES_SLOTS ? `var(--series-${slot})` : "var(--series-rest)");
	}
	return { colors, saved: own.size };
}

/**
 * The start of a threshold's label as whole characters, so an accent or a
 * joined emoji stays with its letter when the label is cut. At most `most` of
 * them: the label is as long as its author made it.
 */
const graphemes = typeof Intl.Segmenter === "function" ? new Intl.Segmenter(undefined, { granularity: "grapheme" }) : null;

function labelLetters(label: string, most: number): { letters: string[]; cut: boolean } {
	// Not through the two halves of one character.
	const head = label.slice(0, most * 8).replace(/[\uD800-\uDBFF]$/, "");
	const letters = graphemes ? Array.from(graphemes.segment(head), (part) => part.segment) : [...head];
	if (head.length < label.length) {
		// The cut may have gone through the last one.
		letters.pop();
	}
	return { letters: letters.slice(0, most), cut: letters.length > most || head.length < label.length };
}

type Rgba = [red: number, green: number, blue: number, alpha: number];

let pixel: CanvasRenderingContext2D | null | undefined;

/**
 * The red, green, and blue (0 to 255) and the alpha (0 to 1) of a color, read
 * back from a pixel painted with it, so rgb(), oklch(), and a translucent color
 * all read the same way. null when the canvas does not take the color, or the
 * client refuses any step of the measure: the colors then go unmeasured.
 */
function rgba(color: string): Rgba | null {
	if (pixel === null) {
		return null;
	}
	// A client can refuse a canvas, or reading a pixel back (a SecurityError), by throwing.
	try {
		if (pixel === undefined) {
			const canvas = document.createElement("canvas");
			canvas.width = 1;
			canvas.height = 1;
			pixel = canvas.getContext("2d", { willReadFrequently: true });
			if (!pixel) {
				return null;
			}
		}
		const context = pixel;
		// A canvas keeps its last color when it is given text it cannot paint, so two
		// different starting colors tell a refusal from a match.
		const taken = ["#010203", "#030201"].some((start) => {
			context.fillStyle = start;
			context.fillStyle = color;
			return context.fillStyle !== start;
		});
		if (!taken) {
			return null;
		}
		context.clearRect(0, 0, 1, 1);
		context.fillRect(0, 0, 1, 1);
		const [red, green, blue, alpha] = context.getImageData(0, 0, 1, 1).data;
		return [red, green, blue, alpha / 255];
	} catch {
		pixel = null;
		return null;
	}
}

/** A color as it shows when laid over a surface. */
function over(color: Rgba, surface: Rgba): Rgba {
	const mix = (index: number): number => color[index] * color[3] + surface[index] * (1 - color[3]);
	return [mix(0), mix(1), mix(2), 1];
}

/** The WCAG contrast ratio of two opaque colors. */
function contrast(one: Rgba, other: Rgba): number {
	const luminance = (color: Rgba): number => {
		const [red, green, blue] = color.slice(0, 3).map((channel) => {
			const share = channel / 255;
			return share <= 0.04045 ? share / 12.92 : ((share + 0.055) / 1.055) ** 2.4;
		});
		return 0.2126 * red + 0.7152 * green + 0.0722 * blue;
	};
	const [high, low] = [luminance(one), luminance(other)].sort((a, b) => b - a);
	return (high + 0.05) / (low + 0.05);
}

/** A small block of a color, set before the text it belongs to. */
function swatch(color: string): HTMLElement {
	const key = el("span", "key block inline");
	key.style.setProperty("--key-color", color);
	return key;
}

/**
 * Colors a value the way the saved threshold it meets asks: its text, or what
 * is behind it. The value stays readable: on a saved background the text turns
 * black or white, and a text color that is too faint on this surface, or that
 * cannot be measured, becomes a block of that color before the value. minimum
 * is the contrast the text needs.
 */
function applyPaint(paint: Paint | null, text: HTMLElement, surface: HTMLElement, minimum = 4.5): boolean {
	const color = paint ? savedColor(paint.color) : null;
	if (!paint || color === null) {
		return false;
	}
	const under = rgba(cssColor("--color-background-primary"));
	const measured = rgba(color);
	// What the eye gets: a translucent color lets the surface through.
	const shown = under && measured ? over(measured, under) : null;
	if (paint.on === "background" && shown) {
		surface.style.background = color;
		surface.style.color = contrast(shown, [0, 0, 0, 1]) >= contrast(shown, [255, 255, 255, 1]) ? "#000000" : "#ffffff";
	} else if (paint.on === "text" && shown && under && contrast(shown, under) >= minimum) {
		text.style.color = color;
	} else {
		text.prepend(swatch(color));
	}
	return true;
}

/**
 * The saved thresholds that the first rows of a section meet, in words, for a
 * line under its table or bars.
 */
function paintNote(section: Section, rows = section.rows.length): HTMLElement | null {
	const met = new Set<string>();
	section.paints.slice(0, rows).forEach((row) =>
		row.forEach((paint, position) => {
			if (paint && savedColor(paint.color) !== null) {
				met.add(`${section.columns[position].label} ${ruleText(paint, where.locale)}`);
			}
		}),
	);
	return met.size === 0 ? null : el("p", "panel-note", `Colored: ${[...met].join("; ")}.`);
}

function callout(kind: "warning" | "danger", label: string, text: string): HTMLElement {
	const box = el("p", `callout ${kind}`);
	box.append(el("span", "callout-label", `${label}: `), text);
	box.setAttribute("role", kind === "danger" ? "alert" : "status");
	return box;
}

/** The line that says how many entries of the result the view could not read. The readout announces it; this copy is for the eye. */
function unreadLine(unread: Unread): HTMLElement {
	const note = el("p", "panel-note", unreadNote(unread));
	note.setAttribute("role", "note");
	return note;
}

/** What the readout reports of a result: the entries the view could not read, or nothing. */
function resultState(view: View): string {
	if (view.kind === "empty") {
		return view.unread ? emptyMessage(view) : "";
	}
	return (view.kind === "chart" || view.kind === "scalar" || view.kind === "list") && view.unread ? unreadNote(view.unread) : "";
}

function header(title: string, subtitle?: string, controls = false): HTMLElement {
	const block = el("header", "header");
	const heading = el("div", "header-text");
	heading.append(el("h1", "title", title));
	if (subtitle) {
		heading.append(el("p", "subtitle", subtitle));
	}
	block.append(heading);
	screenToggle = undefined;
	if (controls) {
		screenToggle = el("button", "control screen-toggle");
		screenToggle.type = "button";
		screenToggle.addEventListener("click", () => toggleFullscreen());
		syncScreenToggle();
		block.append(screenToggle);
	}
	return block;
}

/** The full screen control the host offers now, if any. */
function currentScreenControl(): ReturnType<typeof screenControl> {
	return screenControl(displayMode, app.getHostContext()?.availableDisplayModes, refused);
}

function syncScreenToggle(): void {
	if (!screenToggle) {
		return;
	}
	const control = currentScreenControl();
	screenToggle.hidden = control === null;
	screenToggle.textContent = control?.label ?? "";
}

/** Follows the mode the host reports, whether the view asked for it or the host changed it. */
function setDisplayMode(mode: DisplayMode | undefined): void {
	const next = mode ?? "inline";
	if (next === displayMode) {
		return;
	}
	displayMode = next;
	root.classList.toggle("fullscreen", displayMode === "fullscreen");
	syncScreenToggle();
	fitPlots?.();
}

function toggleFullscreen(): void {
	const control = currentScreenControl();
	if (control === null) {
		syncScreenToggle();
		return;
	}
	const asked = control.target;
	const answered = (answer: DisplayMode | null): void => {
		const { mode, refused: declined } = modeAnswered(asked, displayMode, answer);
		setDisplayMode(mode);
		if (declined) {
			// A host that will not change the mode gets no control that does nothing,
			// also after the context changes it sends on every resize.
			refused.add(asked);
			readout.textContent = asked === "fullscreen" ? "The host did not show the chart in full screen." : "The host kept the chart in full screen.";
		}
		syncScreenToggle();
	};
	app.requestDisplayMode({ mode: asked }).then(
		guarded(fault, (result: { mode: DisplayMode }) => answered(result.mode)),
		guarded(fault, () => answered(null)),
	);
}

function plotHeight(stacked: boolean): number {
	if (displayMode === "fullscreen") {
		return stacked ? PANEL_HEIGHT_STACKED_FULL : PANEL_HEIGHT_FULL;
	}
	return stacked ? PANEL_HEIGHT_STACKED : PANEL_HEIGHT;
}

function subtitleFor(panels: Panel[], context: string): string {
	const starts = panels.map((panel) => panel.times[0]);
	const ends = panels.map((panel) => panel.times[panel.times.length - 1] + (panel.stepSeconds ?? 0));
	const parts = [...(context === "" ? [] : [context]), formatWindow(Math.min(...starts), Math.max(...ends), where)];

	const steps = new Set(panels.map((panel) => panel.stepSeconds));
	const [step] = [...steps];
	if (steps.size === 1 && step !== null) {
		parts.push(`${formatStep(step)} buckets`);
	}
	const groupKeys = [...new Set(panels.flatMap((panel) => panel.groupKeys))];
	if (groupKeys.length > 0) {
		parts.push(`by ${groupKeys.join(", ")}`);
	}
	return parts.join(" · ");
}


function thresholdNote(panel: Panel): string | null {
	if (panel.thresholds.length === 0) {
		return null;
	}
	const lines = panel.thresholds.slice(0, THRESHOLD_NOTE_ROWS).map((threshold) => {
		const value = formatExact(threshold.value, panel.unit, where.locale);
		return threshold.label === "" ? value : `${threshold.label} at ${value}`;
	});
	const more = panel.thresholds.length - lines.length;
	return `${panel.thresholds.length === 1 ? "Threshold" : "Thresholds"}: ${lines.join("; ")}${more > 0 ? `; and ${formatNumber(more, where.locale)} more` : ""}.`;
}

interface Plot {
	chart: uPlot;
	/** Applies the legend's hidden set to this chart. */
	syncHidden(): void;
	/** Shows the zoomed range, or the whole one. */
	syncZoom(): void;
	setHeight(height: number): void;
	destroy(): void;
}

/** What a chart asks of the view it belongs to: every chart zooms together. */
interface ZoomControl {
	zoom(from: number, to: number): void;
	reset(): void;
}

/** A color at a share of its own opacity, so what is under it shows through. */
function fade(color: string, share: number): string {
	const paint = rgba(color);
	return paint ? `rgba(${paint[0]}, ${paint[1]}, ${paint[2]}, ${paint[3] * share})` : color;
}

/** The share of the fill's opacity at the middle stop of a gradient, as in the SigNoz UI (GRADIENT_MID_STOP_RATIO). */
const GRADIENT_MIDDLE = 0x40 / 0x70;

/**
 * The paint of a fill the model chose. A stacked band is painted down to the
 * axis over the band under it, so its colors are mixed with the surface and
 * opaque; a lone fill is translucent, as in the SigNoz UI.
 */
function paintFill(fill: PlotFill, color: string, surface: string): uPlot.Series.Fill | undefined {
	if (fill.kind === "none") {
		return undefined;
	}
	const at = (share: number): string => (fill.opaque ? tint(color, surface, fill.opacity * share) : fade(color, fill.opacity * share));
	if (fill.kind === "solid") {
		return at(1);
	}
	// From the top of the plot to its bottom, the stops of the SigNoz UI's gradient (generateGradientFill).
	return (self: uPlot) => {
		const gradient = self.ctx.createLinearGradient(0, self.bbox.top, 0, self.bbox.top + self.bbox.height);
		gradient.addColorStop(0, at(1));
		gradient.addColorStop(0.6, at(GRADIENT_MIDDLE));
		gradient.addColorStop(1, fill.opaque ? surface : fade(color, 0));
		return gradient;
	};
}

const LINE_PATHS: Record<LineStyle["interpolation"], () => uPlot.Series.PathBuilder | undefined> = {
	linear: () => uPlot.paths.linear?.(),
	spline: () => uPlot.paths.spline?.(),
	step_before: () => uPlot.paths.stepped?.({ align: -1 }),
	step_after: () => uPlot.paths.stepped?.({ align: 1 }),
};

/** A dashed series line: 8px dashes on every display. The SigNoz UI's are 10 canvas pixels, so they halve on a 2x display. */
const LINE_DASH = 8;
/** The dot on every value of a saved line that shows its points, as in the SigNoz UI. */
const POINT_SIZE = 5;

/** A color between a series color and the surface, for a fill that must not let the layer under it show. */
function tint(color: string, surface: string, share: number): string {
	const paint = rgba(color);
	const to = rgba(surface);
	if (!paint || !to) {
		return color;
	}
	// A translucent saved color is first what it shows as on the surface.
	const from = over(paint, to);
	return `rgb(${[0, 1, 2].map((index) => Math.round(from[index] * share + to[index] * (1 - share))).join(", ")})`;
}

/** The width the value axes of one view share, so its charts' time axes line up. */
interface SharedAxis {
	width: number;
	charts: Set<uPlot>;
}

/**
 * Draws one chart into host, or returns null when this client gives it no
 * canvas to draw on (getContext returns null or throws), uPlot cannot be set
 * up, or its first paint fails. Then nothing of the chart is left in host or
 * after it.
 */
function drawPanel(panel: Panel, host: HTMLElement, initialHeight: number, palette: Map<string, string>, shared: SharedAxis, zooming: ZoomControl): Plot | null {
	let height = initialHeight;
	const tooltip = el("div", "tooltip");
	tooltip.hidden = true;
	host.append(tooltip);

	const text = cssColor("--color-text-secondary");
	const grid = cssColor("--chart-grid");
	const surface = cssColor("--color-background-primary");
	const family = getComputedStyle(document.body).fontFamily;
	const font = `12px ${family}`;
	const stacked = panel.stack !== "none";
	const bars = panel.mark === "bars";
	// The model decides every height, break, path, and fill; this hands them to uPlot.
	let plan = plotPanel(panel, hidden);
	const order = plan.series.map((series) => series.index);
	const colors = order.map((index) => paintable(palette.get(panel.series[index].key) ?? "var(--series-rest)"));
	const limits = panel.thresholds.map((threshold) => ({ value: threshold.value, color: savedColor(threshold.color) ?? paintable(THRESHOLD_COLOR), ...labelLetters(threshold.label, THRESHOLD_LABEL_LETTERS) }));
	// Where uPlot drew each bar, by series position then x index, in canvas pixels.
	const barRects = order.map(() => new Map<number, { left: number; top: number; width: number; height: number }>());
	const step = panel.stepSeconds ?? (panel.times.length > 1 ? panel.times[1] - panel.times[0] : 60);
	const bucketTimes = new Set(panel.times);
	/** The bucket the cursor is on, or null when it is on nothing the zoom shows. */
	const bucketAt = (target: uPlot): number | null => {
		const x = target.cursor.idx;
		if (x === null || x === undefined || target.cursor.left === undefined || target.cursor.left < 0) {
			return null;
		}
		return cursorBucket(panel, plan, x, target.posToVal(target.cursor.left, "x"), zoom);
	};
	const axisValue = (tick: number): string => (panel.stack === "percent" ? `${tick}%` : formatValue(tick, panel.unit, where.locale));
	// Non-negative data starts at zero so a small wobble does not read as a cliff.
	const fit: uPlot.Range.Config = { min: { pad: 0.1, soft: 0, mode: 1 }, max: { pad: 0.1, soft: 0, mode: 1 } };
	const lines: uPlot.Axis.Grid & uPlot.Axis.Border = { show: true, stroke: grid, width: GRID_WIDTH };
	// The value axis is as wide as the widest label of any chart in the view, so
	// their plots line up: never narrower than 64px, and never more than two
	// fifths of the chart, which keeps a plot to draw in.
	const axisRoom = 17;
	const axisCap = (self: uPlot): number => Math.max(64, Math.floor(self.width * 0.4));
	// Each label is measured: digits differ in width, so the longest text is not always the widest.
	const widest = (self: uPlot, labels: string[]): number => {
		self.ctx.font = `${12 * uPlot.pxRatio}px ${family}`;
		return Math.ceil(Math.max(0, ...labels.map((label) => self.ctx.measureText(label).width)) / uPlot.pxRatio);
	};
	const valueAxisSize: uPlot.Axis.Size = (self, values, axisIndex, cycle) => {
		const axis = self.axes[axisIndex] as uPlot.Axis & { _size?: number };
		if (cycle > 2 && axis._size !== undefined) {
			// uPlot lays the axes out again after a size change; this stops it going round.
			return axis._size;
		}
		const needed = Math.min(axisCap(self), Math.max(64, widest(self, values ?? []) + axisRoom));
		if (needed > shared.width) {
			shared.width = needed;
			// The other charts lay out again at the new width. It only grows, so this ends.
			queueMicrotask(() => {
				for (const other of shared.charts) {
					if (other !== self) {
						other.setSize({ width: other.width, height: other.height });
					}
				}
			});
		}
		return Math.min(axisCap(self), shared.width);
	};
	// A unit with no short form is written out after every number. When that
	// would not fit, the axis shows the numbers alone and a line under the plot names the unit.
	const droppable = panel.stack !== "percent" && isWrittenOut(panel.unit);
	const unitNote = el("p", "panel-note", `Values are in ${unitLabel(panel.unit)}.`);
	unitNote.hidden = true;
	host.after(unitNote);
	const valueAxisLabels = (self: uPlot, ticks: number[]): string[] => {
		const labels = ticks.map(axisValue);
		const fits = !droppable || widest(self, labels) + axisRoom <= axisCap(self);
		unitNote.hidden = fits;
		return fits ? labels : ticks.map((tick) => formatNumber(tick, where.locale));
	};

	const options: uPlot.Options = {
		width: Math.max(host.clientWidth, 200),
		height,
		legend: { show: false },
		cursor: {
			y: false,
			// A drag selects a time range, which the view zooms every chart to; double-click is the view's reset.
			drag: { x: true, y: false, setScale: false, dist: ZOOM_MIN_DRAG },
			bind: { dblclick: () => null },
			points: { show: !bars, size: 8, width: 2, stroke: surface, fill: (_u, index) => colors[index - 1] },
		},
		tzDate: where.timeZone ? (timestamp) => uPlot.tzDate(new Date(timestamp * 1000), where.timeZone as string) : undefined,
		scales: {
			// From the buckets shown, never uPlot's own min and max: it widens a lone time by years.
			x: { time: true, range: (_u, min, max) => (panel.times.length === 0 ? [min, max] : timeAxisRange(panel, zoom, step, bars)) },
			y:
				panel.stack === "percent"
					? { range: [0, 100] }
					: limits.length === 0
						? { range: fit }
						: // The axis reaches every threshold, so no line falls off the chart.
							{
								range: (_u, low, high) => {
									const values = [...limits.map((limit) => limit.value), ...(low === null || high === null ? [] : [low, high])];
									return uPlot.rangeNum(Math.min(...values), Math.max(...values), fit);
								},
							},
		},
		axes: [
			{
				stroke: text,
				font,
				space: 64,
				grid: lines,
				border: lines,
				ticks: { stroke: grid, width: TICK_WIDTH },
				// A zoom can ask for ticks finer than a bucket; only bucket times have a value to point at.
				filter: (_u, splits, _axis, _space, spacing) => (spacing >= step ? splits : splits.map((split) => (bucketTimes.has(split) ? split : null))),
				// A tick the filter dropped arrives as null; a kept one is written to the bucket's precision.
				values: (_u, ticks, _axis, _space, spacing) => ticks.map((tick) => (tick === null ? "" : formatTick(tick, Math.max(spacing, step), where))),
			},
			{
				stroke: text,
				font,
				size: valueAxisSize,
				grid: lines,
				border: lines,
				ticks: { stroke: grid, width: TICK_WIDTH },
				values: valueAxisLabels,
			},
		],
		series: [
			{},
			...plan.series.map((drawn, position): uPlot.Series => {
				const series = panel.series[drawn.index];
				const show = !hidden.has(series.key);
				if (drawn.path === "bars") {
					const each = (_u: uPlot, _series: number, x: number, left: number, top: number, width: number, height: number): void => {
						barRects[position].set(x, { left, top, width, height });
					};
					// A stack paints each band over the taller one behind it, which a translucent
					// saved color would let through: the fill is what the color shows as on the surface.
					const fill = paintFill(drawn.fill, colors[position], surface) as string;
					// The surface-colored outline is the gap between neighboring bars and bands.
					// The colors go in per bar: given one color for the series, uPlot fills a bar
					// too narrow for its outline with the outline's color, and the bars vanish.
					const whole = (color: string): uPlot.Series.BarsPathBuilderFacet => ({ unit: 3, values: () => plan.times.map(() => color) });
					return { label: series.label, stroke: surface, width: 1, fill, show, paths: uPlot.paths.bars?.({ size: [0.85, 96], align: 0, each, disp: { fill: whole(fill), stroke: whole(surface) } }), points: { show: false } };
				}
				return {
					label: series.label,
					stroke: colors[position],
					width: 2,
					dash: drawn.dashed ? [LINE_DASH * uPlot.pxRatio, LINE_DASH * uPlot.pxRatio] : undefined,
					paths: LINE_PATHS[drawn.path](),
					fill: paintFill(drawn.fill, colors[position], surface),
					show,
					points: drawn.points
						? { show: true, size: POINT_SIZE, fill: colors[position] }
						: {
								show: false,
								size: 6,
								fill: colors[position],
								filter: () => {
									const { isolated } = plan.series[position];
									return isolated.length > 0 ? isolated : null;
								},
							},
				};
			}),
		],
		hooks: {
			setCursor: [(chart) => showTooltip(chart)],
			setSelect: [
				(chart) => {
					const { left, width } = chart.select;
					chart.setSelect({ left: 0, top: 0, width: 0, height: 0 }, false);
					if (width >= ZOOM_MIN_DRAG) {
						zooming.zoom(chart.posToVal(left, "x"), chart.posToVal(left + width, "x"));
					}
				},
			],
			// After the series, so the marks sit on top of them.
			draw: [
				(chart) => {
					markPartial(chart);
					drawThresholds(chart);
				},
			],
		},
	};

	const data = (): uPlot.AlignedData => [plan.times, ...plan.series.map((series) => series.values)] as uPlot.AlignedData;
	// uPlot first draws in a microtask, past any catch here. batch() draws the
	// first frame now instead, so a missing context or a failing paint is caught.
	let made: uPlot | undefined;
	let started = false;
	try {
		new uPlot(options, data(), (self, start) => {
			made = self;
			if (!self.ctx) {
				return;
			}
			host.append(self.root);
			self.batch(() => {
				start();
				if (zoom) {
					showRange(self);
				}
			});
			started = true;
		});
	} catch {
		started = false;
	}
	if (!made || !started) {
		try {
			made?.destroy();
		} catch {
			made?.root.remove();
		}
		tooltip.remove();
		unitNote.remove();
		return null;
	}
	const chart: uPlot = made;
	shared.charts.add(chart);

	// A partial bucket does not compare with a full one, and the line into it
	// looks like a turn. Each of its points gets a dot in a dashed ring, and a bar
	// a dashed outline.
	function markPartial(target: uPlot): void {
		if (!panel.partial.some(Boolean)) {
			return;
		}
		const ratio = uPlot.pxRatio;
		const { ctx } = target;
		const { left, top, width, height } = target.bbox;
		const gap = PARTIAL_GAP * ratio;
		// The first and last buckets sit on the plot's edges, so the marks get room past them.
		const room = (PARTIAL_DOT_RADIUS + PARTIAL_WIDTH) * ratio + gap;
		ctx.save();
		ctx.beginPath();
		ctx.rect(left - room, top - room, width + 2 * room, height + 2 * room);
		ctx.clip();
		ctx.lineWidth = PARTIAL_WIDTH * ratio;
		const dash = PARTIAL_DASH.map((segment) => segment * ratio);
		const shownFrom = target.scales.x.min ?? -Infinity;
		const shownTo = target.scales.x.max ?? Infinity;
		panel.partial.forEach((flag, bucket) => {
			// A bucket outside a zoom is off the plot; its mark would sit in the margin.
			if (!flag || panel.times[bucket] < shownFrom || panel.times[bucket] > shownTo) {
				return;
			}
			if (bars) {
				// One outline a bucket, around the tallest bar there: stacked bands share a
				// column. It takes a lone series' color, and the axis color around a stack.
				const drawn = order
					.map((index, position) => ({
						rect: barRects[position].get(plan.at[bucket]),
						color: colors[position],
						shown: !hidden.has(panel.series[index].key) && target.data[position + 1][plan.at[bucket]] != null,
						partial: panel.series[index].partial[bucket],
					}))
					.filter((bar) => bar.shown && bar.rect !== undefined);
				if (!drawn.some((bar) => bar.partial)) {
					return;
				}
				const tallest = drawn.reduce<(typeof drawn)[number] | null>((best, bar) => (best === null || (bar.rect?.top ?? 0) < (best.rect?.top ?? 0) ? bar : best), null);
				if (tallest?.rect) {
					ctx.strokeStyle = drawn.length === 1 ? tallest.color : text;
					ctx.setLineDash(dash);
					ctx.strokeRect(tallest.rect.left - gap, tallest.rect.top - gap, tallest.rect.width + 2 * gap, tallest.rect.height + 2 * gap);
				}
				return;
			}
			const x = target.valToPos(panel.times[bucket], "x", true);
			order.forEach((index, position) => {
				// The height uPlot drew: in a stack, the top of the series' band.
				const value = target.data[position + 1][plan.at[bucket]];
				if (hidden.has(panel.series[index].key) || value == null || !panel.series[index].partial[bucket]) {
					return;
				}
				const y = target.valToPos(value, "y", true);
				ctx.fillStyle = colors[position];
				ctx.strokeStyle = colors[position];
				ctx.setLineDash([]);
				ctx.beginPath();
				ctx.arc(x, y, PARTIAL_DOT_RADIUS * ratio, 0, 2 * Math.PI);
				ctx.fill();
				ctx.setLineDash(dash);
				ctx.beginPath();
				ctx.arc(x, y, PARTIAL_DOT_RADIUS * ratio + gap, 0, 2 * Math.PI);
				ctx.stroke();
			});
		});
		ctx.restore();
	}

	// A dashed line across the plot at each saved threshold, with its label at the
	// right end. A label is cut to the plot's width, and one with no room clear of
	// the other lines and labels is left to the note under the chart.
	function drawThresholds(target: uPlot): void {
		if (limits.length === 0) {
			return;
		}
		const ratio = uPlot.pxRatio;
		const { ctx } = target;
		const { left, top, width, height } = target.bbox;
		ctx.save();
		ctx.lineWidth = THRESHOLD_WIDTH * ratio;
		// Nothing left of the plot, where the value axis is. A line on the plot's top or bottom edge keeps its full weight.
		ctx.beginPath();
		ctx.rect(left, top - ctx.lineWidth, width, height + 2 * ctx.lineWidth);
		ctx.clip();
		ctx.setLineDash(THRESHOLD_DASH.map((segment) => segment * ratio));
		ctx.font = `${11 * ratio}px ${family}`;
		ctx.textAlign = "right";
		ctx.textBaseline = "alphabetic";
		const room = width - 12 * ratio;
		const fitted = (letters: string[], cut: boolean): string => {
			if (!cut && ctx.measureText(letters.join("")).width <= room) {
				return letters.join("");
			}
			// The longest start of the label that fits with an ellipsis after it.
			let fits = 0;
			let most = letters.length;
			while (fits < most) {
				const middle = Math.ceil((fits + most) / 2);
				if (ctx.measureText(`${letters.slice(0, middle).join("")}…`).width <= room) {
					fits = middle;
				} else {
					most = middle - 1;
				}
			}
			return fits === 0 ? "" : `${letters.slice(0, fits).join("")}…`;
		};
		const heights = limits.map((limit) => Math.round(target.valToPos(limit.value, "y", true)));
		limits.forEach((limit, index) => {
			ctx.strokeStyle = limit.color;
			ctx.beginPath();
			ctx.moveTo(left, heights[index]);
			ctx.lineTo(left + width, heights[index]);
			ctx.stroke();
		});
		// The text of a label reaches this far above and under its baseline.
		const rise = 10 * ratio;
		const drop = 3 * ratio;
		// Lines are looked up by their pixel row, so thousands of thresholds draw as fast as ten.
		const rows = new Set(heights);
		const taken: number[] = [];
		limits.forEach((limit, index) => {
			if (limit.letters.length === 0) {
				return;
			}
			const clear = (baseline: number): boolean => {
				if (baseline - rise < top || baseline + drop > top + height || taken.some((other) => Math.abs(other - baseline) < rise + drop)) {
					return false;
				}
				// No line through the text. A label's own line is outside this span on either side.
				for (let row = Math.floor(baseline - rise - ratio) + 1; row < baseline + drop + ratio; row += 1) {
					if (rows.has(row)) {
						return false;
					}
				}
				return true;
			};
			// Above its line, or else under it.
			const baseline = [heights[index] - 5 * ratio, heights[index] + 14 * ratio].find(clear);
			const label = baseline === undefined ? "" : fitted(limit.letters, limit.cut);
			if (baseline !== undefined && label !== "") {
				ctx.fillStyle = limit.color;
				ctx.fillText(label, left + width - 6 * ratio, baseline);
				taken.push(baseline);
			}
		});
		ctx.restore();
	}

	function showTooltip(target: uPlot): void {
		const index = bucketAt(target);
		if (index === null) {
			tooltip.hidden = true;
			return;
		}
		// The values SigNoz returned, never the stacked heights.
		const rows = order
			.map((seriesIndex, position) => ({ series: panel.series[seriesIndex], color: colors[position], value: panel.series[seriesIndex].values[index] }))
			.filter((row) => !hidden.has(row.series.key) && row.value !== null)
			.sort((a, b) => (b.value as number) - (a.value as number));

		tooltip.replaceChildren();
		const time = formatTimestamp(panel.times[index], panel.stepSeconds, where);
		const partial = panel.series.some((series) => !hidden.has(series.key) && series.partial[index]);
		tooltip.append(el("div", "tooltip-time", partial ? `${time} (partial bucket)` : time));
		if (rows.length === 0) {
			tooltip.append(el("div", "tooltip-more", "No data in this bucket"));
		}
		for (const row of rows.slice(0, TOOLTIP_ROWS)) {
			const line = el("div", "tooltip-row");
			const key = el("span", panel.mark !== "line" ? "key block" : panel.line?.dashed ? "key dashed" : "key");
			key.style.setProperty("--key-color", row.color);
			line.append(key, el("span", "tooltip-value", formatValue(row.value, panel.unit, where.locale, panel.decimals)), el("span", "tooltip-label", row.series.label));
			tooltip.append(line);
		}
		if (rows.length > TOOLTIP_ROWS) {
			tooltip.append(el("div", "tooltip-more", `and ${rows.length - TOOLTIP_ROWS} more`));
		}
		if (stacked && rows.length > 1) {
			const total = rows.reduce((sum, row) => sum + (row.value as number), 0);
			const line = el("div", "tooltip-row total");
			line.append(el("span"), el("span", "tooltip-value", formatValue(total, panel.unit, where.locale, panel.decimals)), el("span", "tooltip-label", "Total"));
			tooltip.append(line);
		}
		tooltip.hidden = false;

		// Beside the crosshair, on whichever side has room.
		const plotLeft = target.over.offsetLeft;
		const pointer = plotLeft + (target.cursor.left ?? 0);
		const width = tooltip.offsetWidth;
		const left = pointer + 12 + width <= host.clientWidth ? pointer + 12 : Math.max(pointer - 12 - width, 0);
		tooltip.style.transform = `translate(${left}px, ${target.over.offsetTop + 8}px)`;
	}

	// Left and right arrows walk the buckets, so the readout does not need a pointer.
	function onKey(event: KeyboardEvent): void {
		if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") {
			return;
		}
		event.preventDefault();
		// Only the buckets a zoom shows.
		const next = nextBucket(panel, zoom, bucketAt(chart), event.key === "ArrowRight" ? 1 : -1);
		if (next === null) {
			readout.textContent = emptyNote(panel, zoom) ?? "";
			return;
		}
		chart.setCursor({ left: chart.valToPos(panel.times[next], "x"), top: chart.over.clientHeight / 2 });
		announceTooltip(tooltip);
	}
	function onBlur(): void {
		chart.setCursor({ left: -10, top: -10 });
		readout.textContent = "";
	}
	function onDoubleClick(): void {
		zooming.reset();
	}
	host.addEventListener("keydown", onKey);
	host.addEventListener("blur", onBlur);
	chart.over.addEventListener("dblclick", onDoubleClick);

	/** The zoomed range, or the whole one. A bar chart's range adds half a bucket at each end itself. */
	function showRange(target: uPlot): void {
		if (panel.times.length === 0) {
			return;
		}
		const [from, to] = zoom ? [zoom.from, zoom.to] : [panel.times[0], panel.times[panel.times.length - 1]];
		target.setScale("x", { min: from, max: to });
	}

	const resize = new ResizeObserver(() => {
		const width = Math.max(host.clientWidth, 200);
		if (width !== chart.width) {
			chart.setSize({ width, height });
		}
	});
	resize.observe(host);

	return {
		chart,
		syncHidden() {
			plan = plotPanel(panel, hidden);
			if (stacked) {
				// The bands above a hidden series come down by its height. New data resets
				// uPlot's range to the whole one, so a zoom is put back.
				chart.setData(data(), zoom === null);
				if (zoom) {
					showRange(chart);
				}
			}
			order.forEach((index, position) => chart.setSeries(position + 1, { show: !hidden.has(panel.series[index].key) }));
		},
		syncZoom: () => showRange(chart),
		setHeight(next) {
			height = next;
			chart.setSize({ width: chart.width, height });
		},
		destroy() {
			resize.disconnect();
			host.removeEventListener("keydown", onKey);
			host.removeEventListener("blur", onBlur);
			chart.over.removeEventListener("dblclick", onDoubleClick);
			shared.charts.delete(chart);
			chart.destroy();
		},
	};
}

/** The legend of the drawn charts: a series only a chart that could not be drawn has is not in it. */
function legend(view: Extract<View, { kind: "chart" }>, drawn: Panel[], plots: Plot[], palette: Map<string, string>): HTMLElement | null {
	const labels = new Map<string, string>();
	for (const panel of drawn) {
		for (const series of panel.series) {
			if (!labels.has(series.key)) {
				labels.set(series.key, series.label);
			}
		}
	}
	// One series has one color, and the title already names it.
	if (labels.size < 2) {
		return null;
	}
	const list = el("ul", "legend");
	list.setAttribute("aria-label", "Series. Select one to hide or show it.");
	for (const key of view.colorOrder.filter((entry) => labels.has(entry))) {
		const item = el("li");
		const button = el("button", "legend-item");
		button.type = "button";
		button.setAttribute("aria-pressed", String(!hidden.has(key)));
		const lines = drawn.every((panel) => panel.mark === "line");
		const swatch = el("span", !lines ? "key block" : drawn.every((panel) => panel.line?.dashed) ? "key dashed" : "key");
		swatch.style.setProperty("--key-color", palette.get(key) ?? "var(--series-rest)");
		button.append(swatch, el("span", "legend-label", labels.get(key) ?? key));
		button.addEventListener("click", () => {
			if (hidden.has(key)) {
				hidden.delete(key);
			} else {
				hidden.add(key);
			}
			button.setAttribute("aria-pressed", String(!hidden.has(key)));
			for (const plot of plots) {
				plot.syncHidden();
			}
		});
		item.append(button);
		list.append(item);
	}
	return list;
}

function dataTable(panel: Panel, showTitle: boolean): HTMLElement {
	const scroll = el("div", "table-scroll");
	const table = el("table");
	const columns = panel.series.slice(0, TABLE_COLUMNS);
	const omitted = panel.series.length - columns.length;
	const captions = [showTitle ? panel.title : "", omitted > 0 ? `Showing ${columns.length} of ${panel.series.length} series.` : ""].filter(Boolean);
	if (captions.length > 0) {
		table.append(el("caption", undefined, captions.join(" ")));
	}

	const head = el("tr");
	head.append(el("th", undefined, "Time"));
	for (const series of columns) {
		const cell = el("th", undefined, series.label);
		cell.scope = "col";
		head.append(cell);
	}
	const thead = el("thead");
	thead.append(head);

	const tbody = el("tbody");
	panel.times.forEach((time, index) => {
		const row = el("tr");
		const label = el("th", undefined, formatTimestamp(time, panel.stepSeconds, where));
		label.scope = "row";
		row.append(label);
		for (const series of columns) {
			row.append(el("td", undefined, formatValue(series.values[index], panel.unit, where.locale, panel.decimals)));
		}
		tbody.append(row);
	});
	table.append(thead, tbody);
	scroll.append(table);
	return scroll;
}

interface Extra {
	label: string;
	build: () => Node[];
}

/**
 * What a reader can open under a chart, as toggles on one row. Each opens its
 * own section under the row, and the two can be open together.
 */
function extras(entries: (Extra | null)[]): HTMLElement | null {
	const shown = entries.filter((entry): entry is Extra => entry !== null);
	if (shown.length === 0) {
		return null;
	}
	const block = el("div", "extras");
	const row = el("div", "extras-row");
	block.append(row);
	shown.forEach((entry, index) => {
		const toggle = el("button", "extra-toggle", entry.label);
		toggle.type = "button";
		const section = el("div", "extra-section");
		section.id = `extra-${index}`;
		section.hidden = true;
		toggle.setAttribute("aria-controls", section.id);
		const show = (open: boolean): void => {
			// Built on first open: a wide table costs nothing while it stays closed.
			if (open && section.childElementCount === 0) {
				section.append(...entry.build());
			}
			section.hidden = !open;
			toggle.setAttribute("aria-expanded", String(open));
		};
		show(opened.has(entry.label));
		toggle.addEventListener("click", () => {
			const open = !opened.has(entry.label);
			if (open) {
				opened.add(entry.label);
			} else {
				opened.delete(entry.label);
			}
			show(open);
		});
		row.append(toggle);
		block.append(section);
	});
	return block;
}

function queryExtra(details: string[], notes: string[]): Extra | null {
	const lines = [...details, ...notes];
	return lines.length === 0 ? null : { label: "Query", build: () => [el("pre", "query", lines.join("\n\n"))] };
}


/** Every row of a scalar result, with plain numbers shown in full. */
function scalarTable(section: Section, showTitle: boolean): HTMLElement {
	const scroll = el("div", "table-scroll");
	const table = el("table", "scalar");
	const cut = section.totalRows > section.rows.length ? `Showing the first ${section.rows.length} of ${section.totalRows} rows.` : "";
	const captions = [showTitle ? section.title : "", cut].filter(Boolean);
	if (captions.length > 0) {
		table.append(el("caption", undefined, captions.join(" ")));
	}

	const head = el("tr");
	for (const column of section.columns) {
		const cell = el("th", column.role === "group" ? "text" : undefined, column.label);
		cell.scope = "col";
		head.append(cell);
	}
	const thead = el("thead");
	thead.append(head);

	const tbody = el("tbody");
	const rowHeader = section.columns.findIndex((column) => column.role === "group");
	section.rows.forEach((cells, at) => {
		const row = el("tr");
		cells.forEach((cell, position) => {
			const column = section.columns[position];
			if (column.role === "group") {
				const name = el(position === rowHeader ? "th" : "td", "text", String(cell));
				if (position === rowHeader) {
					(name as HTMLTableCellElement).scope = "row";
				}
				row.append(name);
			} else {
				const value = el("td", undefined, formatTableValue(cell as number | null, column.unit, where.locale, column.decimals));
				const slice = savedColor(section.colors[at][position]);
				if (slice !== null) {
					value.prepend(swatch(slice));
				}
				const paint = section.paints[at][position];
				if (applyPaint(paint, value, value)) {
					// For a pointer, and for a reader who gets the cell without its color.
					const rule = verdictText(paint as Paint, where.locale);
					value.title = rule;
					value.append(el("span", "unseen", `, ${rule}`));
				}
				row.append(value);
			}
		});
		tbody.append(row);
	});
	table.append(thead, tbody);
	scroll.append(table);
	const block = el("div");
	block.append(scroll);
	// In words too: a color alone tells a reader nothing they can look up.
	const note = paintNote(section);
	if (note) {
		block.append(note);
	}
	return block;
}

/** The headline numbers of a one-row result. heading is the title already on screen above them. */
function stats(section: Section, heading: string): HTMLElement {
	const values = section.columns.map((column, position) => ({ column, value: section.rows[0][position] as number | null, paint: section.paints[0][position], color: section.colors[0][position] }));
	const list = el("div", values.length === 1 ? "stats hero" : "stats");
	for (const { column, value, paint, color } of values) {
		const item = el("div", "stat");
		const slice = savedColor(color);
		if (values.length > 1 || column.label !== heading || slice !== null) {
			const label = el("div", "stat-label", column.label);
			if (slice !== null) {
				label.prepend(swatch(slice));
			}
			item.append(label);
		}
		const short = formatValue(value, column.unit, where.locale, column.decimals);
		const number = el("div", "stat-value", short);
		item.append(number);
		// The short form rounds; the full number sits under it for whoever needs it.
		const full = value !== null && isPlainUnit(column.unit) ? formatFull(value, where.locale) : short;
		if (full !== short) {
			item.append(el("div", "stat-exact", full));
		}
		if (applyPaint(paint, number, item, 3)) {
			item.classList.toggle("filled", (paint as Paint).on === "background");
			item.append(el("div", "stat-rule", verdictText(paint as Paint, where.locale)));
		}
		list.append(item);
	}
	return list;
}

/**
 * One bar per row on a shared zero baseline, in the order SigNoz returned the
 * rows. The bars share one color: they compare one measure, and the row label
 * names each one.
 */
function bars(section: Section): { node: HTMLElement; destroy(): void } {
	const valueAt = section.columns.findIndex((column) => column.role === "value");
	const column = section.columns[valueAt];
	const groups = section.columns.map((entry, position) => ({ entry, position })).filter(({ entry }) => entry.role === "group");
	const rows = section.rows.slice(0, BAR_ROWS).map((cells, at) => ({
		label: groups.map(({ position }) => String(cells[position])).join(", "),
		cells,
		value: cells[valueAt] as number | null,
		paint: section.paints[at][valueAt],
		color: section.colors[at][valueAt],
	}));
	const max = Math.max(0, ...rows.map((row) => row.value ?? 0));

	const host = el("div", "bars");
	host.tabIndex = 0;
	host.setAttribute("role", "img");
	const leading = rows
		.slice(0, 5)
		.map((row) => `${row.label} ${formatValue(row.value, column.unit, where.locale, column.decimals)}`)
		.join("; ");
	host.setAttribute(
		"aria-label",
		`Bar chart of ${section.title}, ${rows.length} rows. ${leading}. Use the up and down arrow keys to read each row. The data table below shows ${section.rows.length} rows.`,
	);

	const tooltip = el("div", "tooltip");
	tooltip.hidden = true;
	const nodes = rows.map((row) => {
		const node = el("div", "bar-row");
		const track = el("span", "bar-track");
		const bar = el("span", "bar");
		bar.style.setProperty("--share", String(max > 0 && row.value !== null ? row.value / max : 0));
		const own = savedColor(row.color);
		if (own !== null) {
			bar.style.background = own;
		}
		const value = el("span", "bar-value", formatValue(row.value, column.unit, where.locale, column.decimals));
		// A threshold a row meets recolors its bar or its value, as it does in a SigNoz top list.
		applyPaint(row.paint, value, bar);
		track.append(bar, value);
		node.append(el("span", "bar-label", row.label), track);
		host.append(node);
		return node;
	});
	host.append(tooltip);

	let active = -1;
	function show(index: number): void {
		nodes[active]?.classList.remove("active");
		active = index;
		const row = rows[index];
		if (!row) {
			tooltip.hidden = true;
			return;
		}
		nodes[index].classList.add("active");
		tooltip.replaceChildren();
		for (const { entry, position } of groups) {
			const line = el("div", "tooltip-pair");
			line.append(el("span", "tooltip-label", entry.label), el("span", undefined, String(row.cells[position])));
			tooltip.append(line);
		}
		const full = row.value !== null && isPlainUnit(column.unit) ? formatFull(row.value, where.locale) : formatValue(row.value, column.unit, where.locale, column.decimals);
		const line = el("div", "tooltip-pair");
		line.append(el("span", "tooltip-label", column.label), el("span", "tooltip-value", full));
		tooltip.append(line);
		if (row.paint && savedColor(row.paint.color) !== null) {
			tooltip.append(el("div", "tooltip-more", verdictText(row.paint, where.locale)));
		}
		tooltip.hidden = false;
		// Under the row, at the baseline the bars grow from.
		const track = nodes[index].lastElementChild as HTMLElement;
		const left = Math.min(track.offsetLeft, Math.max(host.clientWidth - tooltip.offsetWidth, 0));
		tooltip.style.transform = `translate(${left}px, ${nodes[index].offsetTop + nodes[index].offsetHeight + 4}px)`;
	}

	nodes.forEach((node, index) => node.addEventListener("pointerenter", () => show(index)));
	const hide = (): void => {
		show(-1);
		readout.textContent = "";
	};
	function onKey(event: KeyboardEvent): void {
		if (event.key !== "ArrowDown" && event.key !== "ArrowUp") {
			return;
		}
		event.preventDefault();
		const start = active < 0 ? (event.key === "ArrowDown" ? -1 : rows.length) : active;
		show(Math.min(Math.max(start + (event.key === "ArrowDown" ? 1 : -1), 0), rows.length - 1));
		announceTooltip(tooltip);
	}
	host.addEventListener("pointerleave", hide);
	host.addEventListener("blur", hide);
	host.addEventListener("keydown", onKey);

	return {
		node: host,
		destroy() {
			host.removeEventListener("pointerleave", hide);
			host.removeEventListener("blur", hide);
			host.removeEventListener("keydown", onKey);
		},
	};
}

/** A cell longer than this many characters is clamped to three lines, with a control to read all of it. */
const LIST_CLAMP = 160;

/**
 * A saved list panel: its rows as a table of the panel's columns, as the
 * SigNoz UI lists them. A long value is clamped to three lines with a control
 * that shows the whole value the result holds. Under 480 px each row reads as
 * a block of label and value.
 */
function renderList(view: Extract<View, { kind: "list" }>): void {
	const parts = view.context === "" ? [] : [view.context];
	if (view.window) {
		parts.push("last" in view.window ? `Last ${view.window.last}` : formatWindow(view.window.startMs / 1000, view.window.endMs / 1000, where));
	}
	root.append(header(view.title, parts.length > 0 ? parts.join(" · ") : undefined, true));
	for (const warning of view.warnings) {
		root.append(callout("warning", "SigNoz warning", warning));
	}
	if (view.unread) {
		root.append(unreadLine(view.unread));
	}
	root.append(el("p", "panel-note", listRowsNote(view)));
	const scroll = el("div", "list-scroll");
	const table = el("table", "list-table");
	table.append(el("caption", "sr-only", `${view.title}: ${listRowsNote(view)}`));
	const head = el("tr");
	for (const column of view.columns) {
		const cell = el("th", undefined, column === "timestamp" ? "Timestamp" : column);
		cell.scope = "col";
		head.append(cell);
	}
	const thead = el("thead");
	thead.append(head);
	const tbody = el("tbody");
	for (const row of view.rows) {
		const line = el("tr");
		row.forEach((cell, at) => {
			const text = listCellText(cell, where);
			const td = el("td");
			td.dataset.label = view.columns[at] === "timestamp" ? "Timestamp" : view.columns[at];
			const value = el("span", text.length > LIST_CLAMP ? "list-value clamped" : "list-value", text);
			td.append(value);
			if (text.length > LIST_CLAMP) {
				const more = el("button", "control list-more", "Show all");
				more.type = "button";
				more.setAttribute("aria-expanded", "false");
				more.addEventListener("click", () => {
					const open = value.classList.toggle("clamped") === false;
					more.textContent = open ? "Show less" : "Show all";
					more.setAttribute("aria-expanded", String(open));
				});
				td.append(more);
			}
			line.append(td);
		});
		tbody.append(line);
	}
	table.append(thead, tbody);
	scroll.append(table);
	root.append(scroll);
	const footer = extras([queryExtra(view.details, view.notes)]);
	if (footer) {
		root.append(footer);
	}
}

/** The donut's height inline and full screen; its width is the view's. */
const DONUT_HEIGHT = 280;
const DONUT_HEIGHT_FULL = 480;
const SVG = "http://www.w3.org/2000/svg";

function svg<K extends keyof SVGElementTagNameMap>(tag: K, attributes: Record<string, string | number>, text?: string): SVGElementTagNameMap[K] {
	const node = document.createElementNS(SVG, tag);
	for (const [name, value] of Object.entries(attributes)) {
		node.setAttribute(name, String(value));
	}
	if (text !== undefined) {
		node.textContent = text;
	}
	return node;
}

/**
 * A saved pie chart panel as the SigNoz UI draws it: a donut with the shown
 * total in its hole, a label outside each slice over 3%, and a legend whose
 * entries hide and show slices. The legend also gives each slice's value and
 * share in words, so neither color nor hover is needed to read it.
 */
function donutChart(section: Section): { node: HTMLElement; redraw(): void; destroy(): void } {
	const pie = section.pie as NonNullable<Section["pie"]>;
	const host = el("div", "donut");
	const figure = el("div", "donut-figure");
	const list = el("ul", "legend pie-legend");
	list.setAttribute("aria-label", "Slices, with each value and its share of the shown total. Select one to hide or show it.");
	host.append(figure, list);
	const value = (amount: number): string => formatValue(amount, pie.unit, where.locale, pie.decimals);
	const colorOf = (index: number | null, saved: string | null): string => savedColor(saved) ?? (index === null ? "var(--color-border-primary)" : index < SERIES_SLOTS ? `var(--series-${index + 1})` : "var(--series-rest)");
	let active: string | null = null;

	function draw(): void {
		const width = Math.max(host.clientWidth, 200);
		const height = displayMode === "fullscreen" ? DONUT_HEIGHT_FULL : DONUT_HEIGHT;
		const shape = donut(pie.slices, hidden, width, height);
		if (shape.empty === "no slices") {
			// Nothing to draw and no legend; the section's remark says why.
			figure.replaceChildren();
			list.replaceChildren();
			return;
		}
		const chart = svg("svg", { width, height, viewBox: `0 0 ${width} ${height}`, role: "img", class: "donut-svg" });
		const words = shape.arcs.slice(0, 6).map((arc) => `${arc.name} ${value(arc.value)}, ${shareText(arc.share, where.locale)}`);
		chart.setAttribute("aria-label", shape.empty === "all hidden" ? `Donut chart of ${section.title}: every slice is hidden.` : `Donut chart of ${section.title}, ${shape.arcs.length} ${shape.arcs.length === 1 ? "slice" : "slices"}, ${value(shape.total)} in all. ${words.join("; ")}.${shape.arcs.length > 6 ? " The legend lists the rest." : ""}`);
		const group = svg("g", { transform: `translate(${width / 2},${height / 2})` });
		for (const arc of shape.arcs) {
			const slice = svg("g", { class: active !== null && active !== arc.key ? "arc dimmed" : "arc", "data-key": arc.key });
			const path = svg("path", { d: arc.path });
			path.style.fill = colorOf(arc.index, arc.color);
			path.append(svg("title", {}, `${arc.name}: ${value(arc.value)}, ${shareText(arc.share, where.locale)}${arc.members.length > 0 ? `. ${arc.members.map((member) => member.label).join(", ")}` : ""}`));
			slice.append(path);
			if (arc.label) {
				const [x1, y1, x2, y2, x3, y3] = arc.label.line;
				slice.append(svg("polyline", { points: `${x1},${y1} ${x2},${y2} ${x3},${y3}`, class: "donut-leader" }));
				slice.append(svg("text", { x: arc.label.x, y: arc.label.y - 8, dy: ".33em", "text-anchor": arc.label.anchor, class: "donut-label" }, arc.label.text));
				slice.append(svg("text", { x: arc.label.x, y: arc.label.y + 8, dy: ".33em", "text-anchor": arc.label.anchor, class: "donut-label strong" }, value(arc.value)));
			}
			slice.addEventListener("mouseenter", () => focus(arc.key));
			slice.addEventListener("mouseleave", () => focus(null));
			group.append(slice);
		}
		if (shape.arcs.length > 0) {
			const total = value(shape.total);
			group.append(svg("text", { "text-anchor": "middle", "dominant-baseline": "central", class: "donut-total", "font-size": donutTotalSize(total, shape.radius, shape.inner).toFixed(1) }, total));
		}
		chart.append(group);
		figure.replaceChildren(chart);
		if (shape.empty === "all hidden") {
			figure.append(el("p", "message", "Every slice is hidden. Select one in the legend to show it."));
		}

		list.replaceChildren(
			...shape.legend.map(({ slice, share, hidden: off, folded }) => {
				const item = el("li");
				const button = el("button", "legend-item pie-item");
				button.type = "button";
				button.setAttribute("aria-pressed", String(!off));
				const swatch = el("span", "key block");
				swatch.style.setProperty("--key-color", folded ? colorOf(null, null) : colorOf(slice.index, slice.color));
				const facts = off ? "hidden" : `${value(slice.value)} · ${shareText(share ?? 0, where.locale)}${folded ? " · in Other" : ""}`;
				button.append(swatch, el("span", "legend-label", slice.label), el("span", "pie-facts", facts));
				button.addEventListener("click", () => {
					if (hidden.has(slice.label)) {
						hidden.delete(slice.label);
					} else {
						hidden.add(slice.label);
					}
					draw();
					const after = donut(pie.slices, hidden, width, height);
					readout.textContent = `${slice.label} ${hidden.has(slice.label) ? "hidden" : "shown"}. The shown slices total ${value(after.total)}.`;
					(list.querySelectorAll("button")[slice.index] as HTMLElement | undefined)?.focus();
				});
				const lead = folded ? "Other" : slice.label;
				button.addEventListener("mouseenter", () => focus(off ? null : lead));
				button.addEventListener("mouseleave", () => focus(null));
				button.addEventListener("focus", () => focus(off ? null : lead));
				button.addEventListener("blur", () => focus(null));
				item.append(button);
				return item;
			}),
		);
	}

	/** Dims every slice but one, as the SigNoz UI does on hover. */
	function focus(key: string | null): void {
		active = key;
		for (const node of figure.querySelectorAll<SVGGElement>(".arc")) {
			node.classList.toggle("dimmed", key !== null && node.getAttribute("data-key") !== key);
		}
	}

	let width = -1;
	const resize = new ResizeObserver(() => {
		if (host.clientWidth !== width) {
			width = host.clientWidth;
			draw();
		}
	});
	resize.observe(host);
	draw();
	return { node: host, redraw: draw, destroy: () => resize.disconnect() };
}

function renderScalar(view: Extract<View, { kind: "scalar" }>): () => void {
	const parts = view.context === "" ? [] : [view.context];
	if (view.window) {
		parts.push("last" in view.window ? `Last ${view.window.last}` : formatWindow(view.window.startMs / 1000, view.window.endMs / 1000, where));
	}
	root.append(header(view.title, parts.length > 0 ? parts.join(" · ") : undefined, true));
	for (const warning of view.warnings) {
		root.append(callout("warning", "SigNoz warning", warning));
	}
	if (view.unread) {
		root.append(unreadLine(view.unread));
	}

	const stacked = view.sections.length > 1;
	const charts: { destroy(): void }[] = [];
	// A donut's height follows the display mode, so entering or leaving full screen draws it again.
	const donuts: { redraw(): void }[] = [];
	for (const section of view.sections) {
		const block = el("section", "panel");
		if (stacked && section.title !== "") {
			block.append(el("h2", "panel-title", section.title));
		}
		switch (section.form) {
			case "stat":
				block.append(stats(section, stacked ? section.title : view.title));
				break;
			case "bars": {
				const chart = bars(section);
				charts.push(chart);
				block.append(chart.node);
				if (section.totalRows > BAR_ROWS) {
					block.append(el("p", "panel-note", `Showing the first ${BAR_ROWS} of ${section.totalRows} rows. The data table has ${section.totalRows > section.rows.length ? "more" : "the rest"}.`));
				}
				// In words too: a color alone tells a reader nothing they can look up.
				const met = paintNote(section, BAR_ROWS);
				if (met) {
					block.append(met);
				}
				break;
			}
			case "table":
				block.append(scalarTable(section, false));
				break;
			case "donut": {
				const chart = donutChart(section);
				charts.push(chart);
				donuts.push(chart);
				block.append(chart.node);
				break;
			}
		}
		for (const remark of section.remarks) {
			block.append(el("p", "panel-note", remark));
		}
		root.append(block);
	}
	if (view.omittedSections > 0) {
		root.append(el("p", "panel-note", `Showing ${MAX_PANELS} of ${MAX_PANELS + view.omittedSections} queries. The result holds the rest.`));
	}

	// Bars show the first rows only, and a number panel one value: the data table has the rest.
	const charted = [...view.sections.filter((section) => section.form === "bars"), ...view.tables];
	const footer = extras([
		charted.length > 0 ? { label: "Data table", build: () => charted.map((section) => scalarTable(section, charted.length > 1)) } : null,
		queryExtra(view.details, view.notes),
	]);
	if (footer) {
		root.append(footer);
	}

	fitPlots =
		donuts.length === 0
			? undefined
			: () => {
					for (const chart of donuts) {
						chart.redraw();
					}
				};
	return () => {
		fitPlots = undefined;
		for (const chart of charts) {
			chart.destroy();
		}
	};
}

function renderChart(view: Extract<View, { kind: "chart" }>): () => void {
	root.append(header(view.title, subtitleFor(view.panels, view.context), true));
	for (const warning of view.warnings) {
		root.append(callout("warning", "SigNoz warning", warning));
	}
	if (view.unread) {
		root.append(unreadLine(view.unread));
	}

	const stacked = view.panels.length > 1;
	const palette = seriesColors(view);
	const axis: SharedAxis = { width: 64, charts: new Set() };
	const plots: Plot[] = [];
	const hosts: HTMLElement[] = [];
	/** The panels of plots, in the same order. */
	const drawn: Panel[] = [];

	// While zoomed, a line says to what, with a control that shows the whole range again.
	const zoomBar = el("div", "zoom-bar");
	const zoomRange = el("span", "zoom-range");
	const zoomReset = el("button", "control zoom-reset", "Reset zoom");
	zoomReset.type = "button";
	zoomBar.append(zoomRange, zoomReset);
	root.append(zoomBar);
	// Each chart's name and notes say what it shows now, after a zoom or a legend change.
	const describers: (() => void)[] = [];
	const syncZoomBar = (): void => {
		// A redraw can lose every canvas while the zoom stays for the next one: no plot, no control.
		zoomBar.hidden = zoom === null || plots.length === 0;
		zoomRange.textContent = zoomBar.hidden || zoom === null ? "" : zoomText(view.panels, zoom, where).bar;
		for (const describe of describers) {
			describe();
		}
	};
	const zooming: ZoomControl = {
		zoom(from, to) {
			const next = zoomTo(view.panels, from, to);
			if (next === null) {
				return;
			}
			zoom = next;
			for (const plot of plots) {
				plot.syncZoom();
			}
			syncZoomBar();
			readout.textContent = zoomText(view.panels, zoom, where).announcement;
		},
		reset() {
			if (zoom === null) {
				return;
			}
			const hadFocus = document.activeElement === zoomReset;
			zoom = null;
			for (const plot of plots) {
				plot.syncZoom();
			}
			syncZoomBar();
			readout.textContent = "Zoom reset: every bucket is shown.";
			// The control is gone, so focus goes to the chart it zoomed.
			if (hadFocus) {
				hosts[0]?.focus();
			}
		},
	};
	zoomReset.addEventListener("click", () => zooming.reset());
	for (const panel of view.panels) {
		const section = el("section", "panel");
		if (stacked) {
			section.append(el("h2", "panel-title", panel.title));
		}
		const limits = thresholdNote(panel);
		const host = el("div", "plot");
		host.tabIndex = 0;
		host.setAttribute("role", "img");
		section.append(host);
		root.append(section);
		const plot = drawPanel(panel, host, plotHeight(stacked), palette.colors, axis, zooming);
		if (plot) {
			hosts.push(host);
			plots.push(plot);
			drawn.push(panel);
		} else {
			// In the plot's place; the other charts, the notes, and the data table do not need a canvas.
			host.replaceWith(callout("warning", "Not drawn", notDrawnText(panel)));
		}

		// The percent note tells how to read a drawn chart; one that is not drawn has nothing to read.
		const footnotes = [...(plot ? panel.drawingRemarks : []), ...panel.remarks, plot && panel.stack === "percent" ? "Each bucket is drawn as shares of its total. The tooltip and the data table have the values." : null, limits].filter(
			(note): note is string => note !== null,
		);
		if (panel.totalSeries > panel.series.length) {
			footnotes.push(
				panel.stack === "percent"
					? `Of ${panel.totalSeries} series, the ${panel.series.length - 1} with the highest averages are shown separately. “Other” combines the rest.`
					: `Showing the ${panel.series.length} series with the highest average, of ${panel.totalSeries} returned.`,
			);
		}
		for (const note of footnotes) {
			section.append(el("p", "panel-note", note));
		}
		if (!plot) {
			continue;
		}
		// A zoom or a legend change can take the crossed buckets and partial marks off the chart, or every bucket.
		const changing = [bridgeNote, partialNote, (entry: Panel, state: PanelState) => emptyNote(entry, state.zoom)].map((note) => ({ note, node: el("p", "panel-note") }));
		section.append(...changing.map(({ node }) => node));
		const describe = (): void => {
			const state: PanelState = { hidden, zoom };
			host.setAttribute("aria-label", chartLabel(panel, state, where, limits));
			for (const { note, node } of changing) {
				const text = note(panel, state);
				node.hidden = text === null;
				node.textContent = text ?? "";
			}
		};
		describers.push(describe);
		const sync = plot.syncHidden;
		plot.syncHidden = () => {
			sync();
			describe();
		};
		describe();
	}
	syncZoomBar();
	if (view.omittedPanels > 0) {
		root.append(el("p", "panel-note", `Showing ${MAX_PANELS} of ${MAX_PANELS + view.omittedPanels} charts. The result holds the rest.`));
	}

	// A legend keys and hides what a chart draws: with no chart drawn it has nothing to do.
	const list = legend(view, drawn, plots, palette.colors);
	if (list) {
		root.append(list);
		if (drawn.some((panel) => panel.series.some((series) => palette.colors.get(series.key) === "var(--series-rest)"))) {
			const colored = palette.saved > 0 ? `Series with a saved color keep it. Of the others, the ${SERIES_SLOTS}` : `The ${SERIES_SLOTS} series`;
			root.append(el("p", "legend-caption", `${colored} with the highest average have their own color. The rest are gray; hover the chart to read them.`));
		}
	}

	const footer = extras([{ label: "Data table", build: () => view.panels.map((panel) => dataTable(panel, stacked)) }, queryExtra(view.details, view.notes)]);
	if (footer) {
		root.append(footer);
	}

	fitPlots = () => {
		for (const plot of plots) {
			plot.setHeight(plotHeight(stacked));
		}
	};
	return () => {
		fitPlots = undefined;
		for (const plot of plots) {
			plot.destroy();
		}
	};
}

/** Set when the result did not come within the wait. */
let late = false;
const waiting = resultWait(() => {
	if (!result && cancelled === undefined) {
		late = true;
		render();
	}
});

/** Set once the current render has said that an error stopped part of it. */
let faulted = false;

/** Says, once per render, that an error stopped part of the view, under the title and over whatever was drawn. */
function fault(): void {
	if (faulted) {
		return;
	}
	faulted = true;
	const box = callout("danger", FAULT_LABEL, FAULT_TEXT);
	const title = root.querySelector(".header");
	if (title) {
		title.after(box);
	} else {
		root.prepend(header(pendingTitle(input)), box);
	}
}
watchFaults(fault);

function render(): void {
	faulted = false;
	try {
		draw();
	} catch {
		fault();
	}
}

function draw(): void {
	dispose?.();
	dispose = undefined;
	root.replaceChildren();
	const lateNow = !result && cancelled === undefined && late;
	const view = cancelled === undefined && result ? buildView(input, result) : null;
	report(lateNow ? LATE_RESULT.chart : view ? resultState(view) : "");

	if (cancelled !== undefined) {
		root.append(header(pendingTitle(input)), el("p", "message", cancelled));
		return;
	}
	if (view === null) {
		const message = el("p", lateNow ? "message" : "message pending", lateNow ? LATE_RESULT.chart : "Running the query…");
		// The readout announces the late result; this copy is for the eye.
		if (!lateNow) {
			message.setAttribute("role", "status");
		}
		root.append(header(pendingTitle(input)), message);
		return;
	}

	switch (view.kind) {
		case "chart":
			dispose = renderChart(view);
			return;
		case "scalar":
			dispose = renderScalar(view);
			return;
		case "list":
			renderList(view);
			return;
		case "empty": {
			root.append(header(view.title, view.context === "" ? undefined : view.context));
			for (const warning of view.warnings) {
				root.append(callout("warning", "SigNoz warning", warning));
			}
			const message = el("p", "message", emptyMessage(view));
			// The readout announces entries the view cannot read; this copy is for the eye.
			if (view.unread) {
				message.setAttribute("role", "note");
			}
			root.append(message);
			const footer = extras([queryExtra(view.details, view.notes)]);
			if (footer) {
				root.append(footer);
			}
			return;
		}
		case "error":
			root.append(header(view.title), callout("danger", "Query failed", view.message));
			return;
		case "unsupported":
			root.append(header(view.title), el("p", "message", view.message));
			return;
	}
}

/** What the host last sent of the things painted into the canvas. */
let painted = "";

/**
 * Applies what the host sent and reports whether the charts need a redraw.
 * A host also sends this when only the container size changed, which the
 * charts follow by themselves; redrawing then would throw away the reader's
 * hover, focus, and open sections.
 */
function applyHostContext(context: McpUiHostContext | undefined): boolean {
	if (!context) {
		return false;
	}
	if (context.theme) {
		applyDocumentTheme(context.theme);
	}
	if (context.styles?.variables) {
		applyHostStyleVariables(context.styles.variables);
	}
	// Not the host's font CSS: it can load fonts from the network, which this page never does.
	// The host's --font-sans still names its family, with local fallbacks in theme.css.
	if (context.locale) {
		where = { ...where, locale: context.locale };
	}
	if (context.timeZone) {
		where = { ...where, timeZone: context.timeZone };
	}
	if (context.safeAreaInsets) {
		const { top, right, bottom, left } = context.safeAreaInsets;
		root.style.padding = `${16 + top}px ${16 + right}px ${16 + bottom}px ${16 + left}px`;
	}
	// The SDK has merged the change by now, so a change that sends no styles keeps the ones in use.
	const now = JSON.stringify([document.documentElement.getAttribute("data-theme"), app.getHostContext()?.styles?.variables ?? null, where]);
	const changed = now !== painted;
	painted = now;
	return changed;
}

// The view declares the modes it can be shown in; a host offers full screen only to a view that declares it.
const app = new App({ name: "SigNoz Chart", version: "1.0.0" }, { availableDisplayModes: ["inline", "fullscreen"] }, { autoResize: true });

// Handlers go on before connect(): a host may send the arguments and the
// result as soon as the handshake completes.
app.ontoolinput = guarded(fault, (params) => {
	input = (params.arguments ?? {}) as ToolInput;
	result = undefined;
	cancelled = undefined;
	late = false;
	waiting.start();
	hidden.clear();
	opened.clear();
	zoom = null;
	render();
});
app.ontoolresult = guarded(fault, (params) => {
	waiting.stop();
	late = false;
	result = params as ToolResult;
	cancelled = undefined;
	render();
});
app.ontoolcancelled = guarded(fault, (params) => {
	waiting.stop();
	cancelled = params.reason ? `The query was cancelled: ${params.reason}` : "The query was cancelled.";
	render();
});
app.onhostcontextchanged = guarded(fault, (context) => {
	// Colors, fonts, and times are painted into the canvas, so a change to them redraws.
	if (applyHostContext(context)) {
		render();
	}
	// The host can enter or leave full screen by itself, but only a change that names a mode moves the view.
	setDisplayMode(modeAfterChange(displayMode, context));
	syncScreenToggle();
});
app.onteardown = () => {
	waiting.stop();
	try {
		dispose?.();
	} catch {
		// The view is going away: nothing is left to say it in.
	}
	dispose = undefined;
	return {};
};

render();
app.connect().then(
	guarded(fault, () => {
		// The handshake is done: from now on the host owes the view a result.
		if (!result && cancelled === undefined) {
			waiting.start();
		}
		if (applyHostContext(app.getHostContext())) {
			render();
		}
		setDisplayMode(app.getHostContext()?.displayMode);
		syncScreenToggle();
	}),
	(error: unknown) => {
		root.replaceChildren(header("SigNoz chart"), callout("danger", "Could not reach the host", error instanceof Error ? error.message : String(error)));
	},
);
