import {
    emptyView, freeSlot, LAYERS, MAX_PENS, newPen, type Compare, type Layer, type PenView, type ScaleMode, type TrendLayout, type TrendTab, type TrendView,
} from './trendView';
import { followsNow, fromWall, ROLLING, shiftPeriod, toWall, type PeriodPreset, type RollingPreset, type TrendPeriod } from './trendPeriod';

/** What the trend page is showing, and the periods to go back to. */
export interface TrendState {
    view: TrendView;
    back: Stop[];
    forward: Stop[];
    /** What "live" goes back to: the last period that followed the clock. */
    resume: PeriodPreset;
    /** The user's own view, remembered; not one somebody else's link opened. */
    own: boolean;
}

/** A period that was on screen. */
type Stop = Pick<TrendView, 'period' | 'live'>;

export type TrendAction =
    | { type: 'open'; view: TrendView; own: boolean }
    /** From here on it is the user's. */
    | { type: 'keep' }
    | { type: 'add'; ids: number[] }
    | { type: 'remove'; ids: number[] }
    | { type: 'pen'; id: number; change: Partial<Omit<PenView, 'id'>> }
    | { type: 'move'; id: number; to: number }
    /** Chosen by name or by two dates: live when it can be. */
    | { type: 'period'; period: TrendPeriod }
    /** Zoomed or moved to by hand: it stands still. */
    | { type: 'look'; from: number; to: number }
    | { type: 'step'; by: -1 | 1; window: { from: number; to: number }; now: number; tz: string }
    | { type: 'back' } | { type: 'forward' }
    | { type: 'live'; on: boolean; window: { from: number; to: number } }
    | { type: 'compare'; mode: Compare }
    | { type: 'scale'; key: string; mode: ScaleMode | null }
    | { type: 'layout'; layout: TrendLayout }
    | { type: 'forecast'; on: boolean }
    | { type: 'layer'; layer: Layer; on: boolean }
    | { type: 'tab'; tab: TrendTab }
    | { type: 'xy'; xy: [number, number] | undefined };

/** The shortest window: ten readings of a tag read every millisecond. */
export const MIN_SPAN = 10;
export const MAX_SPAN = 20 * 366 * 86400e3;
const REMEMBERED = 50;

export const initialState = (view: TrendView = emptyView(), own = true): TrendState => ({
    view, own, back: [], forward: [], resume: 'preset' in view.period && followsNow(view.period) ? view.period.preset : '24h',
});

const same = (a: Stop, b: Stop) => a.live === b.live && JSON.stringify(a.period) === JSON.stringify(b.period);

function goTo(s: TrendState, next: Stop): TrendState {
    const { period, live } = s.view;
    if (same(s.view, next)) return s;
    return {
        ...s, view: { ...s.view, ...next },
        back: [...s.back.slice(1 - REMEMBERED), { period, live }],
        forward: [],
        resume: 'preset' in next.period && followsNow(next.period) ? next.period.preset : s.resume,
    };
}

const CALENDAR_STEPS: Partial<Record<PeriodPreset, [before?: PeriodPreset, after?: PeriodPreset]>> = {
    today: ['yesterday'], yesterday: [undefined, 'today'],
    week: ['lastweek'], lastweek: [undefined, 'week'],
    month: ['lastmonth'], lastmonth: [undefined, 'month'],
};

/** Whole months go to the one before and after, long as it is. */
function wholeMonths(w: { from: number; to: number }, by: number, tz: string): { from: number; to: number } | null {
    const a = toWall(w.from, tz), z = toWall(w.to, tz);
    const starts = (x: typeof a) => x.day === 1 && !x.hour && !x.minute && !x.second;
    const n = (z.year - a.year) * 12 + z.month - a.month;
    if (!starts(a) || !starts(z) || n < 1) return null;
    return { from: fromWall({ ...a, month: a.month + by * n }, tz), to: fromWall({ ...z, month: z.month + by * n }, tz) };
}

