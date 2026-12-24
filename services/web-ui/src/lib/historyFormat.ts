import type { TFunction } from 'i18next';
import type { HistoryFunction, HistoryTag } from '@/api/history';
import { toWall, type TrendPeriod } from '@/lib/trendPeriod';

/**
 * How the figures of the historian are written: numbers in the interface's
 * language with the tag's decimals, times on the plant's clock. What is
 * missing is a dash.
 */

export const MISSING = '–';

/** Of dates and numbers: the day always comes before the month. */
export const formatLocale = (lang: string | undefined) => (lang?.startsWith('it') ? 'it-IT' : 'en-GB');

type Look = Pick<HistoryTag, 'data_type' | 'unit'> & Partial<Pick<HistoryTag, 'decimals' | 'value_labels' | 'range_min' | 'line'>>;

export const isText = (tag: Pick<HistoryTag, 'data_type'>) => tag.data_type === 'STRING';

/** Its values are the names of something, not a quantity: an average of them says nothing. */
export const isState = (tag: Look) =>
    isText(tag) || tag.data_type === 'BOOL' || Object.keys(tag.value_labels ?? {}).length > 0;

/** Of a value as it was read: a whole number has no decimals, unless it was scaled. */
export function valueDecimals(tag: Look): number {
    const whole = tag.data_type === 'BOOL' || tag.data_type === 'INT' || tag.data_type === 'DINT';
    return whole && tag.range_min === undefined ? 0 : tag.decimals ?? 2;
}

export function formatNumber(v: number | null | undefined, decimals: number, lang: string): string {
    if (v === null || v === undefined || !Number.isFinite(v)) return MISSING;
    const rounded = Number(v.toFixed(Math.min(decimals, 20)));
    // -0,00 is not a number anybody measured.
    return (rounded === 0 ? 0 : v).toLocaleString(formatLocale(lang), { minimumFractionDigits: decimals, maximumFractionDigits: decimals });
}

/** A calculated figure: the tag's decimals, or as many as it takes to see two digits of a small one. */
export function formatDerived(v: number | null | undefined, decimals: number, lang: string): string {
    if (v === null || v === undefined || !Number.isFinite(v) || v === 0) return formatNumber(v, v === 0 ? 0 : decimals, lang);
    const needed = Math.min(8, 1 - Math.floor(Math.log10(Math.abs(v))));
    return formatNumber(v, Math.max(decimals, needed), lang);
}

/** A number and its unit, which are never parted at the end of a line. */
export const withUnit = (text: string, unit: string | undefined) => (unit && text !== MISSING ? `${text}\u00a0${unit}` : text);

/** The name of a state, or undefined where the tag gives it none. */
export const stateName = (v: number | null | undefined, tag: Look): string | undefined =>
    (v === null || v === undefined ? undefined : tag.value_labels?.[String(v)]);

/** A value as a person reads it: the text, the name of the state, or the number. The unit is left out. */
export function formatValue(v: number | null | undefined, tag: Look, lang: string, texts?: string[]): string {
    if (v === null || v === undefined) return MISSING;
    if (isText(tag)) return texts?.[v] ?? MISSING;
    return stateName(v, tag) ?? formatNumber(v, valueDecimals(tag), lang);
}

/**
 * A value calculated over an interval. What a state or a text cannot have (an
 * average of the numbers of its states says nothing) is a dash; the average of
 * a yes or no is the part of the time it was on.
 */
export function formatFunction(f: HistoryFunction, v: number | null | undefined, tag: Look, lang: string, texts?: string[]): string {
    if (v === null || v === undefined) return MISSING;
    switch (f) {
        case 'count': return formatNumber(v, 0, lang);
        case 'percent_good': return `${formatNumber(v, v === 0 || v === 100 ? 0 : 1, lang)}%`;
        case 'min': case 'max': return isText(tag) ? MISSING : formatValue(v, tag, lang);
        case 'first': case 'last': return formatValue(v, tag, lang, texts);
        case 'average': case 'sample_average':
            if (tag.data_type === 'BOOL') return formatNumber(v, 2, lang);
            break;
    }
    if (isState(tag)) return MISSING;
    // One number of decimals in a whole column. An average has some even where the values are whole.
    const calculated = f === 'average' || f === 'sample_average' || f === 'stddev' || f === 'integral';
    return formatNumber(f === 'integral' ? v * integralUnit(tag.unit, '').factor : v, calculated ? tag.decimals ?? 2 : valueDecimals(tag), lang);
}

