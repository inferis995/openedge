import type { ChartTheme } from '@/hooks/useChartTheme';
import type { HistoryTag } from '@/api/history';
import type { ForecastCurve } from '@/lib/forecastTrend';
import { extentOf, isState, type Trace } from '@/lib/trendData';
import { tickLabels, timeAxis, valueTicks, type Ticks, type TimeGroup, type TimeTick } from '@/lib/trendAxis';
import { axesThatFit, laneLayout, LANE_HEAD, scaleKey, scaleRange, widest, type Extent, type Lane } from '@/lib/trendLanes';
import type { Words } from '@/lib/trendFormat';
import type { PenView, ScaleMode, TrendLayout } from '@/lib/trendView';
import type { Window } from './stage';

/** A threshold drawn across a pen's lane. */
export interface LimitLine { value: number; label: string; tone: 'critical' | 'warning' | 'info' }

export interface ChartPen extends PenView {
    tag: Pick<HistoryTag, 'name' | 'unit' | 'data_type' | 'value_labels' | 'decimals' | 'range_min' | 'range_max'>;
    /** The tag's name, longer when another pen has the same one. */
    label: string;
    lines?: LimitLine[];
}

/** What is asked of a chart. It changes when somebody touches a control, not with the data. */
export interface ChartSpec {
    pens: ChartPen[];
    layout: TrendLayout;
    scales: Record<string, ScaleMode>;
    /** The pen looked at: the others step back. */
    highlighted: number | null;
    tz: string;
    lang: string;
    words: Words & { none: string; doubtful: string; hatched: string };
    theme: ChartTheme;
    /** Without the names over the lanes: a chart of one tag, whose name is already beside it. */
    plain?: boolean;
}

export interface SceneScale { key: string; min: number; max: number; ticks: Ticks; labels: string[]; unit: string; pens: number[] }
export interface SceneLane extends Lane {
    y: number;
    /** Where curves go: under the names. */
    plotTop: number;
    plotHeight: number;
    ranges: SceneScale[];
}
export interface Scene {
    width: number;
    height: number;
    window: Window;
    left: number;
    plotWidth: number;
    /** Top of the time axis: lanes are seen above it. */
    axisTop: number;
    /** How high all the lanes are together: more than axisTop when the chart scrolls. */
    total: number;
    lanes: SceneLane[];
    columns: { scale: string; x: number; width: number }[];
    ticks: TimeTick[];
    groups: TimeGroup[];
}

export interface SceneData {
    window: Window;
    now: number;
    traces: ReadonlyMap<number, Trace>;
    others: ReadonlyMap<number, Trace>;
    forecasts: ReadonlyMap<number, ForecastCurve>;
}

export const AXIS_HEIGHT = 44;
export const RIGHT = 12;
const EMPTY_GUTTER = 26;
const NO_TICKS: Ticks = { at: [], step: 0, minor: 0, decimals: 0 };
const TICK_GAP = 8;

/** Fewer names than lines of the same colour: the seventh pen has the first one's colour and another dash. */
export const DASHES: number[][] = [[], [9, 4], [3, 3], [14, 4, 3, 4], [6, 6]];
export const colorOf = (theme: Pick<ChartTheme, 'series'>, slot: number): string => theme.series[slot % theme.series.length];
export const dashOf = (slot: number, perRound = 6): number[] => DASHES[Math.floor(slot / perRound) % DASHES.length];

function forecastExtent(f: ForecastCurve | undefined, w: Window): Extent | null {
    if (!f) return null;
    let e: Extent | null = null;
    f.t.forEach((t, i) => { if (t >= w.from && t <= w.to) e = widest([e, [f.lo[i], f.hi[i]]]); });
    return e;
}