function step(s: TrendState, a: Extract<TrendAction, { type: 'step' }>): Stop {
    const { period } = s.view;
    const preset = 'preset' in period ? CALENDAR_STEPS[period.preset]?.[a.by < 0 ? 0 : 1] : undefined;
    if (preset) return { period: { preset }, live: followsNow({ preset }) };
    const months = wholeMonths(a.window, a.by, a.tz);
    const next = months && months.to <= a.now ? months : shiftPeriod(a.window, a.by, a.now, a.tz);
    const span = next.to - next.from;
    if (a.by > 0 && next.to >= a.now && Math.abs((ROLLING[s.resume as RollingPreset] ?? 0) - span) < 1000) {
        return { period: { preset: s.resume }, live: true };
    }
    return { period: next, live: false };
}

/** A window within what makes sense, never beyond the future of a forecast. */
export function bounded(from: number, to: number): { from: number; to: number } {
    const mid = (from + to) / 2;
    const span = Math.min(MAX_SPAN, Math.max(MIN_SPAN, to - from));
    if (span === to - from) return { from: Math.round(from), to: Math.round(to) };
    return { from: Math.round(mid - span / 2), to: Math.round(mid + span / 2) };
}

export function trendReducer(s: TrendState, a: TrendAction): TrendState {
    const set = (change: Partial<TrendView>): TrendState => ({ ...s, view: { ...s.view, ...change } });
    const { view } = s;
    switch (a.type) {
        case 'open': return { ...initialState(a.view, a.own), back: s.back };
        case 'keep': return { ...s, own: true };
        case 'add': {
            const pens = [...view.pens];
            for (const id of a.ids) {
                if (pens.length < MAX_PENS && !pens.some(p => p.id === id)) pens.push(newPen(id, freeSlot(pens)));
            }
            return pens.length === view.pens.length ? s : set({ pens });
        }
        case 'remove': {
            const pens = view.pens.filter(p => !a.ids.includes(p.id));
            if (pens.length === view.pens.length) return s;
            const scales = Object.fromEntries(Object.entries(view.scales).filter(([k]) => !a.ids.some(id => k === `#${id}`)));
            return set({ pens, scales, ...(view.xy && a.ids.some(id => view.xy?.includes(id)) ? { xy: undefined } : {}) });
        }
        case 'pen': return set({ pens: view.pens.map(p => (p.id === a.id ? { ...p, ...a.change } : p)) });
        case 'move': {
            const from = view.pens.findIndex(p => p.id === a.id);
            const to = Math.max(0, Math.min(view.pens.length - 1, a.to));
            if (from < 0 || from === to) return s;
            const pens = [...view.pens];
            pens.splice(to, 0, ...pens.splice(from, 1));
            return set({ pens });
        }
        case 'period': return goTo(s, { period: a.period, live: followsNow(a.period) });
        case 'look': return goTo(s, { period: bounded(a.from, a.to), live: false });
        case 'step': return goTo(s, step(s, a));
        case 'back': {
            const last = s.back[s.back.length - 1];
            if (!last) return s;
            return { ...s, view: { ...view, ...last }, back: s.back.slice(0, -1), forward: [{ period: view.period, live: view.live }, ...s.forward] };
        }
        case 'forward': {
            const [next, ...rest] = s.forward;
            if (!next) return s;
            return { ...s, view: { ...view, ...next }, back: [...s.back, { period: view.period, live: view.live }], forward: rest };
        }
        case 'live': {
            if (a.on === view.live) return s;
            // Stopped where it is: what is on screen does not move away while it is read.
            if (!a.on) return set({ live: false, period: bounded(a.window.from, a.window.to) });
            return set({ live: true, period: followsNow(view.period) ? view.period : { preset: s.resume } });
        }
        case 'compare': return set({ compare: a.mode });
        case 'scale': {
            const scales = { ...view.scales };
            if (a.mode === null) delete scales[a.key]; else scales[a.key] = a.mode;
            return set({ scales });
        }
        case 'layout': return set({ layout: a.layout });
        case 'forecast': return set({ forecast: a.on });
        case 'layer': return set({ show: LAYERS.filter(l => (l === a.layer ? a.on : view.show.includes(l))) });
        case 'tab': return set({ tab: a.tab });
        case 'xy': return set({ xy: a.xy });
    }
}

/** A window zoomed by a factor around an instant, which stays where it is on screen. */
export function zoomed(w: { from: number; to: number }, factor: number, around = (w.from + w.to) / 2): { from: number; to: number } {
    return bounded(around - (around - w.from) * factor, around + (w.to - around) * factor);
}
