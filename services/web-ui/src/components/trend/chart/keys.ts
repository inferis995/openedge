import { lastAt } from '@/lib/trendData';
import type { GestureHost } from './gestures';
import { xOf } from './scene';

export interface KeyHost extends GestureHost {
    /** Previous and next period. */
    step(by: -1 | 1): void;
    /** Shorter or longer, around an instant when one is looked at. */
    zoom(factor: number, around?: number): void;
    /** Puts measuring cursor A or B at an instant. */
    measure(which: 'a' | 'b', at: number): void;
    /** Writes a note at an instant. */
    note(at: number): void;
    /** The pens whose readings the cursor jumps between with Ctrl. */
    pens(): number[];
}

/** The nearest reading before or after an instant, of any of the pens. */
function nextReading(host: KeyHost, at: number, by: -1 | 1): number | null {
    let best: number | null = null;
    for (const id of host.pens()) {
        const t = host.stage.traces.get(id)?.r.t;
        if (!t) continue;
        const x = by > 0 ? t[lastAt(t, at) + 1] : t[lastAt(t, at - 0.5)];
        if (x !== undefined && (best === null || (by > 0 ? x < best : x > best))) best = x;
    }
    return best;
}

/** The chart from the keyboard. true: the key was for it. */
export function onKey(e: Pick<KeyboardEvent, 'key' | 'shiftKey' | 'ctrlKey' | 'metaKey' | 'altKey'>, host: KeyHost): boolean {
    const { stage } = host, scene = host.scene();
    if (!scene || e.altKey || e.metaKey) return false;
    const { from, to } = stage.window, perPx = (to - from) / scene.plotWidth;
    const cursor = stage.cursor?.at ?? Math.min(to, stage.now);
    const put = (t: number) => {
        const at = Math.min(to, Math.max(from, t));
        stage.point({ at, x: xOf(scene, at), y: 24, key: true });
    };
    switch (e.key) {
        case 'ArrowLeft':
        case 'ArrowRight': {
            const by = e.key === 'ArrowLeft' ? -1 : 1;
            if (e.ctrlKey) put(nextReading(host, cursor, by) ?? cursor);
            else if (!stage.cursor) put(cursor);
            else put(cursor + by * perPx * (e.shiftKey ? 20 : 1));
            return true;
        }
        case 'Home': put(from); return true;
        case 'End': put(to); return true;
        case 'PageUp': host.step(-1); return true;
        case 'PageDown': host.step(1); return true;
        case 'Backspace': host.back(); return true;
        case 'Escape': if (!stage.cursor) return false; stage.point(null); return true;
    }
    if (e.ctrlKey) return false; // Ctrl and + is the browser's own zoom
    switch (e.key) {
        case '+': case '=': host.zoom(0.5, stage.cursor?.at); return true;
        case '-': case '_': host.zoom(2, stage.cursor?.at); return true;
        case 'a': case 'A': host.measure('a', cursor); return true;
        case 'b': case 'B': host.measure('b', cursor); return true;
        case 'n': case 'N': host.note(cursor); return true;
        default: return false;
    }
}
