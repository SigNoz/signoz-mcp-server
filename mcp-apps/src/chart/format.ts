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

/** How a number is rounded: as a panel asks, or "exact" for the words about a threshold. */
type Digits = Decimals | "exact";

/** Rounding for a number: the panel's decimal places when it saves them, or else significant digits. */
function rounding(decimals: Digits | undefined, significant: number): Intl.NumberFormatOptions {
	if (decimals === "exact") {
		// Fifteen digits: all a number holds for certain, and short of the tail floating point leaves.
		return { maximumSignificantDigits: 15 };
	}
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
export function formatNumber(value: number, locale?: string, decimals?: Digits): string {
	if (Math.abs(value) >= 10_000 && decimals !== "exact") {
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

/** The place of seconds in DURATION_STEPS: every step up to it is a power of ten of the one before. */
const SECONDS_STEP = 3;

/** A duration given in nanoseconds, in the unit that keeps it short. */
export function formatDuration(nanoseconds: number, locale?: string, decimals?: Digits): string {
	const magnitude = Math.abs(nanoseconds);
	let at = DURATION_STEPS.findIndex((candidate) => magnitude < candidate.limit);
	if (at === -1) {
		at = DURATION_STEPS.length - 1;
	}
	if (decimals === "exact") {
		// 100 s is 1.666… min, which no number of digits writes: it stays 100 s.
		const thousandths = (step: number): number => (nanoseconds / DURATION_STEPS[step].divisor) * 1000;
		while (at > SECONDS_STEP && Math.abs(thousandths(at) - Math.round(thousandths(at))) > 1e-6) {
			at -= 1;
		}
	}
	const step = DURATION_STEPS[at];
	return `${numberFormat(locale, rounding(decimals, 3)).format(nanoseconds / step.divisor)} ${step.suffix}`;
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

/** A unit that only labels the number, as the chart writes it after one. */
export function unitLabel(unit: Unit): string {
	// Own entries only: a panel can save a unit named "constructor".
	return Object.hasOwn(LABEL_UNITS, unit) ? LABEL_UNITS[unit] : unit;
}

/** Whether formatValue writes this unit out after the number, having no shorter form for it. */
export function isWrittenOut(unit: Unit): boolean {
	return !PLAIN_UNITS.has(unit) && !Object.hasOwn(TIME_UNITS, unit) && !Object.hasOwn(DATA_UNITS, unit) && unit !== "percent" && unit !== "%" && unit !== "percentunit";
}

const PLAIN_UNITS = new Set(["", "none", "short", "1", "{count}"]);

/**
 * The units this view converts between, by kind, each with what one of it is
 * worth in its kind's base unit. It is the SigNoz frontend's table (unitsMapping
 * in lib/getConvertedValue.ts, under both the SigNoz and the Grafana id of each
 * unit, at 2c2532a98a) with two changes. That table makes a rate per minute
 * worth 60 per second, so 60/min converts to 3,600/s; here 60/min is 1/s. And it
 * lacks fifteen units its own unit selector offers in these kinds, which are
 * added: the byte and bit rates from mega to peta, and requests per minute.
 */
const CONVERTIBLE: Record<string, Record<string, number>> = {
	"Data": { "By": 1, "EBy": 1e+18, "Ebit": 1.25e+17, "EiBy": 1.152921504606847e+18, "GBy": 1000000000, "Gbit": 125000000, "GiBy": 1073741824, "KiBy": 1024, "MBy": 1000000, "Mbit": 125000, "MiBy": 1048576, "PBy": 1000000000000000.0, "Pbit": 125000000000000, "PiBy": 1125899906842624.0, "TBy": 1000000000000, "Tbit": 125000000000, "TiBy": 1099511627776, "YBy": 1e+24, "Ybit": 1.25e+23, "YiBy": 1.2089258196146292e+24, "ZBy": 1e+21, "Zbit": 1.25e+20, "ZiBy": 1.1805916207174113e+21, "bit": 0.125, "bits": 0.125, "bytes": 1, "decbits": 0.125, "decbytes": 1, "decgbytes": 1000000000, "deckbytes": 1000, "decmbytes": 1000000, "decpbytes": 1000000000000000.0, "dectbytes": 1000000000000, "gbytes": 1073741824, "kBy": 1000, "kbit": 125, "kbytes": 1024, "mbytes": 1048576, "pbytes": 1125899906842624.0, "tbytes": 1099511627776 },
	"DataRate": { "Bps": 1, "By/s": 1, "EBy/s": 1e+18, "Ebit/s": 1.25e+17, "EiBy/s": 1.152921504606847e+18, "Eibit/s": 1.4411518807585587e+17, "GBs": 1000000000, "GBy/s": 1000000000, "Gbit/s": 125000000, "Gbits": 125000000, "GiBs": 1073741824, "GiBy/s": 1073741824, "Gibit/s": 134217728, "Gibits": 134217728, "KBs": 1000, "Kbits": 125, "KiBs": 1024, "KiBy/s": 1024, "Kibit/s": 128, "Kibits": 128, "MBs": 1000000, "MBy/s": 1000000, "Mbit/s": 125000, "Mbits": 125000, "MiBs": 1048576, "MiBy/s": 1048576, "Mibit/s": 131072, "Mibits": 131072, "PBs": 1000000000000000, "PBy/s": 1000000000000000, "Pbit/s": 125000000000000, "Pbits": 125000000000000, "PiBs": 1125899906842624, "PiBy/s": 1125899906842624, "Pibit/s": 140737488355328, "Pibits": 140737488355328, "TBs": 1000000000000, "TBy/s": 1000000000000, "Tbit/s": 125000000000, "Tbits": 125000000000, "TiBs": 1099511627776, "TiBy/s": 1099511627776, "Tibit/s": 137438953472, "Tibits": 137438953472, "YBy/s": 1e+24, "Ybit/s": 1.25e+23, "YiBy/s": 1.2089258196146292e+24, "Yibit/s": 1.5111572745182865e+23, "ZBy/s": 1e+21, "Zbit/s": 1.25e+20, "ZiBy/s": 1.1805916207174113e+21, "Zibit/s": 1.4757395258967641e+20, "binBps": 1, "binbps": 0.125, "bit/s": 0.125, "bps": 0.125, "kBy/s": 1000, "kbit/s": 125 },
	"Time": { "d": 86400000000000, "h": 3600000000000, "m": 60000000000, "min": 60000000000, "ms": 1000000, "ns": 1, "s": 1000000000, "us": 1000, "µs": 1000 },
	"Count": { "cpm": 1, "cps": 60, "{count}/min": 1, "{count}/s": 60 },
	"Operations": { "iops": 60, "opm": 1, "ops": 60, "reqpm": 1, "reqps": 60, "rpm": 1, "rps": 60, "wpm": 1, "wps": 60, "{iops}/s": 60, "{ops}/min": 1, "{ops}/s": 60, "{read}/min": 1, "{read}/s": 60, "{req}/min": 1, "{req}/s": 60, "{write}/min": 1, "{write}/s": 60 },
	"Miscellaneous": { "%": 1, "percent": 1, "percentunit": 100 },
	"Boolean": { "bool": 1, "bool_yes_no": 1, "{bool_yn}": 1, "{bool}": 1 },
};

function scaleOf(unit: Unit): { kind: string; scale: number } | null {
	for (const [kind, units] of Object.entries(CONVERTIBLE)) {
		if (Object.hasOwn(units, unit)) {
			return { kind, scale: units[unit] };
		}
	}
	return null;
}

/**
 * A value of one unit written in another unit of the same kind: 2 s in ms is
 * 2000. null when the table has no factor for one of the units or their kinds
 * differ. The arithmetic is the SigNoz frontend's, a multiplication and a
 * division in floating point, so the result can carry its tail: 0.07 as a
 * ratio is 7.000000000000001 percent, here as there.
 */
export function convertUnit(value: number, from: Unit, to: Unit): number | null {
	if (from === to) {
		return value;
	}
	const source = scaleOf(from);
	const target = scaleOf(to);
	if (!source || !target || source.kind !== target.kind) {
		return null;
	}
	if (source.scale === target.scale) {
		// Two ids of one unit.
		return value;
	}
	const scaled = (value * source.scale) / target.scale;
	// The product can pass what a number holds when the result does not: 1e300 PiBy is 1.024e303 TiBy.
	return Number.isFinite(scaled) || !Number.isFinite(value) ? scaled : value * (source.scale / target.scale);
}

/** Whether a unit leaves the number as it is, with nothing after it. */
export function isPlainUnit(unit: Unit): boolean {
	return PLAIN_UNITS.has(unit);
}

function formatData(value: number, unit: { base: 1000 | 1024; scale: number; suffix: string }, locale?: string, decimals?: Digits): string {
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
export function formatValue(value: number | null, unit: Unit, locale?: string, decimals?: Digits): string {
	if (value === null) {
		return "–";
	}
	if (isPlainUnit(unit)) {
		return formatNumber(value, locale, decimals);
	}
	if (Object.hasOwn(TIME_UNITS, unit)) {
		return formatDuration(value * TIME_UNITS[unit], locale, decimals);
	}
	if (Object.hasOwn(DATA_UNITS, unit)) {
		return formatData(value, DATA_UNITS[unit], locale, decimals);
	}
	if (unit === "percent" || unit === "%") {
		return `${formatNumber(value, locale, decimals)}%`;
	}
	if (unit === "percentunit") {
		return `${formatNumber(value * 100, locale, decimals)}%`;
	}
	return `${formatNumber(value, locale, decimals)} ${unitLabel(unit)}`;
}

/**
 * A number for the words about a threshold, in its unit: fifteen digits and
 * never compact, whatever the panel's rounding. Rounded the way a value is,
 * 0.25 reads 0 on a panel of no decimal places and 10,001 reads 10K. Two
 * numbers that differ past the fifteenth digit, or only after the unit is
 * scaled, still read alike.
 */
export function formatExact(value: number, unit: Unit, locale?: string): string {
	return formatValue(value, unit, locale, "exact");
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

/** The window a chart covers, for the line under its title: to the second when asked, else to the minute. */
export function formatWindow(startSeconds: number, endSeconds: number, where: Locale, seconds = false): string {
	const format = dateFormat(where, {
		month: "short",
		day: "numeric",
		hour: "2-digit",
		minute: "2-digit",
		second: seconds ? "2-digit" : undefined,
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
