import { statesOf, type StateSpan, type Trace } from '@/lib/trendData';
import { stateName } from '@/lib/trendFormat';
import { fitted } from './paint';
import { colorOf, xOf, type ChartPen, type ChartSpec, type Scene, type SceneLane } from './scene';

/** A text's place among the colours: the same one has the same colour in every window. */
function hash(s: string): number {
    let h = 0;
    for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) >>> 0;
    return h;
}

/** The colour of a state: none for the lowest one (stopped, off, no recipe), then those of the series. */
export function stateColor(pen: ChartPen, trace: Trace, value: number, spec: Pick<ChartSpec, 'theme'>): { color: string; quiet: boolean } {
    const { theme } = spec;
    if (pen.tag.data_type === 'STRING') {
        const text = trace.texts[value] ?? '';
        return text ? { color: theme.series[hash(text) % theme.series.length], quiet: false } : { color: theme.muted, quiet: true };
    }
    const known = Object.keys(pen.tag.value_labels ?? {}).map(Number).sort((a, b) => a - b);
    const i = known.length ? known.indexOf(value) : value;
    if (i === 0) return { color: theme.muted, quiet: true };
    return { color: colorOf(theme, pen.slot + (i < 0 ? 5 : i - 1)), quiet: false };
}

export function drawStates(
    ctx: CanvasRenderingContext2D, s: Scene, lane: SceneLane, pen: ChartPen, trace: Trace, spec: ChartSpec, part: { y: number; h: number },
): void {
    const top = lane.y + lane.plotTop + lane.plotHeight * part.y, h = lane.plotHeight * part.h;
    const { theme } = spec;
    ctx.save();
    for (const x of merged(statesOf(trace, s.window.from, s.window.to), (s.window.to - s.window.from) / s.plotWidth)) {
        const a = xOf(s, x.t0), b = xOf(s, x.t1);
        const { color, quiet } = stateColor(pen, trace, x.value, spec);
        ctx.fillStyle = x.mixed ? theme.muted : color;
        ctx.globalAlpha = x.mixed ? 0.16 : quiet ? 0.2 : theme.dark ? 0.42 : 0.3;
        ctx.fillRect(a, top, Math.max(b - a, 1), h);
        ctx.globalAlpha = x.mixed || quiet ? 0.55 : 1;
        // The strip under it tells the colour when the state is too short for its name.
        ctx.fillRect(a, top + h - 3, Math.max(b - a, 1), 3);
        // Two different signs: an uncertain reading is not the same as many changes that cannot be told apart.
        if ((x.uncertain || x.mixed) && b - a >= 3) lines(ctx, a, top, b - a, h, theme.muted, x.uncertain);
        ctx.globalAlpha = 1;
        ctx.fillStyle = theme.tooltipBg;
        if (b - a > 4) ctx.fillRect(a, top, 1, h);
        const from = Math.max(a, s.left), room = Math.min(b, s.left + s.plotWidth) - from - 12;
        if (h < 14 || room < 14 || x.mixed) continue;
        const name = stateName(pen.tag, x.value, trace.texts, spec.words, spec.lang);
        const text = fitted(ctx, name, room);
        if (text.length < 6 && text !== name) continue;
        ctx.fillStyle = theme.text;
        ctx.fillText(text, from + 6, top + h / 2);
    }
    ctx.restore();
}

/** Changes closer than a pixel or two cannot be told apart: they are one stretch in which it changed often. */
function merged(spans: StateSpan[], perPx: number): StateSpan[] {
    const out: StateSpan[] = [];
    const short = 2 * perPx;
    for (const x of spans) {
        const p = out[out.length - 1];
        // One uncertain reading does not make those around it uncertain.
        if (p && p.uncertain === x.uncertain && x.t0 - p.t1 < perPx && x.t1 - x.t0 < short && (p.mixed || p.t1 - p.t0 < short)) {
            out[out.length - 1] = { ...p, t1: x.t1, mixed: true };
        } else out.push(x);
    }
    return out;
}

/** Slanted for what is uncertain, upright and closer for what changed often. */
function lines(ctx: CanvasRenderingContext2D, x: number, y: number, w: number, h: number, color: string, slanted: boolean) {
    const lean = slanted ? h : 0, step = slanted ? 6 : 3;
    ctx.save();
    ctx.beginPath();
    ctx.rect(x, y, w, h);
    ctx.clip();
    ctx.strokeStyle = color;
    ctx.globalAlpha = 0.5;
    ctx.lineWidth = 1;
    ctx.beginPath();
    // On a grid of its own, not on the stretch's edge: two next to each other join up.
    for (let d = Math.floor((x - lean) / step) * step + 0.5; d < x + w; d += step) { ctx.moveTo(d, y + h); ctx.lineTo(d + lean, y); }
    ctx.stroke();
    ctx.restore();
}
