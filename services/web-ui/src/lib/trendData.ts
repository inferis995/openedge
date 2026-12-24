import type { HistoryAnswer, HistorySeries, HistoryTag, Line, Quality, Reading } from '@/api/history';

/**
 * What a pen draws. A tag has a value between its readings too: held, or
 * straight towards the next one, as the server counts it. The curve, the
 * tooltip, the pen table and the measuring cursors all ask here (eachSegment,
 * valueAt), so an instant has one value wherever it is read.
 */

/** Readings one after the other; no value: it was bad, or it is not known. */
export interface Readings {
    t: number[]; // epoch ms
    v: (number | null)[];
    q: Quality[];
}

/** Stretches of the window with what the server worked out for each. */
export interface Intervals {
    t: number[]; // beginnings
    to: number; // end of the last one
    v: (number | null)[];
    min: (number | null)[];
    max: (number | null)[];
    /** 30s, 5m, 1h: what one of them is. */
    every: string;
}

export interface Trace {
    tag: HistoryTag;
    line: Line;
    /** The window it was asked for. */
    from: number;
    to: number;
    intervals?: Intervals;
    /**
     * The readings, with the last one before the window and the first one
     * after it. With intervals, only those that came live after them.
     */
    r: Readings;
    /** Values of a STRING tag: v is an index in it. */
    texts: string[];
    /** Up to when the last value holds: nothing is known after it. */
    known: number;
    /** Readings without a value that nobody sent: contact was lost then. */
    lost?: number[];
}

/** A tag whose values are states: drawn as bands, not as a curve. */
export const isState = (tag: Pick<HistoryTag, 'data_type' | 'value_labels'>): boolean =>
    tag.data_type === 'STRING' || tag.data_type === 'BOOL' || (!!tag.value_labels && Object.keys(tag.value_labels).length > 0);

const push = (r: Readings, x: Reading) => {
    r.t.push(x.time);
    r.v.push(x.quality === 2 ? null : x.value);
    r.q.push(x.quality);
};

/** A tag's answer as a trace, with the line the pen was given. */
export function traceOf(s: HistorySeries, window: { start: number; end: number }, line?: Line): Trace {
    const r: Readings = { t: [], v: [], q: [] };
    const values = s.columns.value ?? [];
    const trace: Trace = {
        tag: s, line: line && s.data_type !== 'STRING' ? line : s.line, from: window.start, to: window.end, r,
        texts: s.texts ?? [], known: s.known_until ?? 0,
    };
    if (s.mode === 'interval') {
        trace.intervals = {
            t: s.times, v: values, min: s.columns.min ?? values, max: s.columns.max ?? values,
            to: Math.min(window.end, s.known_until ?? window.end), every: s.interval ?? '',
        };
        return trace;
    }
    if (s.before) push(r, s.before);
    for (let i = 0; i < s.times.length; i++) {
        push(r, { time: s.times[i], value: values[i] ?? null, quality: s.quality?.[i] ?? (values[i] == null ? 2 : 0) });
    }
    if (s.after) push(r, s.after);
    return trace;
}

/** Index of the last element at or before x, -1 when there is none. */
export function lastAt(a: number[], x: number): number {
    let lo = 0, hi = a.length;
    while (lo < hi) {
        const mid = (lo + hi) >> 1;
        if (a[mid] <= x) lo = mid + 1; else hi = mid;
    }
    return lo - 1;
}

/** A stretch with a value, going from v0 to v1. */
export type Segment = (t0: number, v0: number, t1: number, v1: number, uncertain: boolean, held: boolean) => void;

/**
 * Every stretch between readings with a usable value, cut to [from, to]. held:
 * after the last reading, up to when it is known to hold.
 */
export function eachSegment(tr: Trace, from: number, to: number, f: Segment): void {
    const { t, v, q } = tr.r;
    for (let i = Math.max(0, lastAt(t, from)); i < t.length && t[i] < to; i++) {
        const v0 = v[i];
        if (v0 === null) continue;
        const last = i === t.length - 1;
        const end = last ? tr.known : t[i + 1];
        const next = last ? null : v[i + 1];
        const straight = tr.line === 'linear' && next !== null;
        const uncertain = q[i] === 1 || (straight && q[i + 1] === 1);
        const a = Math.max(t[i], from), z = Math.min(end, to);
        if (z < a || end < from) continue;
        if (straight && end > t[i]) {
            const at = (x: number) => v0 + (next - v0) * ((x - t[i]) / (end - t[i]));
            f(a, at(a), z, at(z), uncertain, false);
        } else {
            f(a, v0, z, v0, uncertain, last);
        }
    }
}

