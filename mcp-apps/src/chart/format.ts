// Number and time formatting for the chart. Pure functions, so the rules are
// tested without a browser.

/**
 * A unit id as SigNoz saves it on a panel (ms, By, percentunit, ...), or "" for
 * a plain number. A panel saves either one of SigNoz's own ids (By, us, {req}/s)
 * or a Grafana value format id (decbytes, µs, reqps). What each means follows
 * the SigNoz UI: its UniversalUnitToGrafanaUnit table, then Grafana's formats.
 */
export type Unit = string;

/** Decimal places a panel asks for: a count, "full" for every digit, or null for this view's own rounding. */
export type Decimals = number | "full" | null;

export interface Locale {
	/** BCP 47 tag from the host, or undefined for the browser's own. */
	locale?: string;
	/** IANA zone from the host, or undefined for the browser's own. */
	timeZone?: string;
}

const formatters = new Map<string, Intl.NumberFormat>();

function numberFormat(locale: string | undefined, options: Intl.NumberFormatOptions): Intl.NumberFormat {
	const key = `${locale ?? ""}|${JSON.stringify(options)}`;
	let formatter = formatters.get(key);
	if (!formatter) {
		try {
			formatter = new Intl.NumberFormat(locale, options);
		} catch {
			// A host can send a tag this browser does not know.
			formatter = new Intl.NumberFormat(undefined, options);
		}
		formatters.set(key, formatter);
	}
	return formatter;
}

/** Rounding for a number: the panel's decimal places when it saves them, or else significant digits. */
function rounding(decimals: Decimals | undefined, significant: number): Intl.NumberFormatOptions {
	if (decimals === "full") {
		return { maximumFractionDigits: 15 };
	}
	if (typeof decimals === "number") {
		return { maximumFractionDigits: decimals };
	}
	return { maximumSignificantDigits: significant };
}

/**
 * A count or rate. In full below 10,000 (four significant digits, so 0.01235
 * and 9,876 both keep their meaning), compact from there up (12.9K, 4.2M).
 */
export function formatNumber(value: number, locale?: string, decimals?: Decimals): string {
	if (Math.abs(value) >= 10_000) {
		const digits = decimals === null || decimals === undefined ? { maximumFractionDigits: 1 } : rounding(decimals, 3);
		return numberFormat(locale, { notation: "compact", ...digits }).format(value);
	}
	return numberFormat(locale, rounding(decimals, 4)).format(value);
}

/**
 * A number with every digit that matters, for the place a reader goes to check
 * the short form: 47,344,161 behind 47.3M.
 */
export function formatFull(value: number, locale?: string): string {
	return numberFormat(locale, { maximumSignificantDigits: 17 }).format(value);
}

const DURATION_STEPS: { limit: number; divisor: number; suffix: string }[] = [
	{ limit: 1e3, divisor: 1, suffix: "ns" },
	{ limit: 1e6, divisor: 1e3, suffix: "µs" },
	{ limit: 1e9, divisor: 1e6, suffix: "ms" },
	{ limit: 60e9, divisor: 1e9, suffix: "s" },
	{ limit: 3600e9, divisor: 60e9, suffix: "min" },
	{ limit: 86_400e9, divisor: 3600e9, suffix: "h" },
	{ limit: Number.POSITIVE_INFINITY, divisor: 86_400e9, suffix: "d" },
];

/** A duration given in nanoseconds, in the unit that keeps it short. */
export function formatDuration(nanoseconds: number, locale?: string, decimals?: Decimals): string {
	const magnitude = Math.abs(nanoseconds);
	const step = DURATION_STEPS.find((candidate) => magnitude < candidate.limit) ?? DURATION_STEPS[DURATION_STEPS.length - 1];
	const scaled = nanoseconds / step.divisor;
	return `${numberFormat(locale, rounding(decimals, 3)).format(scaled)} ${step.suffix}`;
}

