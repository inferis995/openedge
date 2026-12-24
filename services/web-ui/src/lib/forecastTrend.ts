import type { TagForecast } from '@/api/forecast';
import { lastAt } from './trendData';

/** The forecast of a tag as a curve: the median, between the 10th and the 90th percentile. */
export interface ForecastCurve { t: number[]; v: number[]; lo: number[]; hi: number[] }

/**
 * Only a forecast that beat repeating the last value on the known history is
 * drawn. One that did not is reported, never passed off as a good one.
 */
export const isDrawable = (fc: TagForecast | undefined): fc is TagForecast =>
    !!fc && fc.status === 'ok' && fc.points.some(p => p.q50 !== null);

/** It starts from the last real value, so that the curve goes on instead of floating next to it. */
export function forecastCurve(fc: TagForecast, last?: { time: number; value: number } | null): ForecastCurve {
    const out: ForecastCurve = { t: [], v: [], lo: [], hi: [] };
    const add = (t: number, v: number, lo: number, hi: number) => { out.t.push(t); out.v.push(v); out.lo.push(lo); out.hi.push(hi); };
    const first = fc.points.length ? Date.parse(fc.points[0].t) : NaN;
    if (last && last.time < first) add(last.time, last.value, last.value, last.value);
    for (const p of fc.points) {
        const t = Date.parse(p.t);
        if (Number.isFinite(t) && p.q50 !== null) add(t, p.q50, p.q10 ?? p.q50, p.q90 ?? p.q50);
    }
    return out;
}

/** The forecast at an instant, or null outside of it. */
export function forecastAt(f: ForecastCurve | undefined, x: number): { value: number; lo: number; hi: number } | null {
    if (!f || !f.t.length || x < f.t[0] || x > f.t[f.t.length - 1]) return null;
    const i = Math.min(lastAt(f.t, x), f.t.length - 2);
    if (i < 0) return { value: f.v[0], lo: f.lo[0], hi: f.hi[0] };
    const k = (x - f.t[i]) / (f.t[i + 1] - f.t[i]);
    const between = (a: number[]) => a[i] + (a[i + 1] - a[i]) * k;
    return { value: between(f.v), lo: between(f.lo), hi: between(f.hi) };
}

/** Where the furthest drawable forecast ends, in ms (0: none). */
export function forecastEnd(fcs: (TagForecast | undefined)[]): number {
    let end = 0;
    for (const fc of fcs) {
        if (!isDrawable(fc)) continue;
        for (const p of fc.points) {
            const t = Date.parse(p.t);
            if (p.q50 !== null && t > end) end = t;
        }
    }
    return end;
}