/** Where everything goes, for a size and what there is to draw. measure: the width of a text. */
export function layScene(spec: ChartSpec, data: SceneData, size: { width: number; height: number; scroll: number }, measure: (s: string) => number): Scene {
    const { window } = data;
    const axisTop = Math.max(0, size.height - AXIS_HEIGHT);
    const pens = spec.pens.map(p => ({ ...p, unit: p.tag.unit, state: isState(p.tag) }));
    const { lanes, total } = laneLayout(pens, spec.layout, axisTop);
    const byId = new Map(pens.map(p => [p.id, p]));
    const head = spec.plain ? 6 : LANE_HEAD;

    const out = lanes.map((l): SceneLane => {
        const plotTop = head, plotHeight = Math.max(10, l.height - head - (l.states ? 4 : 8));
        const ranges = l.scales.map((key): SceneScale => {
            const own = pens.filter(p => l.pens.includes(p.id) && scaleKey(p, spec.layout) === key);
            const mode = spec.scales[key];
            const values = widest(own.flatMap(p => [
                extentOrNull(data.traces.get(p.id), window), extentOrNull(data.others.get(p.id), window), forecastExtent(data.forecasts.get(p.id), window),
                ...(p.limits ? (p.lines ?? []).map((x): Extent => [x.value, x.value]) : []),
            ]));
            const tagRange = widest(own.map(p => (p.tag.range_min !== undefined && p.tag.range_max !== undefined ? [p.tag.range_min, p.tag.range_max] : null)));
            const [min, max] = scaleRange(mode, values, tagRange, plotHeight);
            // Nothing to measure yet: a scale would be an invention.
            const ticks = values || typeof mode === 'object' || (mode === 'range' && tagRange) ? valueTicks(min, max, plotHeight) : NO_TICKS;
            return { key, min, max, ticks, labels: tickLabels(ticks, spec.lang), unit: byId.get(own[0].id)?.unit ?? '', pens: own.map(p => p.id) };
        });
        return { ...l, y: l.top - size.scroll, plotTop, plotHeight, ranges };
    });

    // Lanes one under the other share one column of numbers; scales laid over each other have one each.
    const over = out.find(l => l.ranges.length > 1);
    const width = (s: SceneScale) => Math.ceil(Math.max(0, ...s.labels.map(measure), measure(s.unit))) + TICK_GAP + 8;
    let columns: Scene['columns'] = [];
    let left = EMPTY_GUTTER;
    if (over) {
        const marked = spec.highlighted === null ? undefined : over.ranges.find(r => r.pens.includes(spec.highlighted as number));
        left = 0;
        columns = axesThatFit(over.ranges.map(r => ({ scale: r.key, width: width(r) })), marked?.key ?? null, size.width * 0.35)
            .map(c => { const x = left; left += c.width; return { ...c, x }; });
    } else if (out.some(l => l.ranges.length)) {
        left = Math.max(...out.flatMap(l => l.ranges.map(width)));
        columns = out.flatMap(l => l.ranges.map(r => ({ scale: r.key, x: 0, width: left })));
    }
    const plotWidth = Math.max(10, size.width - left - RIGHT);
    return {
        width: size.width, height: size.height, window, left, plotWidth, axisTop, total, lanes: out, columns,
        ...timeAxis(window.from, window.to, plotWidth, spec.tz, spec.lang, data.now),
    };
}

const extentOrNull = (tr: Trace | undefined, w: Window) => (tr ? extentOf(tr, w.from, w.to) : null);

export const xOf = (s: Pick<Scene, 'left' | 'plotWidth' | 'window'>, t: number): number =>
    s.left + ((t - s.window.from) / (s.window.to - s.window.from)) * s.plotWidth;
export const timeOf = (s: Pick<Scene, 'left' | 'plotWidth' | 'window'>, x: number): number =>
    s.window.from + ((x - s.left) / s.plotWidth) * (s.window.to - s.window.from);
export const yOf = (l: Pick<SceneLane, 'y' | 'plotTop' | 'plotHeight'>, r: Pick<SceneScale, 'min' | 'max'>, v: number): number =>
    l.y + l.plotTop + l.plotHeight * (1 - (v - r.min) / (r.max - r.min));
/** The scale a pen is drawn on, in a lane. */
export const rangeOf = (l: SceneLane, id: number): SceneScale | undefined => l.ranges.find(r => r.pens.includes(id));
export const laneAt = (s: Scene, y: number): SceneLane | undefined => s.lanes.find(l => y >= l.y && y < l.y + l.height);