/** Nanoseconds in one of each time unit a panel can save. */
const TIME_UNITS: Record<string, number> = { ns: 1, us: 1e3, "µs": 1e3, ms: 1e6, s: 1e9, m: 60e9, min: 60e9, h: 3600e9, d: 86_400e9 };

/**
 * Data units: the multiple each step up is (1000 for SI, 1024 for IEC), how
 * many bytes one unit of the value is, and what follows the prefix.
 */
const DATA_UNITS: Record<string, { base: 1000 | 1024; scale: number; suffix: string }> = {
	By: { base: 1000, scale: 1, suffix: "B" },
	decbytes: { base: 1000, scale: 1, suffix: "B" },
	kBy: { base: 1000, scale: 1e3, suffix: "B" },
	deckbytes: { base: 1000, scale: 1e3, suffix: "B" },
	MBy: { base: 1000, scale: 1e6, suffix: "B" },
	decmbytes: { base: 1000, scale: 1e6, suffix: "B" },
	GBy: { base: 1000, scale: 1e9, suffix: "B" },
	decgbytes: { base: 1000, scale: 1e9, suffix: "B" },
	"By/s": { base: 1000, scale: 1, suffix: "B/s" },
	Bps: { base: 1000, scale: 1, suffix: "B/s" },
	bytes: { base: 1024, scale: 1, suffix: "B" },
	KiBy: { base: 1024, scale: 1024, suffix: "B" },
	kbytes: { base: 1024, scale: 1024, suffix: "B" },
	MiBy: { base: 1024, scale: 1024 ** 2, suffix: "B" },
	mbytes: { base: 1024, scale: 1024 ** 2, suffix: "B" },
	GiBy: { base: 1024, scale: 1024 ** 3, suffix: "B" },
	gbytes: { base: 1024, scale: 1024 ** 3, suffix: "B" },
	binBps: { base: 1024, scale: 1, suffix: "B/s" },
};

const DATA_PREFIXES: Record<1000 | 1024, string[]> = {
	1000: ["", "k", "M", "G", "T", "P"],
	1024: ["", "Ki", "Mi", "Gi", "Ti", "Pi"],
};

/** Units that only label the number. */
const LABEL_UNITS: Record<string, string> = {
	reqps: "req/s",
	"{req}/s": "req/s",
	ops: "ops/s",
	"{ops}/s": "ops/s",
	iops: "io/s",
	cps: "c/s",
	"{count}/s": "c/s",
	rps: "rd/s",
	"{read}/s": "rd/s",
	wps: "wr/s",
	"{write}/s": "wr/s",
};

const PLAIN_UNITS = new Set(["", "none", "short", "1", "{count}"]);

/** Whether a unit leaves the number as it is, with nothing after it. */
export function isPlainUnit(unit: Unit): boolean {
	return PLAIN_UNITS.has(unit);
}

function formatData(value: number, unit: { base: 1000 | 1024; scale: number; suffix: string }, locale?: string, decimals?: Decimals): string {
	let scaled = value * unit.scale;
	const prefixes = DATA_PREFIXES[unit.base];
	let step = 0;
	while (Math.abs(scaled) >= unit.base && step < prefixes.length - 1) {
		scaled /= unit.base;
		step += 1;
	}
	return `${numberFormat(locale, rounding(decimals, 3)).format(scaled)} ${prefixes[step]}${unit.suffix}`;
}

/**
 * A value in its unit. A unit this view does not know is written after the
 * number as it is, which never changes the number.
 */
