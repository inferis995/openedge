// The Gantt's arithmetic, kept out of the components so it can be tested:
// a machine's working time (the same calendar the server schedules on),
// the time scale of each zoom, and the live validation of a move while it
// is dragged. The server checks every move again (with the setup matrix):
// this is what the planner sees while the bar moves.
import type { Conflict, PlanView, SchedOp, Span } from '@/api/scheduling';

export const HOUR = 3_600_000;

/** An ISO time as epoch milliseconds (0 when absent). */
export const ms = (iso?: string) => (iso ? Date.parse(iso) : 0);
export const MINUTE = 60_000;

/** A machine's working spans as epoch milliseconds, merged and in order. */
export class WorkCalendar {
    readonly spans: [number, number][];
    private readonly cum: number[];

    constructor(spans: Span[] | [number, number][]) {
        const list: [number, number][] = (spans as (Span | [number, number])[])
            .map((s) => (Array.isArray(s) ? s : [Date.parse(s.From), Date.parse(s.To)]) as [number, number])
            .filter(([a, b]) => b > a)
            .sort((x, y) => x[0] - y[0]);
        const merged: [number, number][] = [];
        for (const s of list) {
            const last = merged[merged.length - 1];
            if (last && s[0] <= last[1]) last[1] = Math.max(last[1], s[1]);
            else merged.push([s[0], s[1]]);
        }
        this.spans = merged;
        this.cum = [0];
        for (const [a, b] of merged) this.cum.push(this.cum[this.cum.length - 1] + (b - a));
    }

    /** The first span that ends after t. */
    private find(t: number): number {
        let lo = 0;
        let hi = this.spans.length;
        while (lo < hi) {
            const mid = (lo + hi) >> 1;
            if (this.spans[mid][1] > t) hi = mid;
            else lo = mid + 1;
        }
        return lo;
    }

    working(t: number): boolean {
        const i = this.find(t);
        return i < this.spans.length && t >= this.spans[i][0];
    }

    nextWorking(t: number): number | null {
        const i = this.find(t);
        if (i >= this.spans.length) return null;
        return t < this.spans[i][0] ? this.spans[i][0] : t;
    }

    private position(t: number): number {
        const i = this.find(t);
        if (i >= this.spans.length) return this.cum[this.spans.length];
        return this.cum[i] + Math.max(0, t - this.spans[i][0]);
    }

    /** When work of ms milliseconds started at start ends (time off skipped); null past the calendar. */
    addWork(start: number, ms: number): { start: number; end: number } | null {
        const s = this.nextWorking(start);
        if (s === null) return null;
        if (ms <= 0) return { start: s, end: s };
        const target = this.position(s) + ms;
        const n = this.spans.length;
        if (target > this.cum[n] + 1) return null;
        let lo = 0;
        let hi = n - 1;
        while (lo < hi) {
            const mid = (lo + hi) >> 1;
            if (this.cum[mid + 1] >= target - 0.5) hi = mid;
            else lo = mid + 1;
        }
        return { start: s, end: this.spans[lo][0] + (target - this.cum[lo]) };
    }

    /** The spans of [from, to) the machine does NOT work: drawn shaded. */
    offIn(from: number, to: number): [number, number][] {
        const out: [number, number][] = [];
        let cur = from;
        for (let i = this.find(from); i < this.spans.length && this.spans[i][0] < to; i++) {
            const [a, b] = this.spans[i];
            if (a > cur) out.push([cur, Math.min(a, to)]);
            cur = Math.max(cur, b);
        }
        if (cur < to) out.push([cur, to]);
        return out;
    }
}

export type Zoom = 'hour' | 'day' | 'week';

export const ZOOMS: Record<Zoom, { pxPerHour: number; snapMin: number; majorH: number; minorH: number }> = {
    // An hour is 64 px; moves snap to a quarter hour; days with hours under.
    hour: { pxPerHour: 64, snapMin: 15, majorH: 24, minorH: 1 },
    // A day is 144 px; moves snap to the hour; days with 6-hour marks.
    day: { pxPerHour: 6, snapMin: 60, majorH: 24, minorH: 6 },
    // A week is about 300 px; moves snap to 4 hours; weeks with days under.
    week: { pxPerHour: 1.8, snapMin: 240, majorH: 24 * 7, minorH: 24 },
};

export interface Scale {
    from: number;
    to: number;
    pxPerMs: number;
    x: (t: number) => number;
    t: (x: number) => number;
    width: number;
}

