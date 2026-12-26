import { zoomed } from '@/lib/trendState';
import { timeOf, xOf, type Scene } from './scene';
import type { Stage, Window } from './stage';

/** What a hand does on the chart: mouse, wheel, fingers. */
export interface GestureHost {
    stage: Stage;
    scene(): Scene | null;
    /** The hand tool: dragging moves instead of zooming. */
    hand(): boolean;
    /** The last instant there can be something at: now, or the end of the forecasts. */
    until(): number;
    /** A window was chosen. */
    look(w: Window): void;
    /** The one before. */
    back(): void;
    select(range: { x0: number; x1: number } | null): void;
}

/** Less than this is a click with an unsteady hand. */
export const DRAG_MIN = 8;
const WHEEL_REST = 220;
const TOUCH_AGAIN = 24;

/** Not beyond what there can be: moved back as it is, not shortened. */
export function within(w: Window, until: number): Window {
    const over = w.to - Math.max(until, w.from + 1);
    return over > 0 ? { from: w.from - over, to: w.to - over } : w;
}

export function listen(el: HTMLElement, host: GestureHost): () => void {
    const { stage } = host;
    const pointers = new Map<number, { x: number; y: number }>();
    let drag: { kind: 'zoom' | 'pan' | 'pinch' | 'wait'; id: number; x: number; y: number; window: Window; gap: number; mid: number } | null = null;
    let rest: ReturnType<typeof setTimeout> | undefined;

    const at = (e: { clientX: number; clientY: number }) => {
        const r = el.getBoundingClientRect();
        return { x: e.clientX - r.left, y: e.clientY - r.top };
    };
    const inside = (x: number) => {
        const s = host.scene();
        return s ? Math.min(Math.max(x, s.left), s.left + s.plotWidth) : x;
    };
    const show = (w: Window) => { stage.held = true; stage.look(within(w, host.until())); };
    const commit = () => {
        const w = stage.window;
        host.look(w);
        stage.held = false;
    };
    const cancel = () => {
        if (drag && drag.kind !== 'zoom' && drag.kind !== 'wait') { stage.look(drag.window); }
        stage.held = false;
        drag = null;
        host.select(null);
    };
    const pinch = () => {
        const [a, b] = [...pointers.values()];
        return { gap: Math.max(20, Math.abs(a.x - b.x)), mid: (a.x + b.x) / 2 };
    };

    const down = (e: PointerEvent) => {
        // A button, a cursor to drag, a mark: they have their own gestures.
        if ((e.target as HTMLElement).closest('button, [role=slider], a')) return;
        const p = at(e), s = host.scene();
        if (!s || (e.pointerType === 'mouse' && e.button !== 0 && e.button !== 1)) return;
        if (e.button === 1) e.preventDefault();
        pointers.set(e.pointerId, p);
        el.setPointerCapture?.(e.pointerId);
        const base = { id: e.pointerId, ...p, window: { ...stage.window }, gap: 0, mid: 0 };
        if (pointers.size === 2) drag = { ...base, kind: 'pinch', ...pinch() };
        else if (e.pointerType === 'mouse' && e.button === 0 && !e.shiftKey && !host.hand()) drag = { ...base, kind: 'zoom', x: inside(p.x) };
        else drag = { ...base, kind: 'wait' };
    };

    const move = (e: PointerEvent) => {
        const p = at(e), s = host.scene();
        if (!s) return;
        if (pointers.has(e.pointerId)) pointers.set(e.pointerId, p);
        if (!drag) {
            if (e.pointerType !== 'mouse') return;
            const over = p.x >= s.left && p.x <= s.left + s.plotWidth && !(e.target as HTMLElement).closest('[data-over]');
            stage.point(over ? { at: timeOf(s, p.x), ...p } : null);
            return;
        }
        if (drag.kind === 'pinch') {
            if (pointers.size < 2) return;
            const { gap, mid } = pinch();
            const { window, gap: gap0, mid: mid0 } = drag;
            const around = timeOf({ ...s, window }, mid0);
            const w = zoomed(window, gap0 / gap, around);
            const by = ((mid0 - mid) / s.plotWidth) * (w.to - w.from);
            stage.point(null);
            show({ from: w.from + by, to: w.to + by });
            return;
        }
        if (e.pointerId !== drag.id) return;
        const dx = p.x - drag.x;
        if (drag.kind === 'zoom') {
            const x = inside(p.x);
            host.select(Math.abs(x - drag.x) >= DRAG_MIN ? { x0: Math.min(x, drag.x), x1: Math.max(x, drag.x) } : null);
            stage.point({ at: timeOf(s, x), x, y: p.y });
            return;
        }
        if (drag.kind === 'wait' && Math.abs(dx) >= DRAG_MIN) { drag.kind = 'pan'; stage.point(null); }
        if (drag.kind === 'pan') {
            const { from, to } = drag.window, by = (-dx / s.plotWidth) * (to - from);
            show({ from: from + by, to: to + by });
        }
    };

    const up = (e: PointerEvent) => {
        pointers.delete(e.pointerId);
        const s = host.scene();
        if (!drag || !s) return;
        const p = at(e), d = drag;
        if (d.kind === 'pinch') {
            if (pointers.size) return; // the other finger is still there
            drag = null;
            commit();
            return;
        }
        if (e.pointerId !== d.id) return;
        drag = null;
        host.select(null);
        if (d.kind === 'pan') commit();
        else if (d.kind === 'zoom') {
            const x = inside(p.x);
            if (Math.abs(x - d.x) >= DRAG_MIN) host.look({ from: timeOf(s, Math.min(x, d.x)), to: timeOf(s, Math.max(x, d.x)) });
        } else if (p.x >= s.left) {
            // A finger does not go away as a mouse does: the same place again puts the cursor away.
            const again = e.pointerType !== 'mouse' && stage.cursor && !stage.cursor.key && Math.abs(xOf(s, stage.cursor.at) - p.x) < TOUCH_AGAIN;
            stage.point(again ? null : { at: timeOf(s, inside(p.x)), x: inside(p.x), y: p.y });
        }
    };

    const lost = (e: PointerEvent) => { pointers.delete(e.pointerId); if (drag) cancel(); };
    const leave = (e: PointerEvent) => { if (e.pointerType === 'mouse' && !drag && !stage.cursor?.key) stage.point(null); };
    const key = (e: KeyboardEvent) => { if (e.key === 'Escape' && drag) { e.stopPropagation(); cancel(); } };
    const twice = (e: MouseEvent) => { if (!(e.target as HTMLElement).closest('button, [role=slider], [data-over]')) host.back(); };

    const wheel = (e: WheelEvent) => {
        const s = host.scene();
        const aside = e.shiftKey || Math.abs(e.deltaX) > Math.abs(e.deltaY);
        if (!s || !(e.ctrlKey || e.metaKey || aside)) return; // the page scrolls
        e.preventDefault();
        const { x } = at(e), px = (e.deltaY || e.deltaX) * (e.deltaMode === 1 ? 16 : 1);
        if (e.ctrlKey || e.metaKey) {
            const factor = Math.exp(Math.max(-60, Math.min(60, px)) * 0.004);
            show(zoomed(stage.window, factor, timeOf(s, inside(x))));
        } else {
            const { from, to } = stage.window, by = ((e.deltaX || e.deltaY) / s.plotWidth) * (to - from);
            show({ from: from + by, to: to + by });
        }
        clearTimeout(rest);
        rest = setTimeout(commit, WHEEL_REST);
    };

    el.addEventListener('pointerdown', down);
    el.addEventListener('pointermove', move);
    el.addEventListener('pointerup', up);
    el.addEventListener('pointercancel', lost);
    el.addEventListener('pointerleave', leave);
    el.addEventListener('dblclick', twice);
    el.addEventListener('wheel', wheel, { passive: false });
    window.addEventListener('keydown', key, true);
    return () => {
        clearTimeout(rest);
        stage.held = false;
        el.removeEventListener('pointerdown', down);
        el.removeEventListener('pointermove', move);
        el.removeEventListener('pointerup', up);
        el.removeEventListener('pointercancel', lost);
        el.removeEventListener('pointerleave', leave);
        el.removeEventListener('dblclick', twice);
        el.removeEventListener('wheel', wheel);
        window.removeEventListener('keydown', key, true);
    };
}