export function formatValue(value: number | null, unit: Unit, locale?: string, decimals?: Decimals): string {
	if (value === null) {
		return "–";
	}
	if (isPlainUnit(unit)) {
		return formatNumber(value, locale, decimals);
	}
	if (unit in TIME_UNITS) {
		return formatDuration(value * TIME_UNITS[unit], locale, decimals);
	}
	if (unit in DATA_UNITS) {
		return formatData(value, DATA_UNITS[unit], locale, decimals);
	}
	if (unit === "percent" || unit === "%") {
		return `${formatNumber(value, locale, decimals)}%`;
	}
	if (unit === "percentunit") {
		return `${formatNumber(value * 100, locale, decimals)}%`;
	}
	return `${formatNumber(value, locale, decimals)} ${LABEL_UNITS[unit] ?? unit}`;
}

/** Scalar tables need the digits that compact labels leave out. */
export function formatTableValue(value: number | null, unit: Unit, locale?: string, decimals?: Decimals): string {
	if (value === null || !isPlainUnit(unit)) {
		return formatValue(value, unit, locale, decimals);
	}
	return typeof decimals === "number" ? numberFormat(locale, { maximumFractionDigits: decimals }).format(value) : formatFull(value, locale);
}

/** Bucket width in words: 60 becomes "1 min", 90 becomes "90 s". */
export function formatStep(seconds: number): string {
	if (seconds >= 86_400 && seconds % 86_400 === 0) {
		return `${seconds / 86_400} d`;
	}
	if (seconds >= 3_600 && seconds % 3_600 === 0) {
		return `${seconds / 3_600} h`;
	}
	if (seconds >= 60 && seconds % 60 === 0) {
		return `${seconds / 60} min`;
	}
	return `${seconds} s`;
}

function dateFormat(where: Locale, options: Intl.DateTimeFormatOptions): Intl.DateTimeFormat {
	try {
		return new Intl.DateTimeFormat(where.locale, { ...options, timeZone: where.timeZone });
	} catch {
		// An unknown locale tag or zone name falls back to the browser's own.
		return new Intl.DateTimeFormat(undefined, options);
	}
}

/**
 * One bucket's time for the tooltip and the table. Seconds show only when the
 * buckets are narrower than a minute.
 */
export function formatTimestamp(unixSeconds: number, stepSeconds: number | null, where: Locale): string {
	return dateFormat(where, {
		month: "short",
		day: "numeric",
		hour: "2-digit",
		minute: "2-digit",
		second: stepSeconds !== null && stepSeconds < 60 ? "2-digit" : undefined,
		hourCycle: "h23",
	}).format(new Date(unixSeconds * 1000));
}

/** The window a chart covers, for the line under its title. */
export function formatWindow(startSeconds: number, endSeconds: number, where: Locale): string {
	const format = dateFormat(where, {
		month: "short",
		day: "numeric",
		hour: "2-digit",
		minute: "2-digit",
		hourCycle: "h23",
		timeZoneName: "short",
	});
	const start = new Date(startSeconds * 1000);
	const end = new Date(endSeconds * 1000);
	try {
		return format.formatRange(start, end);
	} catch {
		return `${format.format(start)} to ${format.format(end)}`;
	}
}

/**
 * A label for one tick of the time axis, in the same 24-hour clock and zone as
 * the tooltip. A tick at midnight, or on an axis whose ticks are a day or more
 * apart, names its date; ticks under a minute apart show seconds.
 */
export function formatTick(unixSeconds: number, tickSpacingSeconds: number, where: Locale): string {
	const parts = dateFormat(where, {
		month: "short",
		day: "numeric",
		hour: "2-digit",
		minute: "2-digit",
		second: "2-digit",
		hourCycle: "h23",
	}).formatToParts(new Date(unixSeconds * 1000));
	const part = (type: Intl.DateTimeFormatPartTypes): string => parts.find((entry) => entry.type === type)?.value ?? "";
	const clock = `${part("hour")}:${part("minute")}`;
	if (tickSpacingSeconds < 60) {
		return `${clock}:${part("second")}`;
	}
	if (tickSpacingSeconds >= 86_400 || clock === "00:00") {
		return dateFormat(where, { month: "short", day: "numeric" }).format(new Date(unixSeconds * 1000));
	}
	return clock;
}
