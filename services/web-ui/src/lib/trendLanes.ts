import type { PenView, ScaleMode, TrendLayout } from './trendView';
import { valueTicks } from './trendAxis';

/**
 * How the chart is divided. A lane is a strip with its own scale; states have
 * a strip each, low, because there is nothing to read in its height.
 */
export interface LanePen extends Pick<PenView, 'id' | 'hidden' | 'own'> {
    unit: string;
    state: boolean;
}

export interface Lane {
    key: string;
    states: boolean;
    pens: number[];
    /** Of the numbers in it: one, or as many as are laid over each other. */
    scales: string[];
    top: number;
    height: number;
}

/** The line with the names, over what is drawn. */
export const LANE_HEAD = 20;
/** Under this the numbers of the scale do not fit: the chart gets longer and scrolls. */
export const LANE_MIN = 92;
export const STATE_LANE = 46;

/** Pens with the same key share a scale. */
export const scaleKey = (p: Pick<LanePen, 'id' | 'unit' | 'own'>, layout: TrendLayout): string =>
    (layout === 'pen' || p.own || !p.unit ? `#${p.id}` : p.unit);

export function laneLayout(pens: LanePen[], layout: TrendLayout, height: number): { lanes: Lane[]; total: number } {
    const lanes: Lane[] = [];
    for (const p of pens) {
        if (p.hidden) continue;
        const scale = scaleKey(p, layout);
        const key = p.state ? `=${p.id}` : layout === 'overlay' ? '*' : scale;
        const lane = lanes.find(l => l.key === key);
        if (!lane) lanes.push({ key, states: p.state, pens: [p.id], scales: p.state ? [] : [scale], top: 0, height: 0 });
        else {
            lane.pens.push(p.id);
            if (!lane.scales.includes(scale)) lane.scales.push(scale);
        }
    }
    const states = lanes.filter(l => l.states).length, curves = lanes.length - states;
    // Alone, states take the height there is, up to something sensible.
    const state = curves ? STATE_LANE : Math.max(STATE_LANE, Math.min(120, Math.floor(height / Math.max(1, states))));
    // Laid over each other the curves are what is looked at: the states scroll before they take half of the chart.
    const least = layout === 'overlay' ? Math.max(LANE_MIN, Math.floor(height / 2)) : LANE_MIN;
    const curve = curves ? Math.max(least, Math.floor((height - states * state) / curves)) : 0;
    let top = 0;
    for (const l of lanes) {
        l.top = top;
        l.height = l.states ? state : curve;
        top += l.height;
    }
    return { lanes, total: top };
}

export type Extent = [min: number, max: number];

export const widest = (list: (Extent | null)[]): Extent | null =>
    list.reduce((a, b) => (!a ? b : !b ? a : [Math.min(a[0], b[0]), Math.max(a[1], b[1])]), null);

/** The scale of some values: it begins and ends on a round part of a step, so that it stays put while they move and wastes little. */
export function scaleRange(mode: ScaleMode | undefined, values: Extent | null, tagRange: Extent | null, px: number): Extent {
    if (mode && typeof mode === 'object') return [mode.min, mode.max];
    if (mode === 'range' && tagRange) return tagRange;
    let [lo, hi] = values ?? [0, 1];
    if (mode === 'zero') { lo = Math.min(0, lo); hi = Math.max(0, hi); }
    if (hi - lo <= Math.max(Math.abs(lo), Math.abs(hi)) * 1e-9) {
        // One value only: in the middle, with something around it.
        const around = Math.abs(lo) * 0.05 || 1;
        if (mode !== 'zero' || lo === 0) { lo -= around; hi += around; }
    }
    const { minor: step } = valueTicks(lo, hi, Math.max(px, 60));
    const pad = (hi - lo) * 0.03;
    let down = Math.floor((lo - pad) / step + 1e-9) * step, up = Math.ceil((hi + pad) / step - 1e-9) * step;
    // What was never negative does not look as if it could be, and the other way round.
    if (lo >= 0 && down < 0) down = 0;
    if (hi <= 0 && up > 0) up = 0;
    return [Number(down.toPrecision(12)), Number(up.toPrecision(12))];
}

/** The scales written beside the chart: all of them, or the ones that fit, first the ones that matter. */
export function axesThatFit<T extends { scale: string; width: number }>(columns: T[], first: string | null, room: number): T[] {
    const order = [...columns].sort((a, b) => Number(b.scale === first) - Number(a.scale === first));
    const kept = new Set<string>();
    let used = 0;
    for (const c of order) {
        if (kept.size && used + c.width > room) continue;
        kept.add(c.scale);
        used += c.width;
    }
    return columns.filter(c => kept.has(c.scale));
}
