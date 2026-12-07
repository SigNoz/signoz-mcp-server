// The chart view: what an MCP Apps host shows for a signoz_render_chart call.
//
// The host loads this page in a sandboxed iframe and sends it the call's
// arguments and result over postMessage. The page draws them and asks the
// server for nothing: every number on screen came from the one tool result
// the model also received.
//
// A time series is drawn as lines with uPlot. A scalar result is plain HTML: a
// headline number, one bar per row, or a table.

import { App, applyDocumentTheme, applyHostFonts, applyHostStyleVariables } from "@modelcontextprotocol/ext-apps";
import type { McpUiHostContext } from "@modelcontextprotocol/ext-apps";
import uPlot from "uplot";

import { formatFull, formatStep, formatTick, formatTimestamp, formatValue, formatWindow } from "./format.ts";
import type { Locale } from "./format.ts";
import { MAX_PANELS, buildView, pendingTitle } from "./model.ts";
import type { Panel, Section, Series, ToolInput, ToolResult, View } from "./model.ts";

/** Categorical color slots defined in styles.css. Later series share one gray. */
const SERIES_SLOTS = 8;
const PANEL_HEIGHT = 240;
const PANEL_HEIGHT_STACKED = 180;
/** Rows a tooltip lists before it says how many it left out. */
const TOOLTIP_ROWS = 10;
/** Columns the data table shows before it says how many it left out. */
const TABLE_COLUMNS = 12;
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
/** Disclosures the reader opened, so a redraw does not close them. */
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
 * A CSS variable as a color the canvas can paint. Host variables and the
 * fallbacks are light-dark() pairs, which a custom property hands back
 * unresolved, so a probe element resolves them through a real property.
 */
function cssColor(variable: string): string {
	const probe = el("span");
	probe.style.color = `var(${variable})`;
	probe.style.display = "none";
	document.body.append(probe);
	const color = getComputedStyle(probe).color;
	probe.remove();
	return color;
}