export function makeScale(from: number, to: number, zoom: Zoom): Scale {
    const pxPerMs = ZOOMS[zoom].pxPerHour / HOUR;
    return {
        from, to, pxPerMs,
        x: (t) => (t - from) * pxPerMs,
        t: (x) => from + x / pxPerMs,
        width: Math.max(0, (to - from) * pxPerMs),
    };
}

/** Rounds t to the zoom's step (in the browser's time zone, like the ticks). */
export function snap(t: number, zoom: Zoom): number {
    const step = ZOOMS[zoom].snapMin * MINUTE;
    const off = new Date(t).getTimezoneOffset() * MINUTE;
    return Math.round((t - off) / step) * step + off;
}

export interface Tick { t: number; label: string; major: boolean }

/** The ticks of [from, to) at the zoom: day (or week) starts and hours (or days) between, local time. */
export function ticks(from: number, to: number, zoom: Zoom, locale: string): Tick[] {
    const z = ZOOMS[zoom];
    const out: Tick[] = [];
    const d = new Date(from);
    d.setMinutes(0, 0, 0);
    if (z.minorH >= 24) d.setHours(0);
    else d.setHours(Math.floor(d.getHours() / z.minorH) * z.minorH);
    const dayFmt = new Intl.DateTimeFormat(locale, { weekday: 'short', day: '2-digit', month: 'short' });
    const hourFmt = new Intl.DateTimeFormat(locale, { hour: '2-digit', minute: '2-digit' });
    const dayOnly = new Intl.DateTimeFormat(locale, { weekday: 'narrow', day: '2-digit' });
    let guard = 0;
    while (d.getTime() < to && guard++ < 5000) {
        const t = d.getTime();
        const midnight = d.getHours() === 0;
        const major = zoom === 'week' ? midnight && d.getDay() === 1 : midnight;
        let label: string;
        if (zoom === 'week') label = major ? dayFmt.format(d) : dayOnly.format(d);
        else label = midnight ? dayFmt.format(d) : hourFmt.format(d);
        if (t >= from) out.push({ t, label, major });
        if (z.minorH >= 24) d.setDate(d.getDate() + z.minorH / 24);
        else d.setHours(d.getHours() + z.minorH);
    }
    return out;
}

/** A plan's view indexed for the Gantt. */
export interface PlanIndex {
    ops: Map<string, SchedOp>;
    calendars: Map<number, WorkCalendar>;
    byResource: Map<number, SchedOp[]>;
    stages: Map<number, number[]>; // order id → its stages in order
    byOrderStage: Map<string, SchedOp[]>; // `${order}:${stage}`
    orders: Map<number, PlanView['orders'][number]>;
}

export function indexPlan(v: PlanView): PlanIndex {
    const ops = new Map<string, SchedOp>();
    const byResource = new Map<number, SchedOp[]>();
    const stageSet = new Map<number, Set<number>>();
    const byOrderStage = new Map<string, SchedOp[]>();
    for (const o of v.ops) {
        ops.set(o.key, o);
        if (o.placed && o.resource !== undefined) {
            const list = byResource.get(o.resource) ?? [];
            list.push(o);
            byResource.set(o.resource, list);
        }
        const set = stageSet.get(o.order_id) ?? new Set<number>();
        set.add(o.stage);
        stageSet.set(o.order_id, set);
        const k = `${o.order_id}:${o.stage}`;
        byOrderStage.set(k, [...(byOrderStage.get(k) ?? []), o]);
    }
    for (const list of byResource.values()) list.sort((a, b) => ms(a.start) - ms(b.start) || a.key.localeCompare(b.key));
    const stages = new Map<number, number[]>();
    for (const [id, s] of stageSet) stages.set(id, [...s].sort((a, b) => a - b));
    const calendars = new Map<number, WorkCalendar>();
    for (const r of v.resources) calendars.set(r.id, new WorkCalendar(r.working));
    return { ops, calendars, byResource, stages, byOrderStage, orders: new Map(v.orders.map((o) => [o.id, o])) };
}

export interface LiveCheck {
    ok: boolean;
    start: number;
    end: number;
    conflicts: Conflict[];
}

const err = (kind: string, message: string, keys: string[] = []): Conflict => ({ kind, severity: 'error', keys, message });
const warn = (kind: string, message: string, keys: string[] = []): Conflict => ({ kind, severity: 'warning', keys, message });

