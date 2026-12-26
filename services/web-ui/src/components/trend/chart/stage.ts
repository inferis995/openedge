import type { ForecastCurve } from '@/lib/forecastTrend';
import { append, knownUntil, liveReading, lostContact, valueAt, type Trace, type ValueAt } from '@/lib/trendData';

export interface Window { from: number; to: number }

type Topic = 'data' | 'cursor';

/**
 * What a chart is drawing, outside of React: values arrive many times a second
 * and only the canvas and the few figures that show them must follow. The page
 * decides pens, periods and layout; this holds the readings, the window on
 * screen and the cursor, and tells who listens.
 */
export class Stage {
    window: Window = { from: 0, to: 1 };
    /** The server's clock, as last known. */
    now = Date.now();
    /** Follows the clock: the last value holds up to now. */
    live = false;
    traces = new Map<number, Trace>();
    /** The other period, already laid over this one. */
    others = new Map<number, Trace>();
    forecasts = new Map<number, ForecastCurve>();
    /** The instant of the other period under one of this. */
    under: ((t: number) => number) | null = null;
    /** Being dragged: the clock does not move the window meanwhile. */
    held = false;
    /** The instant looked at, and where the pointer is when there is one. */
    cursor: { at: number; x: number; y: number; key?: boolean } | null = null;

    private readonly heard: Record<Topic, Set<() => void>> = { data: new Set(), cursor: new Set() };

    subscribe(topic: Topic, f: () => void): () => void {
        this.heard[topic].add(f);
        return () => { this.heard[topic].delete(f); };
    }

    changed(topic: Topic = 'data'): void {
        for (const f of [...this.heard[topic]]) f();
    }

    look(window: Window): void {
        if (window.from === this.window.from && window.to === this.window.to) return;
        this.window = window;
        this.changed();
    }

    point(cursor: Stage['cursor']): void {
        if (!cursor && !this.cursor) return;
        this.cursor = cursor;
        this.changed('cursor');
    }

    /** Another answer took the place of what was there. */
    show(traces: Map<number, Trace>, live: boolean, now: number): void {
        this.traces = traces;
        this.live = live;
        this.now = now;
        this.changed();
    }

    /** The other period, or none. */
    lay(others: Map<number, Trace>, under: Stage['under']): void {
        this.others = others;
        this.under = under;
        this.changed();
    }

    foresee(forecasts: Map<number, ForecastCurve>): void {
        this.forecasts = forecasts;
        this.changed();
    }

    /** Values of the live channel. true: something new was drawn. */
    receive(batch: ReadonlyMap<number, { value: unknown; timestamp: number; quality: number }>): boolean {
        let any = false;
        for (const [id, u] of batch) {
            const tr = this.traces.get(id);
            const x = tr && liveReading(u, tr);
            if (!tr || !x || !append(tr, x)) continue;
            tr.known = Math.max(tr.known, x.time);
            any = true;
        }
        return any;
    }

    /** Time passes: what was last read still holds, while somebody is listening. */
    tick(now: number, listening: boolean): void {
        this.now = now;
        if (listening) for (const tr of this.traces.values()) tr.known = Math.max(tr.known, now);
    }

    /** Nobody listens since then. */
    lost(at: number): void {
        for (const tr of this.traces.values()) lostContact(tr, at);
        this.changed();
    }

    /** The last instant there is a value for: the end of the window, or live as far as anybody knows. */
    latest(id: number): number {
        const tr = this.traces.get(id), end = Math.min(this.window.to, this.now);
        // Live, what just came may be a little after the last tick of the clock.
        return tr ? knownUntil(tr, this.live ? Infinity : end) : end;
    }

    /** A pen's value where the cursor is, or the last one. */
    valueAt(id: number, at: number | null): ValueAt {
        return valueAt(this.traces.get(id), at ?? this.latest(id));
    }
}
