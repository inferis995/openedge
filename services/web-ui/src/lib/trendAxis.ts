import { formatLocale } from '@/lib/historyFormat';
import { fromWall, toWall, type Wall } from './trendPeriod';
import { formatClock, formatTick, isRepeatedHour, zoneOf } from './trendFormat';

/** Where the numbers of a scale and the times of the axis are written. Pure: the chart draws them. */

export interface Ticks {
    at: number[];
    step: number;
    /** A round part of the step: where the ends of a scale may be. */
    minor: number;
    decimals: number;
}

/** How far apart the numbers of a scale are, at least: closer in a low lane, where two of them say more than one. */
const roomOf = (px: number) => (px < 150 ? 24 : 40);
const MANTISSAS = [1, 2, 2.5, 5, 10];

/** Round values, as many as fit with minPx between one and the next. */
export function valueTicks(min: number, max: number, px: number, minPx = roomOf(px)): Ticks {
    const span = max - min;
    if (!(span > 0) || !Number.isFinite(span)) return { at: [], step: 0, minor: 0, decimals: 0 };
    const rough = span / Math.max(1, Math.floor(px / minPx));
    const mag = 10 ** Math.floor(Math.log10(rough));
    let i = MANTISSAS.findIndex(x => x * mag >= rough * (1 - 1e-9));
    if (i < 0) i = MANTISSAS.length - 1;
    let ticks = stepped(min, max, MANTISSAS[i], mag);
    // One or two numbers do not make a scale: closer, as long as they can be read.
    while (ticks.at.length < 3 && --i >= 0 && (MANTISSAS[i] * mag * px) / span >= TIGHT) ticks = stepped(min, max, MANTISSAS[i], mag);
    return ticks;
}

/** Closer than this, one number touches the next. */
const TIGHT = 18;

function stepped(min: number, max: number, m: number, mag: number): Ticks {
    const step = m * mag;
    const at: number[] = [];
    // By index, not by adding: 0.1 added thirty times is not 3.
    for (let k = Math.ceil(min / step - 1e-9); k * step <= max + step * 1e-9 && at.length < 100; k++) {
        at.push(Number((k * step).toPrecision(15)));
    }
    return {
        at, step, minor: m === 2 ? step / 4 : step / 5,
        decimals: Math.max(0, -Math.floor(Math.log10(step) + 1e-9) + (m === 2.5 ? 1 : 0)),
    };
}

export const tickLabels = (t: Ticks, lang: string): string[] => t.at.map(v => formatTick(v, t.decimals, lang));

export interface TimeTick {
    at: number;
    label: string;
    /** The first instant of a day (of a month, of a year): drawn stronger. */
    strong: boolean;
}
/** The second row of the axis: which day (month, year) a stretch is of. */
export interface TimeGroup { from: number; to: number; label: string }

type Step = { unit: 'ms' | 'hour' | 'day' | 'month'; n: number; approx: number; px: number };
const S = 1000, M = 60 * S, H = 60 * M, D = 24 * H;
const ms = (n: number, px: number): Step => ({ unit: 'ms', n, approx: n, px });
const STEPS: Step[] = [
    ...[1, 2, 5, 10, 20, 50, 100, 200, 500].map(n => ms(n, 108)),
    ...[1, 2, 5, 10, 15, 30].map(n => ms(n * S, 78)),
    ...[1, 2, 5, 10, 15, 30, 60].map(n => ms(n * M, 60)),
    ...[2, 3, 6, 12].map((n): Step => ({ unit: 'hour', n, approx: n * H, px: 60 })),
    ...[1, 2, 3, 7, 14].map((n): Step => ({ unit: 'day', n, approx: n * D, px: 62 })),
    ...[1, 2, 3, 6, 12].map((n): Step => ({ unit: 'month', n, approx: n * 30 * D, px: 54 })),
];

const midnight = (w: Pick<Wall, 'year' | 'month' | 'day'>, tz: string) => fromWall({ ...w, hour: 0, minute: 0, second: 0 }, tz);
const dayNumber = (w: Wall) => Math.round(Date.UTC(w.year, w.month - 1, w.day) / D);

