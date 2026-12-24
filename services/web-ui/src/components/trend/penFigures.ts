import type { HistoryAnalysis } from '@/api/history';
import { isState, valueAt } from '@/lib/trendData';
import { formatValue, NONE } from '@/lib/trendFormat';
import { scaleKey } from '@/lib/trendLanes';
import { penText } from './chart/reading';
import type { ChartPen, SceneScale } from './chart/scene';
import type { PenTableProps } from './PenTable';

/** The ends of a scale are on parts of its step, or typed: they may need more figures than its numbers. */
function scaleDecimals({ min, max, ticks }: SceneScale): number {
    let d = ticks.decimals;
    while (d < ticks.decimals + 3 && (Number(min.toFixed(d)) !== min || Number(max.toFixed(d)) !== max)) d++;
    return d;
}

/** What is written about a pen, in the table on a desk and on the cards of a phone. */
export function penFigures(p: PenTableProps, pen: ChartPen) {
    const { spec, stats } = p, { lang } = spec, d = pen.tag.decimals;
    const state = isState(pen.tag);
    const s = stats?.get(pen.id), o = p.otherStats?.get(pen.id);
    const number = (v: number | null | undefined) => (state ? NONE : v === undefined && !stats ? (p.statsError ? NONE : '…') : formatValue(v, d, lang));
    const all = (x: HistoryAnalysis | undefined) => ({ min: number(x?.min), average: number(x?.average), max: number(x?.max) });
    const range = p.scales()?.lanes.flatMap(l => l.ranges).find(r => r.pens.includes(pen.id));
    const own: [number, number] | null = pen.tag.range_min !== undefined && pen.tag.range_max !== undefined ? [pen.tag.range_min, pen.tag.range_max] : null;
    return {
        state, own, range, key: scaleKey({ id: pen.id, unit: pen.tag.unit, own: pen.own }, spec.layout),
        window: all(s), other: o && all(o),
        scale: range?.ticks.at.length ? `${formatValue(range.min, scaleDecimals(range), lang)} – ${formatValue(range.max, scaleDecimals(range), lang)}` : NONE,
    };
}

const HOUR = 3600e3;

/** At the two measuring cursors: the values, how much it went from one to the other, how fast, and the server's average between them. */
export function measured({ stage, spec, measure: { a, b }, between }: PenTableProps, pen: ChartPen) {
    const trace = stage.traces.get(pen.id), d = pen.tag.decimals;
    const at = (x: number | null) => (x === null ? null : valueAt(trace, x));
    const va = at(a), vb = at(b);
    const text = (v: typeof va) => (v ? penText(pen, v, trace?.texts ?? [], spec) : NONE);
    const delta = va && vb && va.value !== null && vb.value !== null && !isState(pen.tag) ? vb.value - va.value : null;
    const hours = a !== null && b !== null ? (b - a) / HOUR : 0;
    return {
        a: text(va), b: text(vb),
        delta: delta === null ? NONE : `${delta > 0 ? '+' : ''}${formatValue(delta, d, spec.lang)}`,
        slope: delta === null || !hours ? NONE : formatValue(delta / hours, d, spec.lang),
        average: isState(pen.tag) ? NONE : formatValue(between?.get(pen.id)?.average, d, spec.lang),
    };
}
