import type { ForecastCurve } from '@/lib/forecastTrend';
import { eachInterval, eachSegment, readingsIn, type Trace } from '@/lib/trendData';
import { fitted, line } from './paint';
import { dashOf, xOf, yOf, type ChartSpec, type LimitLine, type Scene, type SceneLane, type SceneScale } from './scene';

export interface Pencil {
    ctx: CanvasRenderingContext2D;
    scene: Scene;
    lane: SceneLane;
    range: SceneScale;
    color: string;
    /** 1, or less when another pen is looked at. */
    alpha: number;
}

/** Readings closer than this run together: a dot on each would hide the curve. */
const DOT_ROOM = 14;
const UNCERTAIN_DASH = [2, 4];

export function drawCurve(p: Pencil, tr: Trace, style: { width: number; slot: number; other: boolean }): void {
    const { ctx, scene, lane, range } = p;
    const { from, to } = scene.window;
    const x = (t: number) => xOf(scene, t), y = (v: number) => yOf(lane, range, v);
    ctx.save();
    ctx.strokeStyle = ctx.fillStyle = p.color;
    ctx.lineWidth = style.width;
    const alpha = p.alpha * (style.other ? 0.65 : 1);

    const iv = tr.intervals;
    if (iv) {
        // What was in each interval, so that a spike is seen however long it is.
        ctx.globalAlpha = alpha * (style.other ? 0.12 : 0.24);
        ctx.beginPath();
        eachInterval(tr, from, to, (i, t0, t1) => {
            const lo = iv.min[i], hi = iv.max[i];
            if (lo === null || hi === null) return;
            const top = y(hi), h = y(lo) - top;
            const a = x(t0);
            ctx.rect(a, h < 1 ? top - 0.5 : top, Math.max(x(t1) - a, 0.75), Math.max(h, 1));
        });
        ctx.fill();
        // Its edge too: a spike that lasted an instant is a hair wide, and a pale one is not seen.
        ctx.globalAlpha = alpha * (style.other ? 0.2 : 0.5);
        ctx.lineWidth = 1;
        for (const edge of [iv.max, iv.min]) {
            ctx.beginPath();
            let until = -Infinity;
            eachInterval(tr, from, to, (i, t0, t1) => {
                const v = edge[i];
                if (v === null) return;
                if (t0 === until) ctx.lineTo(x(t0), y(v)); else ctx.moveTo(x(t0), y(v));
                ctx.lineTo(x(t1), y(v));
                until = t1;
            });
            ctx.stroke();
        }
        ctx.lineWidth = style.width;
    }

    ctx.globalAlpha = alpha;
    ctx.setLineDash(dashOf(style.slot));
    ctx.beginPath();
    let end: [number, number] | null = null;
    if (iv) {
        let until = -Infinity;
        eachInterval(tr, from, to, (i, t0, t1) => {
            const v = y(iv.v[i] as number);
            if (tr.line === 'step') {
                if (t0 !== until) ctx.moveTo(x(t0), v); else ctx.lineTo(x(t0), v);
                ctx.lineTo(x(t1), v);
                end = [x(t1), v];
            } else {
                const mid = x((t0 + t1) / 2);
                if (t0 !== until) ctx.moveTo(x(t0), v);
                ctx.lineTo(mid, v);
                end = [mid, v];
                // The last one before a gap, or of the window, goes on to its own end.
                if (i + 1 >= iv.t.length || iv.v[i + 1] === null || t1 >= to) { ctx.lineTo(x(t1), v); end = [x(t1), v]; }
            }
            until = t1;
        });
    }

    // Doubtful stretches and the held end apart: they are drawn another way.
    const doubtful: [number, number, number, number][] = [], held: [number, number, number, number][] = [];
    let until = iv && end ? NaN : -Infinity;
    eachSegment(tr, from, to, (t0, v0, t1, v1, uncertain, atEnd) => {
        const a = x(t0), b = x(t1), ya = y(v0), yb = y(v1);
        const joins = t0 === until || (Number.isNaN(until) && end !== null && Math.abs(end[0] - a) < 1);
        if (uncertain || (atEnd && tr.line === 'linear')) {
            if (joins && end && !uncertain) ctx.lineTo(a, ya);
            (uncertain ? doubtful : held).push([a, ya, b, yb]);
            until = NaN;
            end = null;
            return;
        }
        if (joins && end) ctx.lineTo(a, ya); else ctx.moveTo(a, ya);
        ctx.lineTo(b, yb);
        end = [b, yb];
        until = t1;
    });
    ctx.stroke();

    if (doubtful.length) {
        ctx.setLineDash(UNCERTAIN_DASH);
        strokeAll(ctx, doubtful);
    }
    if (held.length) {
        // A straight line has no next reading yet: until then it is the last one that holds.
        ctx.globalAlpha = alpha * 0.55;
        ctx.setLineDash([]);
        strokeAll(ctx, held);
        ctx.globalAlpha = alpha;
    }
    ctx.setLineDash([]);
    if (!style.other) drawDots(p, tr, style.width);
    ctx.restore();
}

