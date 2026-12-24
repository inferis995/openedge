import { useState } from 'react';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { historyApi, type HistoryFunction } from '@/api/history';
import { MAX_ANALYSED } from '@/lib/historyAnalysis';
import { retryHistory } from '@/lib/historyErrors';
import { newestPage, oldestPage, type ReadingsPage } from '@/lib/readingsPage';
import { useSettledPeriod } from './useAnalysis';

interface Period { from: number; to: number }
export type ReadingsOrder = 'newest' | 'oldest';

export const PAGE = 50;

/** The same period a little later: it follows the time. A jump to the one after it is not that. */
export const slides = (a: Period, b: Period) => {
    const moved = b.to - a.to;
    return moved >= 0 && moved < b.to - b.from && (b.from === a.from || Math.abs((b.from - a.from) - moved) < 1000);
};

interface Trail {
    of: string;
    period: Period;
    /** Where the pages after the first begin (or end, newest first). */
    cursors: number[];
    /** How long the page before this one lasted: about as long will this one. */
    span?: number;
}

/**
 * The readings as they were stored, a page at a time. The first page of a
 * period that follows the time is read again as it moves; whoever went
 * further reads on in the period as it was.
 */
export function useStoredReadings(ids: number[], period: Period, tz: string, order: ReadingsOrder) {
    const now = useSettledPeriod(period);
    const asked = ids.slice(0, MAX_ANALYSED);
    const of = `${asked.join()}|${order}|${tz}`;
    const [trail, setTrail] = useState<Trail>({ of, period: now, cursors: [] });
    const stays = trail.of === of && trail.cursors.length > 0 && slides(trail.period, now);
    const p = stays ? trail.period : now;
    const cursors = stays ? trail.cursors : [];
    const cursor = cursors[cursors.length - 1];
    const span = stays ? trail.span : undefined;

    const query = useQuery({
        queryKey: ['history', 'readings', asked, p.from, p.to, tz, order, cursor ?? null],
        queryFn: ({ signal }): Promise<ReadingsPage> => {
            const ask = (start: number, end: number, limit: number) =>
                historyApi.query({ tag_ids: asked, start, end, tz, mode: 'raw', limit }, signal);
            return order === 'newest' ? newestPage(ask, p.from, cursor ?? p.to, PAGE, span) : oldestPage(ask, cursor ?? p.from, p.to, PAGE);
        },
        enabled: asked.length > 0 && p.to > p.from,
        placeholderData: keepPreviousData,
        staleTime: 60_000,
        retry: retryHistory,
    });

    const next = query.isPlaceholderData ? undefined : query.data?.next;
    const go = (to: number[], took?: number) => setTrail({ of, period: p, cursors: to, span: took });
    return {
        ...query, period: p, page: cursors.length,
        next: next === undefined ? undefined : () => {
            const rows = query.data?.rows ?? [];
            go([...cursors, next], rows.length > 1 ? Math.abs(rows[0].time - rows[rows.length - 1].time) : undefined);
        },
        previous: cursors.length === 0 ? undefined : () => go(cursors.slice(0, -1), span),
    };
}

/** Values calculated over intervals: all those of the period at once, the page shows a few at a time. */
export function useIntervalValues(ids: number[], period: Period, tz: string, interval: string, functions: HistoryFunction[]) {
    const p = useSettledPeriod(period);
    const asked = ids.slice(0, MAX_ANALYSED);
    const query = useQuery({
        queryKey: ['history', 'values', asked, p.from, p.to, tz, interval, functions],
        queryFn: ({ signal }) => historyApi.query({ tag_ids: asked, start: p.from, end: p.to, tz, mode: 'interval', interval, functions }, signal),
        enabled: asked.length > 0 && functions.length > 0 && p.to > p.from,
        placeholderData: keepPreviousData,
        staleTime: 60_000,
        retry: retryHistory,
    });
    return { ...query, period: p };
}

/** The names of some tags, asked for only where they are not given: any small question has them in its answer. */
export function useTagNames(tags: { id: number; name?: string }[]): Map<number, string> {
    const missing = tags.filter((g) => g.name === undefined).map((g) => g.id).slice(0, MAX_ANALYSED);
    const { data } = useQuery({
        queryKey: ['history', 'names', missing],
        queryFn: ({ signal }) => historyApi.query({ tag_ids: missing, start: 'now-1s', end: 'now', mode: 'raw', limit: 1 }, signal),
        enabled: missing.length > 0 && tags.length > 1,
        staleTime: Infinity,
    });
    return new Map([...tags.map((g) => [g.id, g.name] as const), ...(data?.series ?? []).map((s) => [s.id, s.name] as const)]
        .filter((e): e is readonly [number, string] => e[1] !== undefined));
}