function instants(step: Step, from: number, to: number, tz: string): number[] {
    const out: number[] = [];
    const add = (t: number) => { if (t >= from && t <= to && t !== out[out.length - 1]) out.push(t); };
    let w = toWall(from, tz);
    if (step.unit === 'month') {
        const first = w.year * 12 + w.month - 1;
        for (let m = first - (first % step.n); out.length < 200; m += step.n) {
            const t = midnight({ year: Math.floor(m / 12), month: (m % 12) + 1, day: 1 }, tz);
            if (t > to) break;
            add(t);
        }
        return out;
    }
    for (let guard = 0; guard < 4000; guard++) {
        const start = midnight(w, tz);
        const next = midnight({ ...w, day: w.day + 1 }, tz);
        if (start > to) break;
        if (step.unit === 'day') {
            // From a fixed Monday: weeks begin on Monday, two days are always the same two.
            if ((dayNumber(w) + 3) % step.n === 0) add(start);
        } else if (step.unit === 'hour') {
            for (let h = 0; h < 24; h += step.n) add(fromWall({ ...w, hour: h, minute: 0, second: 0 }, tz));
        } else {
            // On the instants themselves: the hour that comes twice has its marks twice.
            for (let t = start + Math.max(0, Math.ceil((from - start) / step.n)) * step.n; t < next && t <= to; t += step.n) add(t);
        }
        w = toWall(next, tz);
    }
    return out;
}

const names = new Map<string, Intl.DateTimeFormat>();
function name(t: number, tz: string, lang: string, o: Intl.DateTimeFormatOptions): string {
    const key = `${lang}|${tz}|${Object.entries(o).join()}`;
    let f = names.get(key);
    if (!f) names.set(key, f = new Intl.DateTimeFormat(formatLocale(lang), { timeZone: tz, ...o }));
    return f.format(t);
}

/** The marks of a window so many pixels wide, on the plant's clock. */
export function timeAxis(from: number, to: number, px: number, tz: string, lang: string, now = Date.now()): { ticks: TimeTick[]; groups: TimeGroup[] } {
    if (!(to > from) || px <= 0) return { ticks: [], groups: [] };
    const perPx = (to - from) / px;
    const step = STEPS.find(s => s.approx / perPx >= s.px) ?? { unit: 'month', n: 12 * Math.max(1, Math.ceil((54 * perPx) / (365 * D))), approx: 0, px: 54 };
    const at = instants(step, from, to, tz);
    const inDay = step.unit === 'ms' || step.unit === 'hour';
    const ticks = at.map((t): TimeTick => {
        const w = toWall(t, tz);
        if (inDay) {
            const fine = step.unit === 'ms' && step.n < S ? 'ms' : step.unit === 'ms' && step.n < M ? 'second' : 'minute';
            const strong = w.hour === 0 && w.minute === 0 && w.second === 0 && t % 1000 === 0;
            const twice = step.n >= M && isRepeatedHour(t, tz) ? ` ${zoneOf(t, tz, lang)}` : '';
            return { at: t, label: formatClock(t, tz, lang, fine) + twice, strong };
        }
        if (step.unit === 'day') return { at: t, label: name(t, tz, lang, { day: 'numeric', month: 'short' }), strong: w.day === 1 };
        if (step.n >= 12) return { at: t, label: String(w.year), strong: false };
        return { at: t, label: name(t, tz, lang, { month: 'short' }), strong: w.month === 1 };
    });
    if (step.unit === 'month' && step.n >= 12) return { ticks, groups: [] };
    return { ticks, groups: groupsOf(inDay ? 'day' : step.unit === 'day' ? 'month' : 'year', from, to, tz, lang, now) };
}

function groupsOf(by: 'day' | 'month' | 'year', from: number, to: number, tz: string, lang: string, now: number): TimeGroup[] {
    const out: TimeGroup[] = [];
    const thisYear = toWall(now, tz).year;
    for (let at = from; at < to && out.length < 400;) {
        const w = toWall(at, tz);
        const next = by === 'day' ? midnight({ ...w, day: w.day + 1 }, tz)
            : by === 'month' ? midnight({ ...w, month: w.month + 1, day: 1 }, tz) : midnight({ year: w.year + 1, month: 1, day: 1 }, tz);
        const label = by === 'year' ? String(w.year)
            : by === 'month' ? name(at, tz, lang, { month: 'long', year: 'numeric' })
                : name(at, tz, lang, { weekday: 'short', day: 'numeric', month: 'short', ...(w.year !== thisYear ? { year: 'numeric' as const } : {}) });
        out.push({ from: at, to: Math.min(next, to), label });
        at = next;
    }
    return out;
}
