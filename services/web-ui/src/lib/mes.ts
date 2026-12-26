// Pure helpers of the MES pages (docs/modules/MES.md): what an order may do next,
// the reason tree, the Pareto and control chart options, the trace levels.
import type { ChartData, OrderAction, OrderStatus, ParetoBar, Reason, TraceNode } from '@/api/mes';
import { chartBase, chartTheme, themedAxis, type ChartTheme } from '@/hooks/useChartTheme';

/** The actions an order in a state allows, in the order the panel shows them. */
export function allowedActions(status: OrderStatus): OrderAction[] {
    switch (status) {
        case 'planned': return ['release', 'start'];
        case 'released': return ['start'];
        case 'running': return ['pause', 'complete'];
        case 'paused': return ['resume', 'complete'];
        case 'completed': return ['close', 'reopen'];
        case 'cancelled': return ['reopen'];
        default: return [];
    }
}

/** Whether an order may still be called off. */
export const cancellable = (s: OrderStatus) => ['planned', 'released', 'running', 'paused'].includes(s);

/** A duration in seconds as "1 h 05 min", "4 min 30 s", "12 s". */
export function formatDuration(seconds: number): string {
    const s = Math.max(0, Math.round(seconds));
    if (s < 60) return `${s} s`;
    const m = Math.floor(s / 60);
    if (m < 60) return `${m} min ${String(s % 60).padStart(2, '0')} s`;
    return `${Math.floor(m / 60)} h ${String(m % 60).padStart(2, '0')} min`;
}

export interface ReasonNode extends Reason {
    children: ReasonNode[];
    depth: number;
}

/** The reasons as a tree (roots first, children by sort order then code). */
export function reasonTree(reasons: Reason[]): ReasonNode[] {
    const byId = new Map<number, ReasonNode>();
    reasons.forEach((r) => byId.set(r.id, { ...r, children: [], depth: 0 }));
    const roots: ReasonNode[] = [];
    byId.forEach((n) => {
        const parent = n.parent_id ? byId.get(n.parent_id) : undefined;
        if (parent) parent.children.push(n);
        else roots.push(n);
    });
    const order = (a: ReasonNode, b: ReasonNode) => a.sort_order - b.sort_order || a.code.localeCompare(b.code);
    const walk = (list: ReasonNode[], depth: number) => {
        list.sort(order);
        list.forEach((n) => { n.depth = depth; walk(n.children, depth + 1); });
    };
    walk(roots, 0);
    return roots;
}

/** The tree flattened depth-first: what a list with indentation shows. */
export function flattenTree(nodes: ReasonNode[]): ReasonNode[] {
    const out: ReasonNode[] = [];
    const walk = (list: ReasonNode[]) => list.forEach((n) => { out.push(n); walk(n.children); });
    walk(nodes);
    return out;
}

/** The leaves an operator picks from (a reason with children is a heading). */
export function selectableReasons(reasons: Reason[]): ReasonNode[] {
    return flattenTree(reasonTree(reasons.filter((r) => r.active))).filter((n) => n.children.length === 0);
}

/** An ECharts option for a Pareto: minutes as bars, the cumulative share as a line. */
export function paretoOption(bars: ParetoBar[], label: (b: ParetoBar) => string, names: { minutes: string; cumulative: string }, c: ChartTheme = chartTheme(false)) {
    const base = chartBase(c);
    return {
        ...base,
        tooltip: { ...base.tooltip, trigger: 'axis' },
        legend: { ...base.legend, data: [names.minutes, names.cumulative], bottom: 0 },
        grid: { left: 50, right: 50, top: 20, bottom: 60 },
        xAxis: themedAxis(c, { type: 'category', data: bars.map(label), axisLabel: { interval: 0, rotate: bars.length > 6 ? 30 : 0 } }),
        yAxis: [
            themedAxis(c, { type: 'value', name: 'min' }),
            themedAxis(c, { type: 'value', name: '%', min: 0, max: 100, splitLine: { show: false } }),
        ],
        series: [
            { name: names.minutes, type: 'bar', data: bars.map((b) => Math.round((b.seconds / 60) * 10) / 10), itemStyle: { color: c.series[0] } },
            { name: names.cumulative, type: 'line', yAxisIndex: 1, data: bars.map((b) => Math.round(b.cumulative * 10) / 10), itemStyle: { color: c.warning } },
        ],
    };
}