const DAY = { it: 'g', en: 'd' };

/** A length of time in its two largest units: 3 g 4 h, 8 h 12 min, 45 s, 1,5 s, 120 ms. */
export function formatDuration(seconds: number | null | undefined, lang: string): string {
    if (seconds === null || seconds === undefined || !Number.isFinite(seconds)) return MISSING;
    const s = Math.abs(seconds);
    const sign = seconds < 0 ? '−' : '';
    if (s === 0) return '0 s';
    if (s < 0.9995) return `${sign}${Math.max(1, Math.round(s * 1000))} ms`;
    if (s < 59.95) return `${sign}${s.toLocaleString(formatLocale(lang), { maximumFractionDigits: s < 10 ? 1 : 0 })} s`;
    const day = DAY[lang.startsWith('it') ? 'it' : 'en'];
    const units: [number, string][] = [[86400, day], [3600, 'h'], [60, 'min'], [1, 's']];
    const i = units.findIndex(([n]) => s >= n - 0.5);
    // Rounded to the smaller of the two units before it is cut: never "1 h 60 min".
    const [small] = units[i + 1];
    const rounded = Math.round(s / small) * small;
    const j = units.findIndex(([n]) => rounded >= n);
    const [big, bigName] = units[j];
    const [rest, restName] = units[j + 1];
    const left = Math.round((rounded % big) / rest);
    return `${sign}${Math.floor(rounded / big)} ${bigName}${left ? ` ${left} ${restName}` : ''}`;
}

const formats = new Map<string, Intl.DateTimeFormat>();

function dateFormat(key: string, tz: string, lang: string, o: Intl.DateTimeFormatOptions): Intl.DateTimeFormat {
    const id = `${key}|${tz}|${lang}`;
    let f = formats.get(id);
    if (!f) {
        f = new Intl.DateTimeFormat(formatLocale(lang), { timeZone: tz, ...o });
        formats.set(id, f);
    }
    return f;
}

/** 24/12/2026 on the clock of tz. */
export const formatDay = (ms: number, tz: string, lang: string) =>
    dateFormat('day', tz, lang, { day: '2-digit', month: '2-digit', year: 'numeric' }).format(ms);

/** 2026-12-24, as an address, a date field or the name of a file wants it. */
export function isoDay(ms: number, tz: string): string {
    const { year, month, day } = toWall(ms, tz);
    return [String(year).padStart(4, '0'), String(month).padStart(2, '0'), String(day).padStart(2, '0')].join('-');
}

/** 06:00, 06:00:12 or 06:00:12,250. Left out, seconds are shown when there are any. */
export function formatClock(ms: number, tz: string, lang: string, precision?: 'minute' | 'second' | 'ms'): string {
    const p = precision ?? (ms % 60_000 === 0 ? 'minute' : 'second');
    return dateFormat(p, tz, lang, {
        hour: '2-digit', minute: '2-digit', hourCycle: 'h23',
        ...(p === 'minute' ? {} : { second: '2-digit' }), ...(p === 'ms' ? { fractionalSecondDigits: 3 } : {}),
    }).format(ms);
}

export const formatInstant = (ms: number | null | undefined, tz: string, lang: string, precision?: 'minute' | 'second' | 'ms') =>
    (ms === null || ms === undefined ? MISSING : `${formatDay(ms, tz, lang)} ${formatClock(ms, tz, lang, precision)}`);

type Translate = TFunction;