function seriesVariable(view: Extract<View, { kind: "chart" }>, key: string): string {
	const slot = view.colorOrder.indexOf(key);
	return slot >= 0 && slot < SERIES_SLOTS ? `--series-${slot + 1}` : "--series-rest";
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

function subtitleFor(panels: Panel[]): string {
	const starts = panels.map((panel) => panel.times[0]);
	const ends = panels.map((panel) => panel.times[panel.times.length - 1] + (panel.stepSeconds ?? 0));
	const parts = [formatWindow(Math.min(...starts), Math.max(...ends), where)];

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

function partialNote(panel: Panel): string | null {
	const last = panel.partial.length - 1;
	const first = panel.partial[0];
	const final = last > 0 && panel.partial[last];
	const inside = panel.partial.some((flag, index) => flag && index !== 0 && index !== last);
	if (inside) {
		return "Shaded buckets cover only part of their interval.";
	}
	if (first && final) {
		return "The first and last buckets are shaded because they cover only part of their interval.";
	}
	if (first) {
		return "The first bucket is shaded because it covers only part of its interval.";
	}
	if (final) {
		return "The last bucket is shaded because it covers only part of its interval.";
	}
	return null;
}

interface Plot {
	chart: uPlot;
	/** Applies the legend's hidden set to this chart. */
	syncHidden(): void;
	destroy(): void;
}

function drawPanel(view: Extract<View, { kind: "chart" }>, panel: Panel, host: HTMLElement, height: number): Plot {
	const tooltip = el("div", "tooltip");
	tooltip.hidden = true;
	host.append(tooltip);

	const text = cssColor("--color-text-secondary");
	const grid = cssColor("--color-border-secondary");
	const surface = cssColor("--color-background-primary");
	const shade = cssColor("--color-background-secondary");
	const font = `12px ${getComputedStyle(document.body).fontFamily}`;
	const colors = panel.series.map((series) => cssColor(seriesVariable(view, series.key)));

	const options: uPlot.Options = {
		width: Math.max(host.clientWidth, 200),
		height,
		legend: { show: false },
		cursor: { y: false, drag: { x: false, y: false }, points: { size: 8, width: 2, stroke: surface, fill: (_u, index) => colors[index - 1] } },
		tzDate: where.timeZone ? (timestamp) => uPlot.tzDate(new Date(timestamp * 1000), where.timeZone as string) : undefined,
		scales: {
			x: { time: true },
			// Non-negative data starts at zero so a small wobble does not read as a cliff.
			y: { range: { min: { pad: 0.1, soft: 0, mode: 1 }, max: { pad: 0.1, soft: 0, mode: 1 } } },
		},
		axes: [
			{
				stroke: text,
				font,
				space: 64,
				grid: { show: false },
				ticks: { stroke: grid, width: 1 },
				values: (_u, ticks, _axis, _space, spacing) => ticks.map((tick) => formatTick(tick, spacing, where)),
			},
			{
				stroke: text,
				font,
				size: 64,
				grid: { stroke: grid, width: 1 },
				ticks: { show: false },
				values: (_u, ticks) => ticks.map((tick) => formatValue(tick, panel.unit, where.locale)),
			},
		],
		series: [
			{},
			...panel.series.map((series, index): uPlot.Series => {
				const isolated = isolatedPoints(series.values);
				return {
					label: series.label,
					stroke: colors[index],
					width: 2,
					show: !hidden.has(series.key),
					points: { show: isolated.length > 0, size: 6, fill: colors[index], filter: () => isolated },
				};
			}),
		],
		hooks: { setCursor: [(chart) => showTooltip(chart)], drawAxes: [(chart) => shadePartial(chart)] },
	};

	const data = [panel.times, ...panel.series.map((series) => series.values)] as uPlot.AlignedData;
	const chart = new uPlot(options, data, host);

	// Shade the line segments that touch a partial bucket.
	function shadePartial(target: uPlot): void {
		const { left, top, width, height } = target.bbox;
		const last = panel.times.length - 1;
		target.ctx.save();
		target.ctx.fillStyle = shade;
		panel.partial.forEach((flag, index) => {
			if (!flag) {
				return;
			}
			const from = index === 0 ? left : target.valToPos(panel.times[index - 1], "x", true);
			const to = index === last ? left + width : target.valToPos(panel.times[index + 1], "x", true);
			target.ctx.fillRect(from, top, to - from, height);
		});
		target.ctx.restore();
	}

	function showTooltip(target: uPlot): void {
		const index = target.cursor.idx;
		if (index === null || index === undefined || target.cursor.left === undefined || target.cursor.left < 0) {
			tooltip.hidden = true;
			return;
		}
		const rows = panel.series
			.map((series, position) => ({ series, color: colors[position], value: series.values[index] }))
			.filter((row) => !hidden.has(row.series.key) && row.value !== null)
			.sort((a, b) => (b.value as number) - (a.value as number));

		tooltip.replaceChildren();
		const time = formatTimestamp(panel.times[index], panel.stepSeconds, where);
		tooltip.append(el("div", "tooltip-time", panel.partial[index] ? `${time} (partial bucket)` : time));
		if (rows.length === 0) {
			tooltip.append(el("div", "tooltip-more", "No data in this bucket"));
		}
		for (const row of rows.slice(0, TOOLTIP_ROWS)) {
			const line = el("div", "tooltip-row");
			const key = el("span", "key");
			key.style.setProperty("--key-color", row.color);
			line.append(key, el("span", "tooltip-value", formatValue(row.value, panel.unit, where.locale)), el("span", "tooltip-label", row.series.label));
			tooltip.append(line);
		}
		if (rows.length > TOOLTIP_ROWS) {
			tooltip.append(el("div", "tooltip-more", `and ${rows.length - TOOLTIP_ROWS} more`));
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
			panel.series.forEach((series, index) => chart.setSeries(index + 1, { show: !hidden.has(series.key) }));
		},
		destroy() {
			resize.disconnect();
			host.removeEventListener("keydown", onKey);
			host.removeEventListener("blur", onBlur);
			chart.destroy();
		},
	};
}

function legend(view: Extract<View, { kind: "chart" }>, plots: Plot[]): HTMLElement | null {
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
		const swatch = el("span", "key");
		swatch.style.setProperty("--key-color", `var(${seriesVariable(view, key)})`);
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
			row.append(el("td", undefined, formatValue(series.values[index], panel.unit, where.locale)));
		}
		tbody.append(row);
	});
	table.append(thead, tbody);
	scroll.append(table);
	return scroll;
}

function disclosure(summary: string, build: () => Node[]): HTMLElement {
	const details = el("details");
	details.append(el("summary", undefined, summary));
	// Built on first open: a wide table costs nothing while it stays closed.
	const fill = (): void => {
		if (details.childElementCount === 1) {
			details.append(...build());
		}
	};
	if (opened.has(summary)) {
		details.open = true;
		fill();
	}
	details.addEventListener("toggle", () => {
		if (details.open) {
			opened.add(summary);
			fill();
		} else {
			opened.delete(summary);
		}
	});
	return details;
}

function queryDetails(notes: string[]): HTMLElement | null {
	const lines: string[] = [];
	if (input && typeof input.queryTool === "string") {
		lines.push(input.queryTool, JSON.stringify(input.queryArguments ?? {}, null, 2));
	}
	lines.push(...notes);
	if (lines.length === 0) {
		return null;
	}
	return disclosure("Query", () => [el("pre", "query", lines.join("\n\n"))]);
}

function seriesSummary(series: Series[], panel: Panel): string {
	return series
		.slice(0, 5)
		.map((entry) => `${entry.label} averages ${formatValue(Number.isFinite(entry.mean) ? entry.mean : null, panel.unit, where.locale)}`)
		.join("; ");
}

/** Every row of a scalar result, with the numbers written as the bars and headline numbers write them. */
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
	for (const cells of section.rows) {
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
				row.append(el("td", undefined, formatValue(cell as number | null, column.unit, where.locale)));
			}
		});
		tbody.append(row);
	}
	table.append(thead, tbody);
	scroll.append(table);
	return scroll;
}

