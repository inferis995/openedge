import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { traceOf } from '@/lib/trendData';
import { listen, within } from './gestures';
import { onKey, type KeyHost } from './keys';
import type { Scene } from './scene';
import { Stage } from './stage';

// 1000 pixels are 1000 seconds, from the left edge at 100.
const FROM = 1_800_000_000_000, S = 1000;
const at = (x: number) => FROM + (x - 100) * S;

let stage: Stage, el: HTMLElement, off: () => void, hand = false;
const host = {
    scene: () => ({ left: 100, plotWidth: 1000, window: stage.window }) as Scene,
    hand: () => hand, until: () => FROM + 1e9,
    look: vi.fn(), back: vi.fn(), select: vi.fn(), step: vi.fn(), zoom: vi.fn(), measure: vi.fn(), note: vi.fn(), pens: () => [1, 2],
};
const fire = (type: string, x: number, o: Record<string, unknown> = {}) => {
    const e = new MouseEvent(type, { bubbles: true, cancelable: true, clientX: x, clientY: 50, ...o });
    Object.assign(e, { pointerId: 1, pointerType: 'mouse', ...('pointerId' in o ? { pointerId: o.pointerId } : {}), ...('pointerType' in o ? { pointerType: o.pointerType } : {}) });
    el.dispatchEvent(e);
    return e;
};
const wheel = (x: number, o: WheelEventInit) => { const e = new WheelEvent('wheel', { bubbles: true, cancelable: true, clientX: x, ...o }); el.dispatchEvent(e); return e; };

beforeEach(() => {
    vi.useFakeTimers();
    vi.clearAllMocks();
    hand = false;
    stage = new Stage();
    stage.window = { from: FROM, to: FROM + 1000 * S };
    el = document.body.appendChild(document.createElement('div'));
    el.setPointerCapture = () => { /* jsdom knows no fingers */ };
    off = listen(el, { ...host, stage });
});
afterEach(() => { off(); el.remove(); vi.useRealTimers(); });

describe('the mouse', () => {
    it('zooms on the stretch it was dragged over, either way', () => {
        fire('pointerdown', 600); fire('pointermove', 300); fire('pointerup', 300);
        expect(host.look).toHaveBeenCalledExactlyOnceWith({ from: at(300), to: at(600) });
    });
    it('does not zoom for a click with an unsteady hand', () => {
        fire('pointerdown', 600); fire('pointermove', 607); fire('pointerup', 607);
        expect(host.look).not.toHaveBeenCalled();
        expect(host.select.mock.calls.every(([r]) => r === null)).toBe(true);
    });
    it('does not zoom beyond the edges', () => {
        fire('pointerdown', 600); fire('pointermove', 5000); fire('pointerup', 5000);
        expect(host.look).toHaveBeenCalledWith({ from: at(600), to: at(1100) });
    });
    it('changes its mind with Esc', () => {
        fire('pointerdown', 300); fire('pointermove', 600);
        window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
        expect(host.select).toHaveBeenLastCalledWith(null);
        fire('pointerup', 600);
        expect(host.look).not.toHaveBeenCalled();
    });
    it('moves the window with shift, or with the hand', () => {
        fire('pointerdown', 600, { shiftKey: true }); fire('pointermove', 700);
        expect(stage.held).toBe(true);
        fire('pointerup', 700);
        expect(host.look).toHaveBeenLastCalledWith({ from: at(0), to: at(1000) });
        expect(stage.held).toBe(false);
        stage.window = { from: FROM, to: FROM + 1000 * S };
        hand = true;
        fire('pointerdown', 600); fire('pointermove', 500); fire('pointerup', 500);
        expect(host.look).toHaveBeenLastCalledWith({ from: at(200), to: at(1200) });
    });
    it('goes back with a double click, not on a button', () => {
        fire('dblclick', 500);
        expect(host.back).toHaveBeenCalledTimes(1);
        el.appendChild(document.createElement('button')).dispatchEvent(new MouseEvent('dblclick', { bubbles: true }));
        expect(host.back).toHaveBeenCalledTimes(1);
    });
    it('zooms with ctrl and the wheel around where it is, once it rests; the wheel alone is the page\'s', () => {
        expect(wheel(600, { deltaY: 100 }).defaultPrevented).toBe(false);
        expect(wheel(350, { deltaY: -100, ctrlKey: true }).defaultPrevented).toBe(true);
        wheel(350, { deltaY: -100, ctrlKey: true });
        expect(host.look).not.toHaveBeenCalled();
        vi.advanceTimersByTime(300);
        expect(host.look).toHaveBeenCalledTimes(1);
        const { from, to } = stage.window;
        expect(to - from).toBeLessThan(1000 * S);
        expect((at(350) - from) / (to - from)).toBeCloseTo(0.25, 3);
    });
    it('moves the window with the wheel sideways', () => {
        wheel(350, { deltaX: 100 });
        vi.advanceTimersByTime(300);
        expect(host.look).toHaveBeenCalledWith({ from: at(200), to: at(1200) });
    });
});

