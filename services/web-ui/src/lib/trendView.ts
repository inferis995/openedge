import type { Line } from '@/api/history';
import type { AnalysisView } from '@/components/trend/AnalysisPanel';
import { followsNow, isPreset, type TrendPeriod } from './trendPeriod';

/**
 * What a trend shows, as it is kept in the page's address, in the remembered
 * view and in the saved ones. The server accepts only these parameters
 * (internal/handlers/trend_views.go); every pen begins with the tag's id.
 */
export interface PenView {
    id: number;
    /** Which of the colours, in the order they were given out: over six, the same ones with another dash. */
    slot: number;
    hidden: boolean;
    width: 1 | 2 | 3;
    /** In place of the tag's own. */
    line?: Line;
    /** A scale of its own, apart from the pens with the same unit. */
    own: boolean;
    /** Its alarm thresholds as lines. */
    limits: boolean;
}

/** automatic when there is none; from zero; the tag's range; between two values. */
export type ScaleMode = 'zero' | 'range' | { min: number; max: number };
export type Compare = 'off' | 'prev' | '1d' | '7d' | '1mo' | '1y' | `${number}-${number}-${number}`;
export type TrendLayout = 'unit' | 'pen' | 'overlay';

export const LAYERS = ['limits', 'alarms', 'outages', 'notes'] as const;
export type Layer = (typeof LAYERS)[number];

export type TrendTab = 'pens' | AnalysisView | 'readings' | 'events';
export const ANALYSIS_TABS: AnalysisView[] = ['stats', 'distribution', 'states', 'limits', 'compare'];
const TABS: TrendTab[] = ['pens', ...ANALYSIS_TABS, 'readings', 'events'];

export interface TrendView {
    pens: PenView[];
    period: TrendPeriod;
    live: boolean;
    compare: Compare;
    /** By scale: a unit, or #id for a pen with a scale of its own. */
    scales: Record<string, ScaleMode>;
    layout: TrendLayout;
    forecast: boolean;
    show: Layer[];
    tab: TrendTab;
    xy?: [number, number];
}

/** The server answers for up to 50 tags at once; more than this nobody can read. */
export const MAX_PENS = 30;
export const PEN_COLORS = 6;

export const DEFAULT_SHOW: Layer[] = ['alarms', 'outages', 'notes'];

/** With nothing to show yet: a day, moving. An hour is most often empty for what reports every few hours. */
export const emptyView = (): TrendView => ({
    pens: [], period: { preset: '24h' }, live: true, compare: 'off', scales: {}, layout: 'unit', forecast: false, show: [...DEFAULT_SHOW], tab: 'pens',
});

/** The first colour no pen has. */
export function freeSlot(pens: Pick<PenView, 'slot'>[]): number {
    const used = new Set(pens.map(p => p.slot));
    let s = 0;
    while (used.has(s)) s++;
    return s;
}

/** The first place with a colour that no other pen has: the same colour twice gets another dash. */
export function slotOf(color: number, pen: Pick<PenView, 'id' | 'slot'>, all: Pick<PenView, 'id' | 'slot'>[]): number {
    if (pen.slot % PEN_COLORS === color) return pen.slot;
    let slot = color;
    while (all.some(p => p.id !== pen.id && p.slot === slot)) slot += PEN_COLORS;
    return slot;
}

export const newPen = (id: number, slot: number): PenView => ({ id, slot, hidden: false, width: 2, own: false, limits: false });

const isCompare = (s: string | null): s is Compare =>
    s === 'prev' || s === '1d' || s === '7d' || s === '1mo' || s === '1y' || isDay(s);
function isDay(s: string | null): boolean {
    if (!s || !/^\d{4}-\d{2}-\d{2}$/.test(s)) return false;
    const t = Date.parse(`${s}T00:00:00Z`);
    return Number.isFinite(t) && new Date(t).toISOString().startsWith(s);
}

function encodePen(p: PenView): string {
    const o = [`c${p.slot + 1}`];
    if (p.hidden) o.push('h');
    if (p.width !== 2) o.push(`w${p.width}`);
    if (p.line) o.push(p.line === 'step' ? 'ls' : 'll');
    if (p.own) o.push('o');
    if (p.limits) o.push('t');
    return `${p.id}~${o.join('.')}`;
}

function decodePens(s: string): PenView[] {
    const pens: PenView[] = [];
    for (const part of s.split(',')) {
        const [id, options = ''] = part.split('~');
        const n = Number(id);
        if (!/^\d+$/.test(id.trim()) || !Number.isSafeInteger(n) || n <= 0 || pens.some(p => p.id === n)) continue;
        const pen = newPen(n, -1);
        for (const o of options.split('.')) {
            const slot = /^c(\d{1,2})$/.exec(o);
            if (slot && Number(slot[1]) >= 1 && Number(slot[1]) <= MAX_PENS && !pens.some(p => p.slot === Number(slot[1]) - 1)) pen.slot = Number(slot[1]) - 1;
            else if (o === 'h') pen.hidden = true;
            else if (o === 'w1' || o === 'w3') pen.width = o === 'w1' ? 1 : 3;
            else if (o === 'ls' || o === 'll') pen.line = o === 'ls' ? 'step' : 'linear';
            else if (o === 'o') pen.own = true;
            else if (o === 't') pen.limits = true;
        }
        pens.push(pen);
        if (pens.length === MAX_PENS) break;
    }
    // A link names tags, not colours: each gets the first one nobody has.
    for (const p of pens) if (p.slot < 0) p.slot = freeSlot(pens);
    return pens;
}