/**
 * What moving op `key` to `resource` at `start` would conflict with, as the
 * server checks it: the machine can do it, works then, is free for the
 * whole operation; the previous stage (and its transfer time) is over, the
 * next stage starts after; not in the past. The message is a kind the page
 * translates.
 */
export function checkMove(v: PlanView, idx: PlanIndex, key: string, resource: number, start: number, now = Date.parse(v.now)): LiveCheck {
    const op = idx.ops.get(key);
    const conflicts: Conflict[] = [];
    if (!op) return { ok: false, start, end: start, conflicts: [err('unscheduled', 'unscheduled', [key])] };
    if (op.locked || op.status === 'completed' || op.status === 'running' || op.status === 'paused') {
        return { ok: false, start, end: start, conflicts: [err('locked', 'locked', [key])] };
    }
    if (!op.candidates.includes(resource)) {
        return { ok: false, start, end: start, conflicts: [err('resource', 'resource', [key])] };
    }
    const cal = idx.calendars.get(resource);
    if (start < now - MINUTE) conflicts.push(err('past', 'past'));
    if (!cal || !cal.working(start)) conflicts.push(err('calendar', 'calendar'));
    // The setup it had where it was, the standard elsewhere.
    const setup = resource === op.resource ? op.plan_setup_s : op.setup_s;
    const eff = (v.resources.find((r) => r.id === resource)?.efficiency_pct ?? 100) / 100;
    const workMs = (setup + op.run_s / (eff || 1)) * 1000;
    let end = start + workMs;
    const fit = cal?.addWork(start, workMs);
    if (fit) end = fit.end;
    else conflicts.push(err('horizon', 'horizon'));
    for (const other of idx.byResource.get(resource) ?? []) {
        if (other.key === key || !other.start || !other.end) continue;
        const a = Date.parse(other.start);
        const b = Date.parse(other.end);
        if (a < end && b > start) conflicts.push(err('capacity', 'capacity', [other.key]));
    }
    const stages = idx.stages.get(op.order_id) ?? [];
    const si = stages.indexOf(op.stage);
    if (si > 0) {
        for (const p of idx.byOrderStage.get(`${op.order_id}:${stages[si - 1]}`) ?? []) {
            const pEnd = p.status === 'completed' ? Date.parse(p.completed_at ?? v.now) : p.end ? Date.parse(p.end) : null;
            if (pEnd !== null && start < pEnd + op.transfer_s * 1000) conflicts.push(err('precedence', 'precedence', [p.key]));
        }
    }
    if (si >= 0 && si < stages.length - 1) {
        for (const n of idx.byOrderStage.get(`${op.order_id}:${stages[si + 1]}`) ?? []) {
            if (n.start && Date.parse(n.start) < end + n.transfer_s * 1000) conflicts.push(err('precedence', 'precedence_next', [n.key]));
        }
    }
    const order = idx.orders.get(op.order_id);
    if (order?.release_at && start < Date.parse(order.release_at)) conflicts.push(warn('release', 'release'));
    if (order?.due_at && end > Date.parse(order.due_at)) conflicts.push(warn('late', 'late'));
    // As the server says them: the operation moved first, then the others.
    const withKey = conflicts.map((c) => ({ ...c, keys: [key, ...(c.keys ?? [])] }));
    return { ok: !conflicts.some((c) => c.severity === 'error'), start, end, conflicts: withKey };
}

/** Twelve hues that stay apart in both themes, for orders. */
const HUES = [212, 152, 32, 280, 350, 190, 96, 256, 12, 172, 320, 52];

export function orderColor(id: number): string {
    const h = HUES[Math.abs(id * 7919) % HUES.length];
    return `hsl(${h} 62% 46%)`;
}

export const STATUS_COLORS: Record<string, string> = {
    pending: 'hsl(215 16% 52%)',
    ready: 'hsl(199 80% 42%)',
    running: 'hsl(142 64% 36%)',
    paused: 'hsl(38 92% 45%)',
    completed: 'hsl(215 14% 64%)',
    planned: 'hsl(215 16% 52%)',
    released: 'hsl(199 80% 42%)',
};

/** "2 h 05 min", "45 min" for a number of seconds. */
export function fmtDuration(s: number): string {
    const m = Math.round(s / 60);
    if (m < 60) return `${m} min`;
    const h = Math.floor(m / 60);
    const r = m % 60;
    return r ? `${h} h ${String(r).padStart(2, '0')} min` : `${h} h`;
}
