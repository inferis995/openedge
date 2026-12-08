import { act, fireEvent, render, screen } from '@testing-library/react';
import { beforeAll, describe, expect, it, vi } from 'vitest';

import { Gantt } from './Gantt';
import { indexPlan } from '@/lib/scheduling/gantt';
import { at, iso, op, planView } from '@/lib/scheduling/testFixtures';
import type { PlanView } from '@/api/scheduling';

// Two machines; on Pressa 1: a10 (06–07), b (10–12); on Pressa 2: a20 (08–09).
function setup(over: Partial<Parameters<typeof Gantt>[0]> = {}, view?: PlanView) {
    const v = view ?? planView([
        op({ key: 'a10', start: iso(0), end: iso(1) }),
        op({ key: 'a20', stage: 20, resource: 2, candidates: [2, 1], start: iso(2), end: iso(3) }),
        op({ key: 'b', order_id: 2, start: iso(4), end: iso(6), run_s: 7200, late: true }),
    ]);
    const props = {
        view: v, idx: indexPlan(v), mode: 'resource' as const, zoom: 'day' as const, colorOf: () => 'hsl(210 60% 45%)',
        canEdit: true, selected: null, onSelect: vi.fn(), onMove: vi.fn().mockResolvedValue(true), onTogglePin: vi.fn(),
        describe: (c: { kind: string }) => `conflict:${c.kind}`, ...over,
    };
    const r = render(<Gantt {...props} />);
    return { ...props, ...r };
}

beforeAll(() => {
    // A constructible stand-in (the shared setup's mock is not one).
    globalThis.ResizeObserver = class {
        observe() {}
        unobserve() {}
        disconnect() {}
    } as unknown as typeof ResizeObserver;
});

const bar = (key: string) => document.querySelector<HTMLElement>(`[data-key="${key}"]`)!;
const flush = () => act(async () => { await new Promise((r) => setTimeout(r, 20)); });

