import uPlot from 'uplot';
import 'uplot/dist/uPlot.min.css';
import { FONT, paint, type Shade } from './paint';
import { layScene, type ChartSpec, type Scene, type SceneData } from './scene';
import type { Stage } from './stage';

/** Drawn at most this often while values arrive; what a hand does is drawn at once. */
const EVERY = 200;

/**
 * The canvas of a chart. uPlot has the canvas, its resolution and the time
 * scale; lanes, bands, gaps and scales are drawn by paint(), from readings that
 * are not one table of the same instants. One instance for the life of the
 * chart: new data, another window and other pens only draw again.
 */
export class Engine {
    scene: Scene | null = null;
    private readonly u: uPlot;
    private spec: ChartSpec | null = null;
    private shades: Shade[] = [];
    private size = { width: 0, height: 0, scroll: 0 };
    private readonly drawn = new Set<() => void>();
    private readonly off: () => void;
    private timer: ReturnType<typeof setTimeout> | undefined;
    private last = 0;
    private frame = 0;

    constructor(host: HTMLElement, private readonly stage: Stage) {
        const w = stage.window;
        this.u = new uPlot({
            width: 100, height: 100, ms: 1, padding: [0, 0, 0, 0],
            scales: { x: { time: false, auto: false, range: () => [this.stage.window.from, this.stage.window.to] } },
            series: [{}], axes: [{ show: false }], legend: { show: false }, cursor: { show: false },
            hooks: { draw: [() => this.paint()] },
        }, [[w.from, w.to]], host);
        this.off = stage.subscribe('data', () => this.later());
    }

    /** Something other than the readings changed. */
    set(spec: ChartSpec, shades: Shade[]): void {
        this.spec = spec;
        this.shades = shades;
        this.now();
    }

    resize(width: number, height: number, scroll: number): void {
        const s = this.size;
        if (s.width === width && s.height === height && s.scroll === scroll) return;
        const sized = s.width !== width || s.height !== height;
        this.size = { width, height, scroll };
        if (sized && width > 0 && height > 0) this.u.setSize({ width, height });
        this.now();
    }

    /** Called after every drawing: what lies over the canvas follows it. */
    onDrawn(f: () => void): () => void {
        this.drawn.add(f);
        return () => { this.drawn.delete(f); };
    }

    /** At the next frame. */
    now(): void {
        if (this.frame) return;
        this.frame = requestAnimationFrame(() => { this.frame = 0; this.draw(); });
    }

    private later() {
        if (this.stage.held) { this.now(); return; }
        if (this.timer || this.frame) return;
        const wait = this.last + EVERY - performance.now();
        if (wait <= 0) this.now();
        else this.timer = setTimeout(() => { this.timer = undefined; this.now(); }, wait);
    }

    private draw() {
        const { from, to } = this.stage.window;
        this.last = performance.now();
        const x = this.u.scales.x;
        if (x.min !== from || x.max !== to) this.u.setScale('x', { min: from, max: to });
        else this.u.redraw(false, false);
    }

    private paint() {
        const { ctx } = this.u;
        if (!this.spec || this.size.width <= 0 || this.size.height <= 0) return;
        const data: SceneData = this.stage;
        ctx.save();
        ctx.setTransform(uPlot.pxRatio, 0, 0, uPlot.pxRatio, 0, 0);
        ctx.font = FONT;
        this.scene = layScene(this.spec, data, this.size, s => ctx.measureText(s).width);
        paint(ctx, this.scene, this.spec, data, this.shades);
        ctx.restore();
        for (const f of this.drawn) f();
    }

    destroy(): void {
        this.off();
        clearTimeout(this.timer);
        cancelAnimationFrame(this.frame);
        this.drawn.clear();
        this.u.destroy();
    }
}
