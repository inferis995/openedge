import { formatLocale } from '@/lib/historyFormat';
import type { HistoryTag } from '@/api/history';
import { fromWall, toWall } from './trendPeriod';

/** Numbers and times of the trend, in the interface's language and on the plant's clock. */

const cached = <A extends unknown[], T>(make: (...a: A) => T) => {
    const seen = new Map<string, T>();
    return (...a: A): T => {
        const key = a.join('|');
        let x = seen.get(key);
        if (x === undefined) seen.set(key, x = make(...a));
        return x;
    };
};

const fixed = cached((lang: string, decimals: number) =>
    new Intl.NumberFormat(lang, { minimumFractionDigits: decimals, maximumFractionDigits: decimals }));
const significant = cached((lang: string, digits: number) => new Intl.NumberFormat(lang, { maximumSignificantDigits: digits }));

export const NONE = '–';

/** With the tag's decimals; a value they would show as zero, with the figures it has. */
export function formatValue(v: number | null | undefined, decimals: number, lang: string): string {
    if (v === null || v === undefined || !Number.isFinite(v)) return NONE;
    const d = Math.min(10, Math.max(0, decimals));
    if (v !== 0 && Math.abs(v) < 0.5 * 10 ** -d) return significant(lang, 2).format(v);
    return fixed(lang, d).format(v === 0 ? 0 : v); // zero has no sign
}

/** How fast it goes: three figures at least, because the tag's decimals are those of its value and not of how it moves. */
export function formatRate(v: number, decimals: number, lang: string): string {
    const needed = v === 0 ? 0 : 2 - Math.floor(Math.log10(Math.abs(v)));
    return formatValue(v, Math.max(decimals, needed), lang);
}

/** A number of the scale: as many decimals as the step between two of them needs. */
export const formatTick = (v: number, decimals: number, lang: string): string =>
    fixed(lang, Math.min(15, decimals)).format(v === 0 ? 0 : v);

