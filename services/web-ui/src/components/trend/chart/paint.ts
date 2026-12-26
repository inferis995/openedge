import { CHART_FONT } from '@/hooks/useChartTheme';
import { common, gapsOf, hasUncertain, isState } from '@/lib/trendData';
import { drawCurve, drawForecast, drawLimits, type Pencil } from './paintCurves';
import { drawStates } from './paintStates';
import { colorOf, rangeOf, xOf, yOf, type ChartPen, type ChartSpec, type Scene, type SceneData, type SceneLane } from './scene';

/** Drawing of the whole chart, from a scene already laid out. No state: the same call makes the picture that is printed. */

export const FONT = `13px ${CHART_FONT}`;
const STRONG = `600 13px ${CHART_FONT}`;

export interface Shade { from: number; to: number }

export function paint(ctx: CanvasRenderingContext2D, scene: Scene, spec: ChartSpec, data: SceneData, shades: Shade[] = []): void {
    ctx.save();
    ctx.font = FONT;
    ctx.textBaseline = 'middle';
    ctx.textAlign = 'left';
    ctx.lineJoin = 'round';
    const pens = new Map(spec.pens.map(p => [p.id, p]));
    ctx.save();
    ctx.beginPath();
    ctx.rect(0, 0, scene.width, scene.axisTop);
    ctx.clip();
    for (const lane of scene.lanes) {
        if (lane.y + lane.height < 0 || lane.y > scene.axisTop) continue;
        paintLane(ctx, scene, lane, spec, data, pens, shades);
    }
    ctx.restore();
    paintNow(ctx, scene, spec, data);
    paintTimeAxis(ctx, scene, spec);
    ctx.restore();
}

function paintLane(ctx: CanvasRenderingContext2D, s: Scene, lane: SceneLane, spec: ChartSpec, data: SceneData, pens: Map<number, ChartPen>, shades: Shade[]) {
    const { theme } = spec;
    const top = lane.y + lane.plotTop, bottom = top + lane.plotHeight;
    const right = s.left + s.plotWidth;
    const { from, to } = s.window;

    ctx.save();
    ctx.beginPath();
    ctx.rect(s.left, lane.y, s.plotWidth, lane.height);
    ctx.clip();
    const strip = (a: number, b: number, color: string, alpha: number) => {
        ctx.globalAlpha = alpha;
        ctx.fillStyle = color;
        const x = xOf(s, a);
        ctx.fillRect(x, top, Math.max(1, xOf(s, b) - x), lane.plotHeight);
        ctx.globalAlpha = 1;
    };
    // Where none of its pens has a value. Only within what was asked for: beside it the answer is on its way.
    const traces = lane.pens.map(id => data.traces.get(id)).filter(t => t !== undefined);
    if (traces.length) {
        for (const [a, b] of common(traces.map(t => gapsOf(t, Math.max(from, t.from), Math.min(to, Math.max(t.to, t.known)))))) {
            strip(a, b, theme.muted, theme.dark ? 0.13 : 0.1);
        }
    }
    for (const n of shades) if (n.to > from && n.from < to) strip(Math.max(n.from, from), Math.min(n.to, to), theme.info, 0.1);

    ctx.lineWidth = 1;
    for (const t of s.ticks) {
        ctx.strokeStyle = theme.grid;
        ctx.globalAlpha = t.strong ? 1 : 0.45;
        const x = Math.round(xOf(s, t.at)) + 0.5;
        line(ctx, x, t.strong ? lane.y : top, x, bottom);
    }
    const main = lane.ranges.find(r => s.columns.some(c => c.scale === r.key)) ?? lane.ranges[0];
    if (main) {
        ctx.globalAlpha = 0.45;
        for (const v of main.ticks.at) {
            const y = Math.round(yOf(lane, main, v)) + 0.5;
            line(ctx, s.left, y, right, y);
        }
    }
    ctx.globalAlpha = 1;
    ctx.beginPath();
    ctx.rect(s.left, lane.states ? lane.y : top - 2, s.plotWidth, lane.plotHeight + (lane.states ? lane.plotTop + 4 : 4));
    ctx.clip();
    // The one looked at is drawn last, over the others.
    const order = [...lane.pens].sort((a, b) => Number(a === spec.highlighted) - Number(b === spec.highlighted));
    const alpha = (id: number) => (spec.highlighted !== null && spec.highlighted !== id && lane.pens.length > 1 ? 0.3 : 1);
    if (!lane.states) drawLimits(ctx, s, lane, spec, order.flatMap(id => pens.get(id) ?? []), alpha);
    for (const id of order) {
        const pen = pens.get(id);
        if (!pen) continue;
        const trace = data.traces.get(id), other = data.others.get(id);
        if (lane.states) {
            if (trace) drawStates(ctx, s, lane, pen, trace, spec, other ? { y: 0, h: 0.68 } : { y: 0, h: 1 });
            if (other) drawStates(ctx, s, lane, pen, other, spec, { y: 0.74, h: 0.26 });
            continue;
        }
        const range = rangeOf(lane, id);
        if (!range) continue;
        const pencil: Pencil = { ctx, scene: s, lane, range, color: colorOf(theme, pen.slot), alpha: alpha(id) };
        if (other) drawCurve(pencil, other, { width: 1, slot: pen.slot, other: true });
        const forecast = data.forecasts.get(id);
        if (forecast) drawForecast(pencil, forecast);
        if (trace) drawCurve(pencil, trace, { width: pen.width - 0.5 + (id === spec.highlighted ? 1 : 0), slot: pen.slot, other: false });
    }
    ctx.restore();

    if (!spec.plain) paintNames(ctx, s, lane, spec, data, pens);
    paintScales(ctx, s, lane, spec, pens);
    ctx.strokeStyle = theme.grid;
    ctx.lineWidth = 1;
    const y = Math.round(lane.y + lane.height) - 0.5;
    line(ctx, 0, y, s.width, y);
}