describe('fingers', () => {
    const touch = (id: number) => ({ pointerId: id, pointerType: 'touch' });
    it('move the window with one, zoom with two', () => {
        fire('pointerdown', 600, touch(1)); fire('pointermove', 700, touch(1)); fire('pointerup', 700, touch(1));
        expect(host.look).toHaveBeenLastCalledWith({ from: at(0), to: at(1000) });
        stage.window = { from: FROM, to: FROM + 1000 * S };
        fire('pointerdown', 500, touch(1)); fire('pointerdown', 700, touch(2));
        fire('pointermove', 400, touch(1)); fire('pointermove', 800, touch(2));
        fire('pointerup', 400, touch(1)); fire('pointerup', 800, touch(2));
        const [{ from, to }] = host.look.mock.lastCall as [{ from: number; to: number }];
        expect(to - from).toBeCloseTo(500 * S, 0);
        expect((from + to) / 2).toBeCloseTo(at(600), 0);
    });
    it('put the cursor where they touch, and away at the same place again', () => {
        fire('pointerdown', 600, touch(1)); fire('pointerup', 600, touch(1));
        expect(stage.cursor?.at).toBe(at(600));
        fire('pointerdown', 610, touch(1)); fire('pointerup', 610, touch(1));
        expect(stage.cursor).toBeNull();
    });
});

it('a window does not go beyond what there can be: it keeps its length', () => {
    expect(within({ from: 50, to: 150 }, 120)).toEqual({ from: 20, to: 120 });
    expect(within({ from: 0, to: 100 }, 120)).toEqual({ from: 0, to: 100 });
});

describe('the keyboard', () => {
    const press = (key: string, o: Partial<KeyboardEvent> = {}) => onKey({ key, shiftKey: false, ctrlKey: false, metaKey: false, altKey: false, ...o }, { ...host, stage } as KeyHost);
    const trace = (id: number, times: number[]) => traceOf({
        id, name: '', code: '', path: '', data_type: 'REAL', unit: '', decimals: 1, historize: true, line: 'step', mode: 'raw', source: 'raw',
        times, columns: { value: times.map(() => 1) }, quality: times.map(() => 0),
    }, { start: FROM, end: FROM + 1000 * S });
    beforeEach(() => { stage.now = FROM + 5000 * S; });

    it('moves the cursor a pixel, or twenty, and to the ends', () => {
        press('ArrowLeft');
        expect(stage.cursor?.at).toBe(FROM + 1000 * S);
        press('ArrowLeft'); press('ArrowLeft', { shiftKey: true });
        expect(stage.cursor?.at).toBe(FROM + 979 * S);
        press('Home');
        expect(stage.cursor?.at).toBe(FROM);
        press('ArrowLeft');
        expect(stage.cursor?.at).toBe(FROM);
        press('End');
        expect(stage.cursor?.at).toBe(FROM + 1000 * S);
    });
    it('jumps to the next reading of any pen', () => {
        stage.traces = new Map([[1, trace(1, [FROM + 10 * S, FROM + 500 * S])], [2, trace(2, [FROM + 300 * S])]]);
        press('Home');
        const seen = [1, 2, 3, 4].map(() => { press('ArrowRight', { ctrlKey: true }); return ((stage.cursor?.at ?? 0) - FROM) / S; });
        expect(seen).toEqual([10, 300, 500, 500]);
        press('ArrowLeft', { ctrlKey: true });
        expect(stage.cursor?.at).toBe(FROM + 300 * S);
    });
    it('measures, writes a note, zooms and changes period where the cursor is', () => {
        press('Home');
        press('a'); press('B'); press('n'); press('+'); press('-'); press('PageUp'); press('PageDown'); press('Backspace');
        expect(host.measure.mock.calls).toEqual([['a', FROM], ['b', FROM]]);
        expect(host.note).toHaveBeenCalledWith(FROM);
        expect(host.zoom.mock.calls).toEqual([[0.5, FROM], [2, FROM]]);
        expect(host.step.mock.calls).toEqual([[-1], [1]]);
        expect(host.back).toHaveBeenCalledTimes(1);
    });
    it('leaves the browser its own', () => {
        expect(press('+', { ctrlKey: true })).toBe(false);
        expect(press('a', { ctrlKey: true })).toBe(false);
        expect(press('ArrowLeft', { altKey: true })).toBe(false);
        expect(press('Tab')).toBe(false);
        expect(press('Escape')).toBe(false); // nothing to put away: a full screen chart closes
    });
});
