import { useEffect, useMemo, useState } from 'react';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { historyApi, type HistoryAnalysis, type Line } from '@/api/history';

type Pen = { id: number; line?: Line };

/** Figures of the server over a window, for each pen. Never worked out from what is on screen. */
export function useTrendStats(orgId: number | null | undefined, pens: Pen[], window: { from: number; to: number } | null, name: string) {
    const who = pens.map(p => `${p.id}${p.line ? `:${p.line}` : ''}`).sort().join();
    const query = useQuery({
        queryKey: ['trend-stats', name, orgId, who, window],
        queryFn: async ({ signal }) => {
            const by = new Map<Line | undefined, number[]>();
            for (const p of pens) by.set(p.line, [...(by.get(p.line) ?? []), p.id]);
            const reports = await Promise.all([...by].map(([line, tag_ids]) =>
                historyApi.analysis({ tag_ids, start: window?.from ?? 0, end: window?.to ?? 0, line }, signal)));
            return new Map<number, HistoryAnalysis>(reports.flatMap(r => r.tags).map(x => [x.id, x]));
        },
        enabled: !!orgId && pens.length > 0 && !!window && window.to > window.from,
        placeholderData: keepPreviousData, staleTime: 60_000, gcTime: 120_000, retry: 1,
    });
    return { stats: window && pens.length ? query.data : undefined, error: query.error, old: query.isPlaceholderData, refetch: query.refetch };
}

/** The stretch between two cursors, once they stand still. */
export function useSettled(a: number | null, b: number | null, after = 300): { from: number; to: number } | null {
    const [settled, setSettled] = useState<{ a: number; b: number } | null>(null);
    useEffect(() => {
        const id = setTimeout(() => setSettled(a !== null && b !== null && a !== b ? { a, b } : null), after);
        return () => clearTimeout(id);
    }, [a, b, after]);
    return useMemo(() => (settled ? { from: Math.min(settled.a, settled.b), to: Math.max(settled.a, settled.b) } : null), [settled]);
}