/** The seconds of a period's ends matter only when it is short: a zoom ends at any instant. */
const endsPrecision = (p: { from: number; to: number }) => (p.to - p.from < 3600e3 ? undefined : 'minute');

/** From when to when, in words; the date once when it is the same day. */
export function periodWords(p: { from: number; to: number }, tz: string, lang: string, t: Translate): string {
    const day = formatDay(p.from, tz, lang), precision = endsPrecision(p);
    const a = formatClock(p.from, tz, lang, precision), b = formatClock(p.to, tz, lang, precision);
    if (day === formatDay(p.to, tz, lang)) return t('historyTools.period.same_day', { day, from: a, to: b });
    return t('historyTools.period.from_to', { from: `${day} ${a}`, to: `${formatDay(p.to, tz, lang)} ${b}` });
}

export const browserZone = () => Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';

const wallAt = (ms: number, tz: string) => Object.values(toWall(ms, tz)).join();

/** The clocks of the plant and of whoever is looking show different times: the page says which one it shows. */
export const zoneDiffers = (tz: string, at: number, mine = browserZone()) => tz !== mine && wallAt(at, tz) !== wallAt(at, mine);

/**
 * What a value times hours is measured in. A rate per hour gives the quantity
 * (kW gives kWh, m³/h gives m³), one per minute or second the quantity 60 or
 * 3600 times over; anything else is "bar × ore".
 */
export function integralUnit(unit: string, hours: string): { unit: string; factor: number } {
    const u = unit.trim();
    if (!u) return { unit: hours, factor: 1 };
    if (/^[kMGmµ]?(W|VA|var|A)$/.test(u)) return { unit: `${u}h`, factor: 1 };
    const rate = /^(.+?)\s*\/\s*(h|ora|hr|min|m|s|sec)$/i.exec(u);
    // m/s and km/h are speeds: what they add up to is a distance, which is right too.
    if (rate) {
        const per = rate[2].toLowerCase();
        return { unit: rate[1], factor: per === 'min' || per === 'm' ? 60 : per.startsWith('s') ? 3600 : 1 };
    }
    return { unit: `${u}\u00a0×\u00a0${hours}`, factor: 1 };
}

const QUANTITY = /^([kMGT]?(Wh|varh|VAh|J|cal)|[NS]?m[c³3]|Smc|Nmc|[hdcm]?l|hl|litri|gal|[kM]?g|t|ton|pz|pcs|pezzi|pieces|n|nr|cicli|cycles|giri|imp|impulsi|h|ore)$/i;

/**
 * Whether a tag goes up as a counter does: its increase is a quantity
 * consumed or produced, not the sum of the small steps of a temperature.
 * By its unit, and without one by the figures: a counter climbs its range
 * once for each time it starts again, a measure many times over.
 */
export function looksLikeCounter(tag: Look, a: { increase: number | null; range: number | null; delta: number | null }): boolean {
    if (isState(tag) || a.increase === null) return false;
    const u = tag.unit.trim();
    if (u) return QUANTITY.test(u);
    return a.increase > 0 && a.range !== null && a.increase <= 4 * a.range && (a.delta ?? 0) >= 0;
}

/** A number as people type it, with a comma or a point; null when it is not one. */
export function readNumber(text: string): number | null {
    const s = text.trim().replace(/^−/, '-');
    return /^[+-]?(\d+([.,]\d*)?|[.,]\d+)$/.test(s) ? Number(s.replace(',', '.')) : null;
}

/** A period as it stands on a button: "Ultime 8 ore", "24/12/2026 06:00 – 14:00". */
export function periodLabel(p: TrendPeriod, tz: string, lang: string, t: Translate): string {
    if ('preset' in p) return t(`historyTools.period.preset.${p.preset}`);
    const day = formatDay(p.from, tz, lang), until = formatDay(p.to, tz, lang);
    const precision = endsPrecision(p);
    return `${day} ${formatClock(p.from, tz, lang, precision)} – ${until === day ? '' : `${until} `}${formatClock(p.to, tz, lang, precision)}`;
}