/** What is typed, with a decimal comma or a point; null when it is not a number. */
export function parseNumber(s: string): number | null {
    let x = s.trim().replace(/[\s\u00a0\u202f']/g, '');
    const comma = x.lastIndexOf(','), point = x.lastIndexOf('.');
    // The last of the two is the decimal one; the other separates thousands.
    if (comma >= 0 && point >= 0) x = comma > point ? x.replace(/\./g, '').replace(',', '.') : x.replace(/,/g, '');
    else x = x.replace(',', '.');
    return /^[+-]?(\d+\.?\d*|\.\d+)(e[+-]?\d+)?$/i.test(x) ? Number(x) : null;
}

export interface Words { yes: string; no: string }

/** The name of a state, or its number when it has none. */
export function stateName(tag: Pick<HistoryTag, 'data_type' | 'value_labels' | 'decimals'>, v: number, texts: string[], words: Words, lang: string): string {
    if (tag.data_type === 'STRING') return texts[v] ?? NONE;
    const label = tag.value_labels?.[String(v)];
    if (label) return label;
    if (tag.data_type === 'BOOL') return v ? words.yes : words.no;
    return formatValue(v, Number.isInteger(v) ? 0 : tag.decimals, lang);
}

export type Fine = 'minute' | 'second' | 'ms';

const clock = cached((lang: string, tz: string, date: string, fine: string) => new Intl.DateTimeFormat(formatLocale(lang), {
    timeZone: tz, hourCycle: 'h23',
    ...(date !== 'none' ? { day: '2-digit', month: '2-digit' } as const : {}),
    ...(date === 'year' ? { year: 'numeric' } as const : {}),
    ...(fine !== 'none' ? { hour: '2-digit', minute: '2-digit' } as const : {}),
    ...(fine === 'second' || fine === 'ms' ? { second: '2-digit' } as const : {}),
    ...(fine === 'ms' ? { fractionalSecondDigits: 3 } as const : {}),
}));
const zoneName = cached((lang: string, tz: string) => new Intl.DateTimeFormat(formatLocale(lang), { timeZone: tz, timeZoneName: 'short' }));

/** The clocks go back and show this hour twice: which of the two it is must be said. */
export function isRepeatedHour(ms: number, tz: string): boolean {
    const w = toWall(ms, tz);
    const first = fromWall(w, tz);
    if (Math.abs(first - Math.floor(ms / 1000) * 1000) > 1000) return true; // the second time round
    const later = toWall(ms + 3600e3, tz);
    return later.hour === w.hour && later.minute === w.minute;
}

export const zoneOf = (ms: number, tz: string, lang: string): string =>
    zoneName(lang, tz).formatToParts(ms).find(p => p.type === 'timeZoneName')?.value ?? tz;

/** "24/12, 06:10:32"; with the year when it is not this one. */
export function formatInstant(ms: number, tz: string, lang: string, fine: Fine = 'second', now = Date.now()): string {
    const year = toWall(ms, tz).year !== toWall(now, tz).year;
    const s = clock(lang, tz, year ? 'year' : 'day', fine).format(ms);
    return isRepeatedHour(ms, tz) ? `${s} ${zoneOf(ms, tz, lang)}` : s;
}

export const formatClock = (ms: number, tz: string, lang: string, fine: Fine): string => clock(lang, tz, 'none', fine).format(ms);

/** "24/12 00:10 – 06:10": both dates when they differ. */
export function formatWindow(from: number, to: number, tz: string, lang: string, now = Date.now()): string {
    const span = to - from;
    const fine: Fine = span < 10_000 ? 'ms' : span < 600e3 ? 'second' : 'minute';
    const a = toWall(from, tz), z = toWall(to, tz);
    const same = a.year === z.year && a.month === z.month && a.day === z.day;
    return `${formatInstant(from, tz, lang, fine, now)} – ${same ? formatClock(to, tz, lang, fine) : formatInstant(to, tz, lang, fine, now)}`;
}

const unit = cached((lang: string, u: string) => new Intl.NumberFormat(lang, { style: 'unit', unit: u, unitDisplay: 'short', maximumFractionDigits: 0 }));

/** "2 g 3 h", "1 h 30 min", "45 s", "120 ms": the two largest parts. */
export function formatSpan(ms: number, lang: string): string {
    let rest = Math.round(Math.abs(ms));
    const out: string[] = [];
    for (const [u, size] of [['day', 86400e3], ['hour', 3600e3], ['minute', 60e3], ['second', 1000], ['millisecond', 1]] as const) {
        const n = Math.floor(rest / size);
        rest -= n * size;
        if (n || (u === 'millisecond' && !out.length)) out.push(unit(lang, u).format(n));
        if (out.length === 2 || (out.length && u === 'second' && Math.abs(ms) >= 10_000)) break;
    }
    return out.join(' ');
}

const PARTS: Record<string, number> = { ms: 1, s: 1000, m: 60e3, h: 3600e3, d: 86400e3, w: 7 * 86400e3 };
const months = cached((lang: string, n: number) => new Intl.NumberFormat(lang, { style: 'unit', unit: 'month', unitDisplay: 'long' }).format(n));

/** An interval as the server writes it (500ms, 2m, 1h, 1mo), in words. */
export function formatInterval(every: string, lang: string): string {
    const m = /^(\d+)(ms|mo|[smhdw])$/.exec(every);
    if (!m) return every;
    return m[2] === 'mo' ? months(lang, Number(m[1])) : formatSpan(Number(m[1]) * PARTS[m[2]], lang);
}

/** How finely an instant of a window is told: to the ms when the window is short or the readings are close. */
export const fineness = (span: number, apart = Infinity): Fine => (span < 120e3 || apart < 1000 ? 'ms' : span < 2 * 86400e3 ? 'second' : 'minute');

const two = (n: number) => String(n).padStart(2, '0');
/** An instant on the plant's clock, as a datetime field wants it. */
export function toField(ms: number, tz: string): string {
    const w = toWall(ms, tz);
    return `${w.year}-${two(w.month)}-${two(w.day)}T${two(w.hour)}:${two(w.minute)}:${two(w.second)}`;
}
export function fromField(s: string, tz: string): number | null {
    const m = /^(\d{4,})-(\d\d)-(\d\d)T(\d\d):(\d\d)(?::(\d\d))?/.exec(s);
    if (!m) return null;
    const [year, month, day, hour, minute, second] = m.slice(1).map(x => Number(x ?? 0));
    return fromWall({ year, month, day, hour, minute, second }, tz);
}
