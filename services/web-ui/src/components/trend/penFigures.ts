import type { HistoryAnalysis } from '@/api/history';
import { isState, valueAt } from '@/lib/trendData';
import { formatRate, formatValue, NONE } from '@/lib/trendFormat';
import { scaleKey } from '@/lib/trendLanes';
import { penText } from './chart/reading';
import type { ChartPen, Scene, SceneScale } from './chart/scene';
import type { PenTableProps } from './PenTable';

/** The scale a pen was last drawn on. */
export const drawnScale = (scene: Scene | null, id: number): SceneScale | undefined => scene?.lanes.flatMap(l => l.ranges).find(r => r.pens.includes(id));

/** Its ends are on parts of its step, or typed: they may need more figures than its numbers. */
export function scaleText(s: SceneScale | undefined, lang: string): string {
    if (!s?.ticks.at.length) return NONE;
    let d = s.ticks.decimals;
    while (d < s.ticks.decimals + 3 && (Number(s.min.toFixed(d)) !== s.min || Number(s.max.toFixed(d)) !== s.max)) d++;
    return `${formatValue(s.min, d, lang)} – ${formatValue(s.max, d, lang)}`;
}

/** What is written about a pen, in the table on a desk and on the cards of a phone. */
export function penFigures(p: PenTableProps, pen: ChartPen) {
    const { spec, stats } = p, { lang } = spec, d = pen.tag.decimals;
    const state = isState(pen.tag);
    const s = stats?.get(pen.id), o = p.otherStats?.get(pen.id);
    const number = (v: number | null | undefined) => (state ? NONE : v === undefined && !p.statsError ? '…' : formatValue(v, d, lang));
    const all = (x: HistoryAnalysis | undefined) => ({ min: number(x?.min), average: number(x?.average), max: number(x?.max) });
    const own: [number, number] | null = pen.tag.range_min !== undefined && pen.tag.range_max !== undefined ? [pen.tag.range_min, pen.tag.range_max] : null;
    const keyOf = (x: ChartPen) => scaleKey({ id: x.id, unit: x.tag.unit, own: x.own }, spec.layout), key = keyOf(pen);
    return {
        state, own, key, window: all(s), other: o && all(o),
        /** Another pen is on the same scale. */
        shares: spec.pens.some(x => x.id !== pen.id && !x.hidden && !isState(x.tag) && keyOf(x) === key),
    };
}

const HOUR = 3600e3;

/** At the two measuring cursors: the values, how much it went from one to the other, how fast, and the server's average between them. */
export function measured({ stage, spec, measure: { a, b }, between, betweenError }: PenTableProps, pen: ChartPen) {
    const trace = stage.traces.get(pen.id), d = pen.tag.decimals;
    const at = (x: number | null) => (x === null ? null : valueAt(trace, x));
    const va = at(a), vb = at(b);
    const text = (v: typeof va) => (v ? penText(pen, v, trace?.texts ?? [], spec) : NONE);
    const delta = va && vb && va.value !== null && vb.value !== null && !isState(pen.tag) ? vb.value - va.value : null;
    const hours = a !== null && b !== null ? (b - a) / HOUR : 0;
    return {
        a: text(va), b: text(vb),
        delta: delta === null ? NONE : `${delta > 0 ? '+' : ''}${formatValue(delta, d, spec.lang)}`,
        slope: delta === null || !hours ? NONE : formatRate(delta / hours, d, spec.lang),
        average: isState(pen.tag) || !hours ? NONE : between || betweenError ? formatValue(between?.get(pen.id)?.average, d, spec.lang) : '…',
    };
}