/** The names of the pens of a lane over it, as many as fit. */
function paintNames(ctx: CanvasRenderingContext2D, s: Scene, lane: SceneLane, spec: ChartSpec, data: SceneData, pens: Map<number, ChartPen>) {
    const y = lane.y + lane.plotTop / 2 + 1, end = s.left + s.plotWidth;
    let x = s.left + 6;
    lane.pens.forEach((id, i) => {
        const pen = pens.get(id);
        if (!pen) return;
        const rest = lane.pens.length - i;
        const more = `+${rest}`;
        const room = end - x - (rest > 1 ? ctx.measureText(more).width + 24 : 0);
        if (room < 40) {
            if (x < end) { ctx.fillStyle = spec.theme.muted; ctx.fillText(more, x, y); }
            x = Infinity;
            return;
        }
        if (x === Infinity) return;
        ctx.fillStyle = colorOf(spec.theme, pen.slot);
        ctx.fillRect(x, y - 2, 12, 4);
        const trace = data.traces.get(id);
        const about = !trace ? '' : nothingIn(data, id) ? spec.words.none : !hasUncertain(trace, s.window.from, s.window.to) ? '' : isState(pen.tag) ? spec.words.hatched : spec.words.doubtful;
        const text = fitted(ctx, about ? `${pen.label}, ${about}` : pen.label, room - 18);
        ctx.fillStyle = id === spec.highlighted ? spec.theme.text : spec.theme.muted;
        ctx.font = id === spec.highlighted ? STRONG : FONT;
        ctx.fillText(text, x + 17, y);
        x += 17 + ctx.measureText(text).width + 16;
        ctx.font = FONT;
    });
}

function nothingIn(data: SceneData, id: number): boolean {
    const tr = data.traces.get(id);
    if (!tr) return false;
    const { from, to } = data.window;
    const a = Math.max(from, tr.from), b = Math.min(to, Math.max(tr.to, tr.known));
    const gaps = gapsOf(tr, a, b);
    return b > a && gaps.length === 1 && gaps[0][0] <= a && gaps[0][1] >= Math.min(b, tr.known || b);
}

export function fitted(ctx: CanvasRenderingContext2D, s: string, room: number): string {
    if (ctx.measureText(s).width <= room) return s;
    let n = s.length;
    while (n > 1 && ctx.measureText(`${s.slice(0, n)}…`).width > room) n--;
    return `${s.slice(0, n)}…`;
}