/** Whether some of the readings on screen are doubtful. */
export function doubtsIn(tr: Trace, from: number, to: number): boolean {
    const { t, q } = tr.r;
    for (let i = Math.max(0, lastAt(t, from)); i < t.length && t[i] < to; i++) if (q[i] === 1) return true;
    return false;
}

/** The intervals with a value, cut to [from, to]: where one begins and ends. */
export function eachInterval(tr: Trace, from: number, to: number, f: (i: number, t0: number, t1: number) => void): void {
    const iv = tr.intervals;
    if (!iv) return;
    const end = intervalsEnd(tr);
    for (let i = Math.max(0, lastAt(iv.t, from)); i < iv.t.length && iv.t[i] < to; i++) {
        const t1 = Math.min(i + 1 < iv.t.length ? iv.t[i + 1] : end, to);
        const t0 = Math.max(iv.t[i], from);
        if (iv.v[i] !== null && t1 > t0) f(i, t0, t1);
    }
}

/** The last interval goes on to the first live reading, or to now. */
function intervalsEnd(tr: Trace): number {
    const iv = tr.intervals;
    if (!iv) return 0;
    return tr.r.t.length ? tr.r.t[0] : Math.max(iv.to, tr.known);
}

export type ValueAt = {
    value: number;
    quality: Quality;
    /** The reading it comes from: this instant, or before it. */
    at: number;
    /** Between two readings of a straight line. */
    between: boolean;
    /** Of an interval: it lasts from `at` to `until`, and this is what was in it. */
    until?: number;
    min?: number | null;
    max?: number | null;
} | {
    value: null;
    /** bad: nothing usable was read; none: not recorded (yet); after: nobody knows. */
    why: 'bad' | 'none' | 'after';
};

/** The value at an instant, or why there is none. */
export function valueAt(tr: Trace | undefined, x: number): ValueAt {
    if (!tr) return { value: null, why: 'none' };
    const { t, v, q } = tr.r;
    const i = lastAt(t, x);
    if (i < 0) return intervalAt(tr, x);
    const v0 = v[i];
    if (v0 === null) return { value: null, why: 'bad' };
    if (i === t.length - 1) {
        return x <= Math.max(tr.known, t[i]) ? { value: v0, quality: q[i], at: t[i], between: false } : { value: null, why: 'after' };
    }
    const next = v[i + 1];
    if (tr.line === 'linear' && next !== null && x > t[i]) {
        const value = v0 + (next - v0) * ((x - t[i]) / (t[i + 1] - t[i]));
        return { value, quality: q[i] === 1 || q[i + 1] === 1 ? 1 : 0, at: t[i], between: true };
    }
    return { value: v0, quality: q[i], at: t[i], between: false };
}

function intervalAt(tr: Trace, x: number): ValueAt {
    const iv = tr.intervals;
    if (!iv || !iv.t.length || x < iv.t[0]) return { value: null, why: tr.known && x > tr.known ? 'after' : 'none' };
    const end = intervalsEnd(tr);
    if (x > end) return { value: null, why: 'after' };
    const i = lastAt(iv.t, x);
    const value = iv.v[i];
    if (value === null) return { value: null, why: 'bad' };
    return {
        value, quality: 0, at: iv.t[i], until: i + 1 < iv.t.length ? iv.t[i + 1] : end, between: false, min: iv.min[i], max: iv.max[i],
    };
}

/** The latest instant something is known of, up to now: where contact was lost, just before it. */
export function knownUntil(tr: Trace, now: number): number {
    const { t } = tr.r;
    const last = t.length ? t[t.length - 1] : 0;
    return tr.lost?.includes(last) ? Math.min(now, last - 1) : Math.min(now, Math.max(tr.known, last));
}

export type Span = [from: number, to: number];