/** The headline numbers of a one-row result. heading is the title already on screen above them. */
function stats(section: Section, heading: string): HTMLElement {
	const values = section.columns.map((column, position) => ({ column, value: section.rows[0][position] as number | null }));
	const list = el("div", values.length === 1 ? "stats hero" : "stats");
	for (const { column, value } of values) {
		const item = el("div", "stat");
		if (values.length > 1 || column.label !== heading) {
			item.append(el("div", "stat-label", column.label));
		}
		const short = formatValue(value, column.unit, where.locale);
		item.append(el("div", "stat-value", short));
		// The short form rounds; the full number sits under it for whoever needs it.
		const full = value !== null && column.unit === "number" ? formatFull(value, where.locale) : short;
		if (full !== short) {
			item.append(el("div", "stat-exact", full));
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
	const rows = section.rows.slice(0, BAR_ROWS).map((cells) => ({
		label: groups.map(({ position }) => String(cells[position])).join(", "),
		cells,
		value: cells[valueAt] as number | null,
	}));
	const max = Math.max(0, ...rows.map((row) => row.value ?? 0));

	const host = el("div", "bars");
	host.tabIndex = 0;
	host.setAttribute("role", "img");
	const leading = rows
		.slice(0, 5)
		.map((row) => `${row.label} ${formatValue(row.value, column.unit, where.locale)}`)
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
		track.append(bar, el("span", "bar-value", formatValue(row.value, column.unit, where.locale)));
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
		const full = row.value !== null && column.unit === "number" ? formatFull(row.value, where.locale) : formatValue(row.value, column.unit, where.locale);
		const line = el("div", "tooltip-pair");
		line.append(el("span", "tooltip-label", column.label), el("span", "tooltip-value", full));
		tooltip.append(line);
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
	let subtitle: string | undefined;
	if (view.window) {
		subtitle = "last" in view.window ? `Last ${view.window.last}` : formatWindow(view.window.startMs / 1000, view.window.endMs / 1000, where);
	}
	root.append(header(view.title, subtitle));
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
				break;
			}
			case "table":
				block.append(scalarTable(section, false));
				break;
		}
		root.append(block);
	}
	if (view.omittedSections > 0) {
		root.append(el("p", "panel-note", `Showing ${MAX_PANELS} of ${MAX_PANELS + view.omittedSections} queries. The result holds the rest.`));
	}

	const charted = view.sections.filter((section) => section.form === "bars");
	if (charted.length > 0) {
		root.append(disclosure("Data table", () => charted.map((section) => scalarTable(section, charted.length > 1))));
	}
	const query = queryDetails(view.notes);
	if (query) {
		root.append(query);
	}

	return () => {
		for (const chart of charts) {
			chart.destroy();
		}
	};
}

function renderChart(view: Extract<View, { kind: "chart" }>): () => void {
	root.append(header(view.title, subtitleFor(view.panels)));
	for (const warning of view.warnings) {
		root.append(callout("warning", "SigNoz warning", warning));
	}

	const stacked = view.panels.length > 1;
	const plots: Plot[] = [];
	for (const panel of view.panels) {
		const section = el("section", "panel");
		if (stacked) {
			section.append(el("h2", "panel-title", panel.title));
		}
		const host = el("div", "plot");
		host.tabIndex = 0;
		host.setAttribute("role", "img");
		host.setAttribute(
			"aria-label",
			`Line chart of ${panel.title}, ${panel.times.length} buckets, ${panel.series.length} series. ${seriesSummary(panel.series, panel)}. Use the left and right arrow keys to read each bucket. The data table below shows up to ${TABLE_COLUMNS} series.`,
		);
		section.append(host);
		root.append(section);
		plots.push(drawPanel(view, panel, host, stacked ? PANEL_HEIGHT_STACKED : PANEL_HEIGHT));

		const footnotes = [
			panel.totalSeries > panel.series.length ? `Showing the ${panel.series.length} series with the highest average, of ${panel.totalSeries} returned.` : null,
			partialNote(panel),
		].filter((note): note is string => note !== null);
		for (const note of footnotes) {
			section.append(el("p", "panel-note", note));
		}
	}
	if (view.omittedPanels > 0) {
		root.append(el("p", "panel-note", `Showing ${MAX_PANELS} of ${MAX_PANELS + view.omittedPanels} charts. The result holds the rest.`));
	}

	const list = legend(view, plots);
	if (list) {
		root.append(list);
		if (view.colorOrder.length > SERIES_SLOTS) {
			root.append(el("p", "legend-caption", `The ${SERIES_SLOTS} series with the highest average have their own color. The rest are gray; hover the chart to read them.`));
		}
	}

	root.append(disclosure("Data table", () => view.panels.map((panel) => dataTable(panel, stacked))));
	const query = queryDetails(view.notes);
	if (query) {
		root.append(query);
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
			root.append(header(view.title));
			for (const warning of view.warnings) {
				root.append(callout("warning", "SigNoz warning", warning));
			}
			root.append(el("p", "message", "The query returned no data for this window."));
			const query = queryDetails(view.notes);
			if (query) {
				root.append(query);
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
	if (context.styles?.css?.fonts) {
		applyHostFonts(context.styles.css.fonts);
	}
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
