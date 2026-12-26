import { useEffect, useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { historyApi, type HistoryAnalysis, type Line } from '@/api/history';
import { renewal } from './useTrendData';

type Pen = { id: number; line?: Line };
type Window = { from: number; to: number };
type Stats = ReadonlyMap<number, HistoryAnalysis>;
const part = (p: Pen) => `${p.id}${p.line ? `:${p.line}` : ''}`;

/**
 * What to show until the figures of a window are here: those of the one a live
 * chart was at before its last renewal, or of the same pens on the same window.
 * Of any other window they would be wrong.
 */
export function meanwhile(old: Stats, was: { who: string; window: Window }, now: { pens: Pen[]; window: Window }, follows: boolean): Stats | undefined {
    const span = now.window.to - now.window.from, before = was.window.to - was.window.from;
    const by = follows ? renewal(span) * 1.5 : 0;
    if (Math.abs(now.window.to - was.window.to) > by || Math.abs(span - before) > by) return undefined;
    const same = new Set(was.who.split(','));
    const kept = now.pens.flatMap(p => { const x = same.has(part(p)) && old.get(p.id); return x ? [[p.id, x] as const] : []; });
    return kept.length ? new Map(kept) : undefined;
}

/** Figures of the server over a window, for each pen. Never worked out from what is on screen. follows: the window moves with the clock. */
export function useTrendStats(orgId: number | null | undefined, pens: Pen[], window: Window | null, name: string, follows = true) {
    const who = pens.map(part).sort().join();
    const enabled = !!orgId && pens.length > 0 && !!window && window.to > window.from;
    const query = useQuery({
        queryKey: ['trend-stats', name, orgId, who, window],
        queryFn: async ({ signal }): Promise<Stats> => {
            const by = new Map<Line | undefined, number[]>();
            for (const p of pens) by.set(p.line, [...(by.get(p.line) ?? []), p.id]);
            const reports = await Promise.all([...by].map(([line, tag_ids]) =>
                historyApi.analysis({ tag_ids, start: window?.from ?? 0, end: window?.to ?? 0, line }, signal)));
            return new Map<number, HistoryAnalysis>(reports.flatMap(r => r.tags).map(x => [x.id, x]));
        },
        enabled,
        placeholderData: (old: Stats | undefined, q) => {
            const [, , org, was, then] = q?.queryKey ?? [];
            return old && window && then && org === orgId ? meanwhile(old, { who: was as string, window: then as Window }, { pens, window }, follows) : undefined;
        },
        staleTime: 60_000, gcTime: 120_000, retry: 1,
    });
    const { data, error, isPlaceholderData, refetch } = query;
    return {
        stats: window && pens.length ? data : undefined, error,
        refetch: () => void refetch(),
        /** Those of this very window, waited for: undefined when they cannot be had. */
        exact: async (): Promise<Stats | undefined> => (!enabled || (data && !isPlaceholderData) ? data : (await refetch({ cancelRefetch: false })).data),
    };
}

/** The stretch between two cursors, once they stand still. */
export function useSettled(a: number | null, b: number | null, after = 300): Window | null {
    const [settled, setSettled] = useState<{ a: number; b: number } | null>(null);
    useEffect(() => {
        const id = setTimeout(() => setSettled(a !== null && b !== null && a !== b ? { a, b } : null), after);
        return () => clearTimeout(id);
    }, [a, b, after]);
    return useMemo(() => (settled && settled.a === a && settled.b === b ? { from: Math.min(settled.a, settled.b), to: Math.max(settled.a, settled.b) } : null), [settled, a, b]);
}