function strokeAll(ctx: CanvasRenderingContext2D, parts: [number, number, number, number][]) {
    ctx.beginPath();
    let px = NaN, py = NaN;
    for (const [a, ya, b, yb] of parts) {
        if (a !== px || ya !== py) { if (a === px) ctx.lineTo(a, ya); else ctx.moveTo(a, ya); }
        ctx.lineTo(b, yb);
        px = b; py = yb;
    }
    ctx.stroke();
}

/** Where it was really read, when readings are few: between them the value is held, or supposed. */
function drawDots(p: Pencil, tr: Trace, width: number) {
    const { ctx, scene, lane, range } = p;
    const [a, z] = readingsIn(tr, scene.window.from, scene.window.to);
    const span = scene.window.to - scene.window.from;
    const n = z - a + 1;
    if (n < 1 || ((tr.r.t[z] - tr.r.t[a]) / span) * scene.plotWidth < (n - 1) * DOT_ROOM) return;
    ctx.beginPath();
    for (let i = a; i <= z; i++) {
        const v = tr.r.v[i];
        if (v === null) continue;
        const x = xOf(scene, tr.r.t[i]), y = yOf(lane, range, v);
        ctx.moveTo(x + 2, y);
        ctx.arc(x, y, 1.5 + width / 2, 0, Math.PI * 2);
    }
    ctx.fill();
}

export function drawForecast(p: Pencil, f: ForecastCurve): void {
    const { ctx, scene, lane, range } = p;
    if (f.t.length < 2) return;
    const x = (t: number) => xOf(scene, t), y = (v: number) => yOf(lane, range, v);
    ctx.save();
    ctx.fillStyle = ctx.strokeStyle = p.color;
    ctx.globalAlpha = p.alpha * 0.16;
    ctx.beginPath();
    f.t.forEach((t, i) => (i ? ctx.lineTo(x(t), y(f.hi[i])) : ctx.moveTo(x(t), y(f.hi[i]))));
    for (let i = f.t.length - 1; i >= 0; i--) ctx.lineTo(x(f.t[i]), y(f.lo[i]));
    ctx.fill();
    ctx.globalAlpha = p.alpha * 0.9;
    ctx.lineWidth = 1.5;
    ctx.setLineDash([5, 4]);
    ctx.beginPath();
    f.t.forEach((t, i) => (i ? ctx.lineTo(x(t), y(f.v[i])) : ctx.moveTo(x(t), y(f.v[i]))));
    ctx.stroke();
    ctx.restore();
}

/** whose: the pen's name, where there are others beside it. */
export function drawLimit(p: Pencil, limit: LimitLine, spec: ChartSpec, whose = ''): void {
    const { ctx, scene, lane, range } = p;
    const y = Math.round(yOf(lane, range, limit.value)) + 0.5;
    if (y < lane.y + lane.plotTop - 1 || y > lane.y + lane.plotTop + lane.plotHeight + 1) return;
    ctx.save();
    ctx.globalAlpha = p.alpha;
    ctx.strokeStyle = ctx.fillStyle = spec.theme[limit.tone];
    ctx.setLineDash([8, 4]);
    ctx.lineWidth = 1;
    line(ctx, scene.left, y, scene.left + scene.plotWidth, y);
    // The colour alone does not say which it is.
    const text = fitted(ctx, whose ? `${limit.label} ${whose}` : limit.label, scene.plotWidth / 3);
    const w = ctx.measureText(text).width, x = scene.left + 6;
    const above = y - 8 > lane.y + lane.plotTop + 6;
    ctx.fillStyle = spec.theme.tooltipBg;
    ctx.globalAlpha = p.alpha * 0.85;
    ctx.fillRect(x - 3, (above ? y - 9 : y + 9) - 7, w + 6, 14);
    ctx.globalAlpha = p.alpha;
    ctx.fillStyle = spec.theme[limit.tone];
    ctx.fillText(text, x, above ? y - 9 : y + 9);
    ctx.restore();
}
