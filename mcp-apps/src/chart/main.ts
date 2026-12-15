// The chart view: what an MCP Apps host shows for a signoz_render_chart or
// signoz_render_panel call.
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
import { MAX_PANELS, buildView, pendingTitle, ruleText, singleBucketRange, verdictText } from "./model.ts";
import type { Paint, Panel, Section, Series, ToolInput, ToolResult, View } from "./model.ts";

/** Categorical color slots defined in styles.css. Later series share one gray. */
const SERIES_SLOTS = 8;
const PANEL_HEIGHT = 240;
const PANEL_HEIGHT_STACKED = 180;
/** Rows a tooltip lists before it says how many it left out. */
const TOOLTIP_ROWS = 10;
/** Columns the data table shows before it says how many it left out. */
const TABLE_COLUMNS = 12;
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
function seriesColors(view: Extract<View, { kind: "chart" }>): { colors: Map<string, string>; gray: number; saved: number } {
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
	return { colors, gray: Math.max(slot - SERIES_SLOTS, 0), saved: own.size };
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
 * all read the same way. null when the canvas does not take the color.
 */
function rgba(color: string): Rgba | null {
	if (pixel === undefined) {
		const canvas = document.createElement("canvas");
		canvas.width = 1;
		canvas.height = 1;
		pixel = canvas.getContext("2d", { willReadFrequently: true });
	}
	if (!pixel) {
		return null;
	}
	// A canvas keeps its last color when it is given text it cannot paint, so two
	// different starting colors tell a refusal from a match.
	const taken = ["#010203", "#030201"].some((start) => {
		(pixel as CanvasRenderingContext2D).fillStyle = start;
		(pixel as CanvasRenderingContext2D).fillStyle = color;
		return (pixel as CanvasRenderingContext2D).fillStyle !== start;
	});
	if (!taken) {
		return null;
	}
	pixel.clearRect(0, 0, 1, 1);
	pixel.fillRect(0, 0, 1, 1);
	const [red, green, blue, alpha] = pixel.getImageData(0, 0, 1, 1).data;
	return [red, green, blue, alpha / 255];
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

function header(title: string, subtitle?: string): HTMLElement {
	const block = el("header", "header");
	block.append(el("h1", "title", title));
	if (subtitle) {
		block.append(el("p", "subtitle", subtitle));
	}
	return block;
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

/** Indices of points with no neighbor on either side: a line has nothing to join them to. */
function isolatedPoints(values: (number | null)[]): number[] {
	const isolated: number[] = [];
	for (let index = 0; index < values.length; index += 1) {
		if (values[index] !== null && (values[index - 1] ?? null) === null && (values[index + 1] ?? null) === null) {
			isolated.push(index);
		}
	}
	return isolated;
}

/** What the mark on a partial bucket means, for the series the legend shows now. */
function partialNote(panel: Panel): string | null {
	const flags = panel.times.map((_time, bucket) => panel.series.some((series) => !hidden.has(series.key) && series.partial[bucket]));
	const last = flags.length - 1;
	const first = flags[0];
	const final = last > 0 && flags[last];
	const inside = flags.some((flag, index) => flag && index !== 0 && index !== last);
	const mark = panel.mark === "bars" ? "Dashed outline" : "Dashed ring";
	if (inside) {
		return `${mark}: buckets that cover only part of their interval, so they do not compare with full ones.`;
	}
	if (first && final) {
		return `${mark}: the first and last buckets cover only part of their interval, so they do not compare with full ones.`;
	}
	if (first) {
		return `${mark}: the first bucket covers only part of its interval, so it does not compare with a full one.`;
	}
	if (final) {
		return `${mark}: the last bucket covers only part of its interval, so it does not compare with a full one.`;
	}
	return null;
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
	destroy(): void;
}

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

/** color at a share of its own opacity, for a fill other marks show through. */
function wash(color: string, share: number): string {
	const paint = rgba(color);
	return paint ? `rgba(${Math.round(paint[0])}, ${Math.round(paint[1])}, ${Math.round(paint[2])}, ${paint[3] * share})` : color;
}

/**
 * What uPlot draws for a stacked panel: each series' value plus those of the
 * series under it, so painting the tallest first leaves every series its own
 * band. order lists panel.series from the top of the stack to the bottom. A
 * hidden series adds nothing. With shares, each bucket's values are scaled to
 * a total of 100.
 */
function stackedValues(panel: Panel, order: number[]): (number | null)[][] {
	const drawn: (number | null)[][] = order.map(() => new Array<number | null>(panel.times.length).fill(null));
	for (let bucket = 0; bucket < panel.times.length; bucket += 1) {
		let total = 0;
		for (const index of order) {
			if (!hidden.has(panel.series[index].key)) {
				total += panel.series[index].values[bucket] ?? 0;
			}
		}
		let running: number | null = null;
		for (let position = order.length - 1; position >= 0; position -= 1) {
			const series = panel.series[order[position]];
			const value = hidden.has(series.key) ? null : series.values[bucket];
			if (value !== null) {
				running = (running ?? 0) + (panel.stack === "percent" ? (total === 0 ? 0 : (value / total) * 100) : value);
			}
			drawn[position][bucket] = hidden.has(series.key) ? null : running;
		}
	}
	return drawn;
}

/** The width the value axes of one view share, so its charts' time axes line up. */
interface SharedAxis {
	width: number;
	charts: Set<uPlot>;
}

function drawPanel(panel: Panel, host: HTMLElement, height: number, palette: Map<string, string>, shared: SharedAxis): Plot {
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
	// uPlot paints series in order. A stack is painted from its top band down,
	// so the series with the highest average ends at the bottom, on the baseline.
	const order = panel.series.map((_series, index) => (stacked ? panel.series.length - 1 - index : index));
	const colors = order.map((index) => paintable(palette.get(panel.series[index].key) ?? "var(--series-rest)"));
	const limits = panel.thresholds.map((threshold) => ({ value: threshold.value, color: savedColor(threshold.color) ?? paintable(THRESHOLD_COLOR), ...labelLetters(threshold.label, THRESHOLD_LABEL_LETTERS) }));
	// Where uPlot drew each bar, by series position then bucket, in canvas pixels.
	const barRects = order.map(() => new Map<number, { left: number; top: number; width: number; height: number }>());
	const step = panel.stepSeconds ?? (panel.times.length > 1 ? panel.times[1] - panel.times[0] : 60);
	const values = (): (number | null)[][] => (stacked ? stackedValues(panel, order) : order.map((index) => panel.series[index].values));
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

	const lone = singleBucketRange(panel.times, step);
	const options: uPlot.Options = {
		width: Math.max(host.clientWidth, 200),
		height,
		legend: { show: false },
		cursor: { y: false, drag: { x: false, y: false }, points: { show: !bars, size: 8, width: 2, stroke: surface, fill: (_u, index) => colors[index - 1] } },
		tzDate: where.timeZone ? (timestamp) => uPlot.tzDate(new Date(timestamp * 1000), where.timeZone as string) : undefined,
		scales: {
			// A bar is centered on its bucket's time, so the axis leaves half a bucket at each end.
			x: lone ? { time: true, range: () => lone } : bars ? { time: true, range: (_u, min, max) => [min - step / 2, max + step / 2] } : { time: true },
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
				values: (_u, ticks, _axis, _space, spacing) => ticks.map((tick) => formatTick(tick, spacing, where)),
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
			...order.map((index, position): uPlot.Series => {
				const series = panel.series[index];
				const show = !hidden.has(series.key);
				if (bars) {
					const each = (_u: uPlot, _series: number, bucket: number, left: number, top: number, width: number, height: number): void => {
						barRects[position].set(bucket, { left, top, width, height });
					};
					// A stack paints each band over the taller one behind it, which a translucent
					// saved color would let through: the fill is what the color shows as on the surface.
					const fill = tint(colors[position], surface, 1);
					// The surface-colored outline is the gap between neighboring bars and bands.
					// The colors go in per bar: given one color for the series, uPlot fills a bar
					// too narrow for its outline with the outline's color, and the bars vanish.
					const whole = (color: string): uPlot.Series.BarsPathBuilderFacet => ({ unit: 3, values: () => panel.times.map(() => color) });
					return { label: series.label, stroke: surface, width: 1, fill, show, paths: uPlot.paths.bars?.({ size: [0.85, 96], align: 0, each, disp: { fill: whole(fill), stroke: whole(surface) } }), points: { show: false } };
				}
				const isolated = isolatedPoints(series.values);
				return {
					label: series.label,
					stroke: colors[position],
					width: 2,
					// A stacked band is filled solid so the band under it does not show through. Areas that
					// are not stacked overlap, so each is a see-through wash that hides no other line.
					fill: panel.mark !== "area" ? undefined : stacked ? tint(colors[position], surface, 0.45) : wash(colors[position], 0.12),
					show,
					points: { show: isolated.length > 0, size: 6, fill: colors[position], filter: () => isolated },
				};
			}),
		],
		hooks: {
			setCursor: [(chart) => showTooltip(chart)],
			// After the series, so the marks sit on top of them.
			draw: [
				(chart) => {
					markPartial(chart);
					drawThresholds(chart);
				},
			],
		},
	};

	const data = (): uPlot.AlignedData => [panel.times, ...values()] as uPlot.AlignedData;
	const chart = new uPlot(options, data(), host);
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
		panel.partial.forEach((flag, bucket) => {
			if (!flag) {
				return;
			}
			if (bars) {
				// One outline a bucket, around the tallest bar there: stacked bands share a
				// column. It takes a lone series' color, and the axis color around a stack.
				const drawn = order
					.map((index, position) => ({
						rect: barRects[position].get(bucket),
						color: colors[position],
						shown: !hidden.has(panel.series[index].key) && target.data[position + 1][bucket] != null,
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
				const value = target.data[position + 1][bucket];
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
		const index = target.cursor.idx;
		if (index === null || index === undefined || target.cursor.left === undefined || target.cursor.left < 0) {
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
			const key = el("span", panel.mark === "line" ? "key" : "key block");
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
		const x = plotLeft + target.cursor.left;
		const width = tooltip.offsetWidth;
		const left = x + 12 + width <= host.clientWidth ? x + 12 : Math.max(x - 12 - width, 0);
		tooltip.style.transform = `translate(${left}px, ${target.over.offsetTop + 8}px)`;
	}

	// Left and right arrows walk the buckets, so the readout does not need a pointer.
	function onKey(event: KeyboardEvent): void {
		if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") {
			return;
		}
		event.preventDefault();
		const last = panel.times.length - 1;
		const current = chart.cursor.idx ?? (event.key === "ArrowRight" ? -1 : last + 1);
		const next = Math.min(Math.max(current + (event.key === "ArrowRight" ? 1 : -1), 0), last);
		chart.setCursor({ left: chart.valToPos(panel.times[next], "x"), top: chart.over.clientHeight / 2 });
		announceTooltip(tooltip);
	}
	function onBlur(): void {
		chart.setCursor({ left: -10, top: -10 });
		readout.textContent = "";
	}
	host.addEventListener("keydown", onKey);
	host.addEventListener("blur", onBlur);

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
			if (stacked) {
				// The bands above a hidden series come down by its height.
				chart.setData(data());
			}
			order.forEach((index, position) => chart.setSeries(position + 1, { show: !hidden.has(panel.series[index].key) }));
		},
		destroy() {
			resize.disconnect();
			host.removeEventListener("keydown", onKey);
			host.removeEventListener("blur", onBlur);
			shared.charts.delete(chart);
			chart.destroy();
		},
	};
}

function legend(view: Extract<View, { kind: "chart" }>, plots: Plot[], palette: Map<string, string>): HTMLElement | null {
	const labels = new Map<string, string>();
	for (const panel of view.panels) {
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
	for (const key of view.colorOrder) {
		const item = el("li");
		const button = el("button", "legend-item");
		button.type = "button";
		button.setAttribute("aria-pressed", String(!hidden.has(key)));
		const swatch = el("span", view.panels.every((panel) => panel.mark === "line") ? "key" : "key block");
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

function seriesSummary(series: Series[], panel: Panel): string {
	return series
		.slice(0, 5)
		.map((entry) => `${entry.label} averages ${formatValue(Number.isFinite(entry.mean) ? entry.mean : null, panel.unit, where.locale, panel.decimals)}`)
		.join("; ");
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

function renderScalar(view: Extract<View, { kind: "scalar" }>): () => void {
	const parts = view.context === "" ? [] : [view.context];
	if (view.window) {
		parts.push("last" in view.window ? `Last ${view.window.last}` : formatWindow(view.window.startMs / 1000, view.window.endMs / 1000, where));
	}
	root.append(header(view.title, parts.length > 0 ? parts.join(" · ") : undefined));
	for (const warning of view.warnings) {
		root.append(callout("warning", "SigNoz warning", warning));
	}

	const stacked = view.sections.length > 1;
	const charts: { destroy(): void }[] = [];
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
		}
		for (const remark of section.remarks) {
			block.append(el("p", "panel-note", remark));
		}
		root.append(block);
	}
	if (view.omittedSections > 0) {
		root.append(el("p", "panel-note", `Showing ${MAX_PANELS} of ${MAX_PANELS + view.omittedSections} queries. The result holds the rest.`));
	}

	const charted = view.sections.filter((section) => section.form === "bars");
	const footer = extras([
		charted.length > 0 ? { label: "Data table", build: () => charted.map((section) => scalarTable(section, charted.length > 1)) } : null,
		queryExtra(view.details, view.notes),
	]);
	if (footer) {
		root.append(footer);
	}

	return () => {
		for (const chart of charts) {
			chart.destroy();
		}
	};
}

function renderChart(view: Extract<View, { kind: "chart" }>): () => void {
	root.append(header(view.title, subtitleFor(view.panels, view.context)));
	for (const warning of view.warnings) {
		root.append(callout("warning", "SigNoz warning", warning));
	}

	const stacked = view.panels.length > 1;
	const palette = seriesColors(view);
	const axis: SharedAxis = { width: 64, charts: new Set() };
	const plots: Plot[] = [];
	for (const panel of view.panels) {
		const section = el("section", "panel");
		if (stacked) {
			section.append(el("h2", "panel-title", panel.title));
		}
		const limits = thresholdNote(panel);
		const host = el("div", "plot");
		host.tabIndex = 0;
		host.setAttribute("role", "img");
		const form = `${panel.stack === "none" ? "" : "Stacked "}${panel.mark === "bars" ? "bar" : panel.mark === "area" ? "area" : "line"} chart`;
		host.setAttribute(
			"aria-label",
			`${form[0].toUpperCase()}${form.slice(1).toLowerCase()} of ${panel.title}, ${panel.times.length} buckets, ${panel.series.length} series. ${seriesSummary(panel.series, panel)}. ${limits === null ? "" : `${limits} `}Use the left and right arrow keys to read each bucket. The data table below shows up to ${TABLE_COLUMNS} series.`,
		);
		section.append(host);
		root.append(section);
		plots.push(drawPanel(panel, host, stacked ? PANEL_HEIGHT_STACKED : PANEL_HEIGHT, palette.colors, axis));

		const footnotes = [
			...panel.remarks,
			panel.stack === "percent" ? "Each bucket is drawn as shares of its total. The tooltip and the data table have the values." : null,
			limits,
		].filter((note): note is string => note !== null);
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
		// Hiding a series in the legend can take the last partial mark off the chart.
		const partial = el("p", "panel-note");
		const plot = plots[plots.length - 1];
		const sync = plot.syncHidden;
		plot.syncHidden = () => {
			sync();
			const text = partialNote(panel);
			partial.hidden = text === null;
			partial.textContent = text ?? "";
		};
		plot.syncHidden();
		section.append(partial);
	}
	if (view.omittedPanels > 0) {
		root.append(el("p", "panel-note", `Showing ${MAX_PANELS} of ${MAX_PANELS + view.omittedPanels} charts. The result holds the rest.`));
	}

	const list = legend(view, plots, palette.colors);
	if (list) {
		root.append(list);
		if (palette.gray > 0) {
			const colored = palette.saved > 0 ? `Series with a saved color keep it. Of the others, the ${SERIES_SLOTS}` : `The ${SERIES_SLOTS} series`;
			root.append(el("p", "legend-caption", `${colored} with the highest average have their own color. The rest are gray; hover the chart to read them.`));
		}
	}

	const footer = extras([{ label: "Data table", build: () => view.panels.map((panel) => dataTable(panel, stacked)) }, queryExtra(view.details, view.notes)]);
	if (footer) {
		root.append(footer);
	}

	return () => {
		for (const plot of plots) {
			plot.destroy();
		}
	};
}

function render(): void {
	dispose?.();
	dispose = undefined;
	readout.textContent = "";
	root.replaceChildren();

	if (cancelled !== undefined) {
		root.append(header(pendingTitle(input)), el("p", "message", cancelled));
		return;
	}
	if (!result) {
		root.append(header(pendingTitle(input)), el("p", "message pending", "Running the query…"));
		return;
	}

	const view = buildView(input, result);
	switch (view.kind) {
		case "chart":
			dispose = renderChart(view);
			return;
		case "scalar":
			dispose = renderScalar(view);
			return;
		case "empty": {
			root.append(header(view.title, view.context === "" ? undefined : view.context));
			for (const warning of view.warnings) {
				root.append(callout("warning", "SigNoz warning", warning));
			}
			root.append(el("p", "message", "The query returned no data for this window."));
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
	// The host's --font-sans still names its family, with local fallbacks in styles.css.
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
	const now = JSON.stringify([document.documentElement.getAttribute("data-theme"), context.styles ?? null, where]);
	const changed = now !== painted;
	painted = now;
	return changed;
}

const app = new App({ name: "SigNoz Chart", version: "1.0.0" }, {}, { autoResize: true });

// Handlers go on before connect(): a host may send the arguments and the
// result as soon as the handshake completes.
app.ontoolinput = (params) => {
	input = (params.arguments ?? {}) as ToolInput;
	result = undefined;
	cancelled = undefined;
	hidden.clear();
	opened.clear();
	render();
};
app.ontoolresult = (params) => {
	result = params as ToolResult;
	cancelled = undefined;
	render();
};
app.ontoolcancelled = (params) => {
	cancelled = params.reason ? `The query was cancelled: ${params.reason}` : "The query was cancelled.";
	render();
};
app.onhostcontextchanged = (context) => {
	// Colors, fonts, and times are painted into the canvas, so a change to them redraws.
	if (applyHostContext(context)) {
		render();
	}
};
app.onteardown = () => {
	dispose?.();
	dispose = undefined;
	return {};
};

render();
app.connect().then(
	() => {
		if (applyHostContext(app.getHostContext())) {
			render();
		}
	},
	(error: unknown) => {
		root.replaceChildren(header("SigNoz chart"), callout("danger", "Could not reach the host", error instanceof Error ? error.message : String(error)));
	},
);
