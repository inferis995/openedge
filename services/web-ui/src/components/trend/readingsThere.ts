import { useQuery } from '@tanstack/react-query';
import { historyApi, type HistoryAnswer, type HistorySpan } from '@/api/history';
import { readingsIn } from '@/lib/trendData';
import type { Stage, Window } from './chart/stage';

/** Since when and until when there are readings of these tags. */
export function useSpan(orgId: number, ids: number[]) {
    const who = [...ids].sort((a, b) => a - b);
    return useQuery({
        queryKey: ['trend-span', orgId, who], queryFn: ({ signal }) => historyApi.range(who, signal),
        enabled: ids.length > 0, staleTime: 60_000,
    });
}

/** The nearest reading outside a window in which there is none. */
export function nearest(span: HistorySpan | undefined, ids: number[], w: Window): { at: number; which: 'last' | 'first' } | null {
    const tags = (span?.tags ?? []).filter(x => ids.includes(x.tag_id));
    const before = Math.max(...tags.flatMap(x => (x.last && x.last.time < w.from ? [x.last.time] : [])));
    if (Number.isFinite(before)) return { at: before, which: 'last' };
    const after = Math.min(...tags.flatMap(x => (x.first !== null && x.first > w.to ? [x.first] : [])));
    return Number.isFinite(after) ? { at: after, which: 'first' } : null;
}

/** Whether something was read, and whether there is a value at all, for the pens on screen. */
export function whatIsThere(answer: HistoryAnswer | undefined, ids: number[]): { read: boolean; value: boolean } {
    const shown = (answer?.series ?? []).filter(s => ids.includes(s.id));
    return {
        read: !shown.length || shown.some(s => (s.mode === 'raw' ? s.times.length > 0 : s.columns.value?.some(v => v !== null))),
        value: !shown.length || shown.some(s => s.columns.value?.some(v => v !== null) || (s.before && s.before.value !== null)),
    };
}

/** Whether one of the pens has a reading in the window that the answer did not have. */
export function cameLive({ traces, window }: Stage, ids: number[]): boolean {
    return ids.some(id => {
        const tr = traces.get(id);
        if (!tr) return false;
        const [first, last] = readingsIn(tr, window.from, window.to);
        return tr.r.v.slice(first, last + 1).some(v => v !== null);
    });
}
