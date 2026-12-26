import { act, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { HistoryAnalysis } from '@/api/history';
import { meanwhile, useSettled } from './useTrendStats';

const M = 60_000, H = 60 * M, T = Date.UTC(2026, 11, 24);
const stats = new Map([1, 2].map(id => [id, { id, average: id } as unknown as HistoryAnalysis]));
const pens = [{ id: 1 }, { id: 2, line: 'step' as const }];
const was = { who: '1,2:step', window: { from: T, to: T + H } };
const ids = (window: { from: number; to: number }, p = pens as { id: number; line?: 'step' }[], follows = true) => [...meanwhile(stats, was, { pens: p, window }, follows)?.keys() ?? []];

describe('until the figures of a window are here', () => {
    it('those of before the last renewal stay', () => {
        expect(ids({ from: T + M, to: T + H + M })).toEqual([1, 2]);
    });
    it('those of another window do not', () => {
        expect(ids({ from: T + H, to: T + 2 * H })).toEqual([]);
        expect(ids({ from: T, to: T + 2 * H })).toEqual([]);
        expect(ids({ from: T + 30 * M, to: T + H })).toEqual([]);
        expect(ids({ from: T + M, to: T + H + M }, pens, false)).toEqual([]); // two cursors do not follow the clock
    });
    it('only those of pens that did not change', () => {
        expect(ids(was.window, [...pens, { id: 3 }])).toEqual([1, 2]);
        expect(ids(was.window, [{ id: 1 }, { id: 2 }], false)).toEqual([1]);
    });
});

describe('between two cursors', () => {
    afterEach(() => { vi.useRealTimers(); });
    it('is asked when they stand still, and not that of where they were', () => {
        vi.useFakeTimers();
        const { result, rerender } = renderHook(({ a, b }: { a: number | null; b: number | null }) => useSettled(a, b), { initialProps: { a: 5, b: 1 } as { a: number | null; b: number | null } });
        expect(result.current).toBeNull();
        act(() => { vi.advanceTimersByTime(300); });
        expect(result.current).toEqual({ from: 1, to: 5 });
        rerender({ a: 9, b: 1 });
        expect(result.current).toBeNull();
        act(() => { vi.advanceTimersByTime(300); });
        expect(result.current).toEqual({ from: 1, to: 9 });
        rerender({ a: 9, b: null });
        expect(result.current).toBeNull();
    });
});