/** Where in [from, to] nothing usable is known, up to now. */
export function gapsOf(tr: Trace, from: number, to: number): Span[] {
    const out: Span[] = [];
    let at = from;
    const seen = (t0: number, t1: number) => {
        if (t0 > at) out.push([at, t0]);
        at = Math.max(at, t1);
    };
    eachInterval(tr, from, to, (_i, t0, t1) => seen(t0, t1));
    eachSegment(tr, from, to, (t0, _v0, t1) => seen(t0, t1));
    const end = Math.min(to, tr.known || to);
    if (end > at) out.push([at, end]);
    return out;
}

/** What is in every one of the lists: where no pen of a lane has a value. */
export function common(lists: Span[][]): Span[] {
    if (!lists.length) return [];
    return lists.reduce((a, b) => {
        const out: Span[] = [];
        for (let i = 0, j = 0; i < a.length && j < b.length;) {
            const lo = Math.max(a[i][0], b[j][0]), hi = Math.min(a[i][1], b[j][1]);
            if (hi > lo) out.push([lo, hi]);
            if (a[i][1] < b[j][1]) i++; else j++;
        }
        return out;
    });
}

/** The smallest and largest value in [from, to], spikes inside the intervals included. */
export function extentOf(tr: Trace, from: number, to: number): [number, number] | null {
    let lo = Infinity, hi = -Infinity;
    const see = (v: number | null) => {
        if (v === null) return;
        if (v < lo) lo = v;
        if (v > hi) hi = v;
    };
    const iv = tr.intervals;
    if (iv) eachInterval(tr, from, to, i => { see(iv.min[i]); see(iv.max[i]); see(iv.v[i]); });
    eachSegment(tr, from, to, (_t0, v0, _t1, v1) => { see(v0); see(v1); });
    return lo <= hi ? [lo, hi] : null;
}

/** A state that lasted. mixed: in this stretch it changed more often than can be drawn. */
export interface StateSpan { t0: number; t1: number; value: number; mixed: boolean; uncertain: boolean }

export function statesOf(tr: Trace, from: number, to: number): StateSpan[] {
    const out: StateSpan[] = [];
    const add = (t0: number, t1: number, value: number, mixed: boolean, uncertain: boolean) => {
        const p = out[out.length - 1];
        if (p && p.t1 === t0 && p.mixed === mixed && p.uncertain === uncertain && (mixed || p.value === value)) p.t1 = t1;
        else out.push({ t0, t1, value, mixed, uncertain });
    };
    const iv = tr.intervals;
    if (iv) {
        eachInterval(tr, from, to, (i, t0, t1) => {
            add(t0, t1, iv.v[i] as number, iv.min[i] !== iv.max[i], false);
        });
    }
    eachSegment(tr, from, to, (t0, v0, t1, _v1, uncertain) => { if (t1 > t0) add(t0, t1, v0, false, uncertain); });
    return out;
}

/** The readings in [from, to] that were really taken: where a dot goes. */
export function readingsIn(tr: Trace, from: number, to: number): [first: number, last: number] {
    const { t } = tr.r;
    return [lastAt(t, from - 0.5) + 1, lastAt(t, to)];
}

/** Doubtful readings are drawn dashed; the legend says so. */
export const hasUncertain = (tr: Trace, from: number, to: number): boolean => {
    const [a, z] = readingsIn(tr, from, to);
    for (let i = Math.max(0, a - 1); i <= z; i++) if (tr.r.q[i] === 1) return true;
    return false;
};

/** The last reading there is, for "last read at". Unknown with intervals only. */
export function lastReading(tr: Trace | undefined): { time: number; value: number } | null {
    if (!tr) return null;
    const { t, v } = tr.r;
    for (let i = t.length - 1; i >= 0; i--) {
        const value = v[i];
        if (value !== null) return { time: t[i], value };
    }
    return null;
}

// ── Live ─────────────────────────────────────────────────────────────────────

/** Readings kept for a pen while the server cannot be asked again. */
export const MAX_LIVE = 50_000;
/** Readings this recent may not be written yet when the server answers. */
const NOT_YET_WRITTEN = 10_000;