/** ECharts options for a control chart: the points (red where a rule broke)
 * with UCL, CL and LCL (stepped when the limits vary, as on a p chart), and
 * the dispersion chart for X̄-R, X̄-S and I-MR. */
export function controlChartOptions(d: ChartData, names: { ucl: string; cl: string; lcl: string; value: string; dispersion: string }, c: ChartTheme = chartTheme(false)) {
    const base = chartBase(c);
    const labels = d.points.map((p) => new Date(p.taken_at).toLocaleString());
    const cl = d.limits?.cl ?? 0;
    const main = {
        ...base,
        tooltip: { ...base.tooltip, trigger: 'axis' },
        legend: { ...base.legend, data: [names.value, names.ucl, names.cl, names.lcl], bottom: 0 },
        grid: { left: 60, right: 20, top: 20, bottom: 60 },
        xAxis: themedAxis(c, { type: 'category', data: labels, axisLabel: { show: false } }),
        yAxis: themedAxis(c, { type: 'value', scale: true }),
        series: [
            {
                name: names.value, type: 'line', symbolSize: 7,
                data: d.points.map((p) => ({ value: p.value, itemStyle: { color: p.violations.length ? c.critical : c.series[0] } })),
                lineStyle: { color: c.series[0] },
            },
            { name: names.ucl, type: 'line', step: 'middle', symbol: 'none', data: d.points.map((p) => p.ucl), lineStyle: { type: 'dashed', color: c.critical } },
            { name: names.cl, type: 'line', symbol: 'none', data: d.points.map(() => cl), lineStyle: { color: c.good } },
            { name: names.lcl, type: 'line', step: 'middle', symbol: 'none', data: d.points.map((p) => p.lcl), lineStyle: { type: 'dashed', color: c.critical } },
        ],
    };
    const l = d.limits;
    const hasDisp = !!l && (l.chart === 'xbar_r' || l.chart === 'xbar_s' || l.chart === 'imr');
    const disp = hasDisp && l ? {
        ...base,
        tooltip: { ...base.tooltip, trigger: 'axis' },
        grid: { left: 60, right: 20, top: 10, bottom: 20 },
        xAxis: themedAxis(c, { type: 'category', data: labels, axisLabel: { show: false } }),
        yAxis: themedAxis(c, { type: 'value', scale: true }),
        series: [
            { name: names.dispersion, type: 'line', symbolSize: 5, data: d.points.map((p) => (p.disp ?? null)), lineStyle: { color: c.series[4] } },
            { name: names.ucl, type: 'line', symbol: 'none', data: d.points.map(() => l.disp_ucl ?? null), lineStyle: { type: 'dashed', color: c.critical } },
            { name: names.cl, type: 'line', symbol: 'none', data: d.points.map(() => l.disp_cl ?? null), lineStyle: { color: c.good } },
        ],
    } : null;
    return { main, disp };
}

/** The nodes of a trace grouped by depth (0: the lot traced from). */
export function traceLevels(nodes: TraceNode[]): TraceNode[][] {
    const levels: TraceNode[][] = [];
    nodes.forEach((n) => {
        (levels[n.depth] ??= []).push(n);
    });
    return levels.filter(Boolean);
}

/** Parses the values an operator typed: separated by spaces or ";"; within
 * a group, commas separate values written with a dot ("10.02,9.98") and a
 * lone comma is a decimal one ("9,98"). Null when something is not a number. */
export function parseValues(text: string): number[] | null {
    const out: number[] = [];
    for (const group of text.split(/[\s;]+/).filter(Boolean)) {
        const commas = (group.match(/,/g) ?? []).length;
        const parts = group.includes('.') || commas > 1 ? group.split(',') : [group.replace(',', '.')];
        for (const p of parts.filter(Boolean)) {
            const v = Number(p);
            if (!Number.isFinite(v)) return null;
            out.push(v);
        }
    }
    return out;
}