/** The numbers, with the unit on top and a stripe in the colour of the pens they are of. */
function paintScales(ctx: CanvasRenderingContext2D, s: Scene, lane: SceneLane, spec: ChartSpec, pens: Map<number, ChartPen>) {
    ctx.save();
    ctx.textAlign = 'right';
    for (const r of lane.ranges) {
        const column = s.columns.find(c => c.scale === r.key);
        if (!column) continue;
        const x = column.x + column.width;
        ctx.fillStyle = spec.theme.muted;
        if (r.unit) ctx.fillText(r.unit, x - 8, lane.y + (spec.plain ? 0 : lane.plotTop / 2 + 1) + (spec.plain ? 8 : 0));
        let last = Infinity;
        const highest = lane.y + (r.unit || !spec.plain ? 24 : 8);
        r.ticks.at.forEach((v, i) => {
            const y = yOf(lane, r, v);
            // Under the unit, and never one over the other.
            const at = Math.min(Math.max(y, highest), lane.y + lane.height - 8);
            if (Math.abs(at - y) > 7 || last - at < 14) return;
            last = at;
            ctx.fillText(r.labels[i], x - 8, at);
        });
        if (lane.ranges.length > 1 || r.pens.length === 1) {
            const h = lane.plotHeight / r.pens.length;
            r.pens.forEach((id, i) => {
                const pen = pens.get(id);
                if (!pen) return;
                ctx.fillStyle = colorOf(spec.theme, pen.slot);
                ctx.fillRect(x - 3, lane.y + lane.plotTop + i * h, 2, h - (i < r.pens.length - 1 ? 2 : 0));
            });
        }
    }
    ctx.restore();
}

function paintNow(ctx: CanvasRenderingContext2D, s: Scene, spec: ChartSpec, data: SceneData) {
    const x = Math.round(xOf(s, data.now)) + 0.5;
    // At the edge it says nothing: the chart ends there.
    if (x < s.left || x > s.left + s.plotWidth - 6) return;
    ctx.save();
    ctx.strokeStyle = spec.theme.text;
    ctx.globalAlpha = 0.55;
    ctx.setLineDash([2, 3]);
    line(ctx, x, 0, x, s.axisTop);
    ctx.restore();
}

function paintTimeAxis(ctx: CanvasRenderingContext2D, s: Scene, spec: ChartSpec) {
    const { theme } = spec;
    const y = s.axisTop, right = s.left + s.plotWidth;
    ctx.strokeStyle = theme.grid;
    line(ctx, 0, Math.round(y) - 0.5, s.width, Math.round(y) - 0.5);
    ctx.textAlign = 'center';
    let last = -Infinity;
    for (const t of s.ticks) {
        const w = ctx.measureText(t.label).width;
        const x = Math.min(Math.max(xOf(s, t.at), w / 2 + 1), s.width - w / 2 - 1);
        line(ctx, Math.round(xOf(s, t.at)) + 0.5, y, Math.round(xOf(s, t.at)) + 0.5, y + 5);
        if (x - w / 2 < last + 8) continue;
        last = x + w / 2;
        ctx.fillStyle = t.strong ? theme.text : theme.muted;
        ctx.fillText(t.label, x, y + 14);
    }
    ctx.textAlign = 'left';
    ctx.fillStyle = theme.text;
    // The day is written even when none of them has the room.
    const roomy = s.groups.filter(g => xOf(s, g.to) - xOf(s, g.from) >= ctx.measureText(g.label).width + 12);
    for (const g of s.groups) {
        const x = xOf(s, g.from);
        if (g !== s.groups[0]) {
            ctx.strokeStyle = theme.muted;
            line(ctx, Math.round(x) + 0.5, y + 24, Math.round(x) + 0.5, y + 42);
        }
        const alone = !roomy.length && g === s.groups[s.groups.length - 1];
        if (!roomy.includes(g) && !alone) continue;
        ctx.fillText(g.label, alone ? Math.min(x + 5, right - ctx.measureText(g.label).width) : Math.max(x + 5, s.left + (g === s.groups[0] ? 0 : 5)), y + 33);
    }
}

export function line(ctx: CanvasRenderingContext2D, x0: number, y0: number, x1: number, y1: number): void {
    ctx.beginPath();
    ctx.moveTo(x0, y0);
    ctx.lineTo(x1, y1);
    ctx.stroke();
}