/** A value of the realtime channel as a reading, or null when it is not one. */
export function liveReading(u: { value: unknown; timestamp: number; quality: number }, tr: Pick<Trace, 'tag' | 'texts'>): Reading | null {
    const time = u.timestamp < 1e11 ? u.timestamp * 1000 : u.timestamp;
    if (!Number.isFinite(time) || time <= 0) return null;
    const quality: Quality = u.quality === 0 || u.quality === 192 ? 0 : u.quality === 1 || u.quality === 64 ? 1 : 2;
    if (quality === 2 || u.value === null || u.value === undefined) return { time, value: null, quality: 2 };
    if (tr.tag.data_type === 'STRING') {
        const text = String(u.value);
        let i = tr.texts.indexOf(text);
        if (i < 0) i = tr.texts.push(text) - 1;
        return { time, value: i, quality };
    }
    const value = typeof u.value === 'boolean' ? Number(u.value) : u.value === '' ? NaN : Number(u.value);
    return Number.isFinite(value) ? { time, value, quality } : null;
}

/** Adds what just came. A reading older than the last one is history: the next answer brings it. */
export function append(tr: Trace, x: Reading): boolean {
    const { r } = tr;
    if (r.t.length ? x.time <= r.t[r.t.length - 1] : !!tr.intervals?.t.length && x.time <= tr.intervals.t[tr.intervals.t.length - 1]) return false;
    push(r, x);
    if (r.t.length > MAX_LIVE) {
        const drop = r.t.length - Math.floor(MAX_LIVE * 0.9);
        r.t.splice(0, drop); r.v.splice(0, drop); r.q.splice(0, drop);
    }
    return true;
}

/**
 * Contact was lost at an instant: what follows is not known until it is asked
 * for again. Without this the next value would be joined to the last one by a
 * line over the time nobody listened.
 */
export function lostContact(tr: Trace, at: number): void {
    const { t, v } = tr.r;
    const n = t.length;
    if (n && (v[n - 1] === null || t[n - 1] > at)) return;
    const time = Math.max(at, n ? t[n - 1] + 1 : at);
    push(tr.r, { time, value: null, quality: 2 });
    (tr.lost ??= []).push(time);
}

/** A new answer takes the place of a trace; the readings it is too early for stay. */
export function renewed(fresh: Trace, old: Trace | undefined, now: number): Trace {
    if (!old || old.tag.id !== fresh.tag.id) return fresh;
    const { t, v, q } = old.r;
    const newest = fresh.r.t.length ? fresh.r.t[fresh.r.t.length - 1] : -Infinity;
    // Of a tag that is not stored there is only what came live.
    const from = fresh.tag.historize ? Math.max(newest, now - NOT_YET_WRITTEN) : newest;
    const texts = fresh.tag.data_type === 'STRING';
    for (let i = lastAt(t, from) + 1; i < t.length; i++) {
        if (old.lost?.includes(t[i])) continue; // it was asked for again
        let value = v[i];
        if (value !== null && texts) {
            const text = old.texts[value];
            const at = fresh.texts.indexOf(text);
            value = at >= 0 ? at : fresh.texts.push(text) - 1;
        }
        push(fresh.r, { time: t[i], value, quality: q[i] });
    }
    return fresh;
}

/** The answers of one question, put together: pens with a line of their own are asked apart. */
export function joined(answers: HistoryAnswer[]): HistoryAnswer {
    const [first] = answers;
    return answers.length === 1 ? first : { ...first, series: answers.flatMap(a => a.series) };
}

/**
 * The trace of another period laid over this one. Where the clocks went back
 * the hour that came twice is taken once: time only goes forward on an axis.
 */
export function laidOver(tr: Trace, place: (t: number) => number): Trace {
    const keep = (t: number[]) => {
        const at: number[] = [], from: number[] = [];
        t.forEach((x, i) => {
            const y = place(x);
            if (!at.length || y > at[at.length - 1]) { at.push(y); from.push(i); }
        });
        return { at, of: <T>(a: T[]) => from.map(i => a[i]) };
    };
    const r = keep(tr.r.t), iv = tr.intervals && keep(tr.intervals.t);
    return {
        ...tr, from: place(tr.from), to: place(tr.to), known: place(tr.known),
        r: { t: r.at, v: r.of(tr.r.v), q: r.of(tr.r.q) },
        intervals: tr.intervals && iv && {
            ...tr.intervals, t: iv.at, v: iv.of(tr.intervals.v), min: iv.of(tr.intervals.min), max: iv.of(tr.intervals.max), to: place(tr.intervals.to),
        },
    };
}