describe('Gantt', () => {
    it('draws the machines and the bars with what they are', () => {
        setup();
        expect(screen.getByText('Pressa 1')).toBeTruthy();
        expect(screen.getByText('Pressa 2')).toBeTruthy();
        expect(bar('a10').getAttribute('aria-label')).toContain('OP-A');
        expect(bar('b').getAttribute('aria-label')).toContain('sched.late');
        // One bar takes the tab stop.
        expect(document.querySelectorAll('[data-key][tabindex="0"]').length).toBe(1);
    });

    it('moves the focus between bars with the arrows', async () => {
        const { onSelect } = setup();
        bar('a10').focus();
        fireEvent.keyDown(bar('a10'), { key: 'ArrowRight' });
        await flush();
        expect(onSelect).toHaveBeenLastCalledWith('b');
        expect(document.activeElement).toBe(bar('b'));
        fireEvent.keyDown(bar('b'), { key: 'ArrowDown' });
        await flush();
        expect(onSelect).toHaveBeenLastCalledWith('a20');
    });

    it('moves a bar from the keyboard: a step later, checked live, Enter commits', async () => {
        const { onMove } = setup();
        fireEvent.keyDown(bar('a10'), { key: 'ArrowRight', shiftKey: true });
        // The day zoom moves by an hour; 07–08 is free and before a20.
        expect(document.querySelector('[aria-live]')!.textContent).toBe('sched.move_ok');
        fireEvent.keyDown(bar('a10'), { key: 'Enter' });
        await flush();
        expect(onMove).toHaveBeenCalledWith('a10', 1, new Date(at(1)).toISOString());
    });

    it('shows the conflict of a keyboard move into another operation, Escape cancels', async () => {
        const { onMove } = setup();
        for (let i = 0; i < 4; i++) fireEvent.keyDown(bar('a10'), { key: 'ArrowRight', shiftKey: true });
        expect(document.querySelector('[aria-live]')!.textContent).toContain('conflict:capacity');
        fireEvent.keyDown(bar('a10'), { key: 'Escape' });
        expect(document.querySelector('[aria-live]')!.textContent).toBe('');
        fireEvent.keyDown(bar('a10'), { key: 'Enter' });
        await flush();
        expect(onMove).not.toHaveBeenCalled();
    });

    it('reassigns to another possible machine with Shift+arrow up', async () => {
        const { onMove } = setup();
        fireEvent.keyDown(bar('a20'), { key: 'ArrowUp', shiftKey: true });
        fireEvent.keyDown(bar('a20'), { key: 'Enter' });
        await flush();
        expect(onMove).toHaveBeenCalledWith('a20', 1, new Date(at(2)).toISOString());
    });

    it('drags a bar to a later time and drops it', async () => {
        const { onMove } = setup();
        const el = bar('a10');
        fireEvent.pointerDown(el, { button: 0, clientX: 100, clientY: 60, pointerId: 1 });
        // 6 px an hour in the day zoom: an hour later it ends as a20 starts.
        fireEvent.pointerMove(el, { clientX: 106, clientY: 60, pointerId: 1 });
        expect(document.querySelector('.border-dashed.border-status-good')).not.toBeNull();
        fireEvent.pointerUp(el, { clientX: 106, clientY: 60, pointerId: 1 });
        await flush();
        expect(onMove).toHaveBeenCalledWith('a10', 1, new Date(at(1)).toISOString());
    });

    it('shows a drag onto a busy time as a conflict', () => {
        setup();
        const el = bar('a10');
        fireEvent.pointerDown(el, { button: 0, clientX: 100, clientY: 60, pointerId: 1 });
        fireEvent.pointerMove(el, { clientX: 124, clientY: 60, pointerId: 1 });
        expect(document.querySelector('.border-dashed.border-status-critical')).not.toBeNull();
        expect(screen.getByText(/conflict:capacity/)).toBeTruthy();
        // And past the next stage's start: a precedence conflict too.
        expect(screen.getByText(/conflict:precedence/)).toBeTruthy();
    });

    it('pins with P and does nothing to move when read-only', async () => {
        const pinned = setup();
        fireEvent.keyDown(bar('a10'), { key: 'p' });
        expect(pinned.onTogglePin).toHaveBeenCalledWith('a10');
        pinned.unmount();
        const ro = setup({ canEdit: false });
        fireEvent.keyDown(bar('a10'), { key: 'ArrowRight', shiftKey: true });
        fireEvent.keyDown(bar('a10'), { key: 'Enter' });
        fireEvent.keyDown(bar('a10'), { key: 'p' });
        fireEvent.pointerDown(bar('a10'), { button: 0, clientX: 100, clientY: 60, pointerId: 1 });
        fireEvent.pointerMove(bar('a10'), { clientX: 130, clientY: 60, pointerId: 1 });
        fireEvent.pointerUp(bar('a10'), { clientX: 130, clientY: 60, pointerId: 1 });
        await flush();
        expect(ro.onMove).not.toHaveBeenCalled();
        expect(ro.onTogglePin).not.toHaveBeenCalled();
    });

    it('draws only the rows on screen of thousands', () => {
        const ops = [];
        const resources = [];
        for (let m = 1; m <= 1000; m++) {
            resources.push({ id: m, name: `M${m}`, line: '', work_center: '', calendar: 'shifts' as const, shift_ids: [], efficiency_pct: 100,
                active: true, configured: true, working: [{ From: iso(-24), To: iso(48) }], bands: [] });
            for (let k = 0; k < 5; k++) ops.push(op({ key: `o${m}-${k}`, resource: m, candidates: [m], start: iso(k * 2), end: iso(k * 2 + 1) }));
        }
        const v = planView(ops, { resources });
        setup({}, v);
        const drawn = document.querySelectorAll('[data-key]').length;
        expect(drawn).toBeGreaterThan(0);
        expect(drawn).toBeLessThan(100);
    });

    it('shows the orders view with their due date', () => {
        setup({ mode: 'order' });
        expect(screen.getByText('OP-A')).toBeTruthy();
        expect(screen.getByTitle('sched.due')).toBeTruthy();
    });
});