const encodeScale = (m: ScaleMode) => (m === 'zero' ? 'z' : m === 'range' ? 'r' : `${m.min}~${m.max}`);

function decodeScales(s: string): Record<string, ScaleMode> {
    const out: Record<string, ScaleMode> = {};
    for (const part of s.split(',')) {
        const i = part.lastIndexOf(':');
        if (i <= 0) continue;
        let key: string;
        try { key = decodeURIComponent(part.slice(0, i)); } catch { continue; }
        const m = part.slice(i + 1);
        if (m === 'z') out[key] = 'zero';
        else if (m === 'r') out[key] = 'range';
        else {
            const [a, b, rest] = m.split('~');
            const min = Number(a), max = Number(b);
            if (a && b && rest === undefined && Number.isFinite(min) && Number.isFinite(max) && max > min) out[key] = { min, max };
        }
    }
    return out;
}

/** The view as an address query. Only what differs from the usual is written. */
export function encodeView(v: TrendView): string {
    const q = new URLSearchParams();
    if (v.pens.length) q.set('pens', v.pens.map(encodePen).join(','));
    if ('preset' in v.period) q.set('range', v.period.preset);
    else { q.set('from', new Date(v.period.from).toISOString()); q.set('to', new Date(v.period.to).toISOString()); }
    if (v.live) q.set('live', '1');
    if (v.compare !== 'off') q.set('cmp', v.compare);
    const y = Object.entries(v.scales).map(([k, m]) => `${encodeURIComponent(k)}:${encodeScale(m)}`);
    if (y.length) q.set('y', y.join(','));
    if (v.layout !== 'unit') q.set('lay', v.layout);
    if (v.forecast) q.set('fc', '1');
    if (v.show.length !== DEFAULT_SHOW.length || DEFAULT_SHOW.some(l => !v.show.includes(l))) {
        q.set('show', LAYERS.filter(l => v.show.includes(l)).join(',') || 'none');
    }
    if (v.tab !== 'pens') q.set('tab', v.tab);
    if (v.xy) q.set('xy', v.xy.join('~'));
    // These are allowed in an address, and a link stays readable.
    return q.toString().replace(/%2C/g, ',').replace(/%7E/g, '~').replace(/%3A/g, ':');
}

function decodePeriod(q: URLSearchParams, now: number): TrendPeriod {
    const preset = q.get('range');
    if (isPreset(preset)) return { preset };
    const from = Date.parse(q.get('from') ?? '');
    // Without an end: until now.
    const to = q.has('to') ? Date.parse(q.get('to') ?? '') : now;
    return Number.isFinite(from) && Number.isFinite(to) && to > from ? { from, to } : emptyView().period;
}

/** null when the address says nothing about a trend: then the remembered view is shown. */
export function decodeView(q: URLSearchParams, now = Date.now()): TrendView | null {
    if (!q.has('pens') && !q.has('range') && !q.has('from')) return null;
    const period = decodePeriod(q, now);
    const compare = q.get('cmp'), layout = q.get('lay'), show = q.get('show'), tab = q.get('tab') as TrendTab;
    const xy = (q.get('xy') ?? '').split('~').map(Number);
    return {
        pens: decodePens(q.get('pens') ?? ''),
        period,
        live: q.get('live') === '1' && followsNow(period),
        compare: isCompare(compare) ? compare : 'off',
        scales: decodeScales(q.get('y') ?? ''),
        layout: layout === 'pen' || layout === 'overlay' ? layout : 'unit',
        forecast: q.get('fc') === '1',
        show: show === null ? [...DEFAULT_SHOW] : LAYERS.filter(l => show.split(',').includes(l)),
        tab: TABS.includes(tab) ? tab : 'pens',
        ...(xy.length === 2 && xy.every(n => Number.isSafeInteger(n) && n > 0) ? { xy: [xy[0], xy[1]] as [number, number] } : {}),
    };
}

/**
 * The address of a trend of some tags, for a link from any other page.
 * period: a preset, or two instants (epoch ms, or what Date.parse reads); without
 * an end, until now. A preset that ends now is opened live.
 */
export function trendUrl({ pens, period = { preset: '24h' }, live = true, forecast = false, limits = false }: {
    pens: number[];
    period?: TrendPeriod | { from: number | string; to?: number | string | null };
    live?: boolean;
    forecast?: boolean;
    /** With the alarm thresholds of the tags. */
    limits?: boolean;
}): string {
    const at = (t: number | string) => (typeof t === 'number' ? t : Date.parse(t));
    let p: TrendPeriod;
    if ('preset' in period) p = period;
    else {
        const from = at(period.from), to = period.to == null ? Date.now() : at(period.to);
        p = to > from ? { from, to } : emptyView().period;
    }
    const slots: PenView[] = [];
    for (const id of [...new Set(pens)].slice(0, MAX_PENS)) slots.push({ ...newPen(id, slots.length), limits });
    return `/trend?${encodeView({ ...emptyView(), pens: slots, period: p, live: live && followsNow(p), forecast })}`;
}

/** Around something that lasted: with a fifth of its length before and after, a quarter of an hour at least. */
export function around(from: number, to: number | null, now = Date.now()): { from: number; to: number } {
    const end = to ?? now;
    const margin = Math.max((end - from) / 5, 15 * 60e3);
    return { from: from - margin, to: Math.min(now, end + margin) };
}

/** Where the last view of a user in an organization is kept: another one's never shows. */
export const viewKey = (org: number | null, user: number | undefined): string => `openedge.trend.view.${org ?? 0}.${user ?? 0}`;
