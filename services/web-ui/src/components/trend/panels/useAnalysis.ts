import { useEffect, useRef, useState } from 'react';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { historyApi, type HistoryLimit } from '@/api/history';
import { MAX_ANALYSED } from '@/lib/historyAnalysis';
import { retryHistory } from '@/lib/historyErrors';

interface Period { from: number; to: number }

/**
 * The period to ask about. A chart that follows the time moves its end by a
 * second at a time: figures are asked again only once it has moved for a
 * while (a fiftieth of the period, between 10 s and a minute). Any other
 * change counts at once.
 */
export function useSettledPeriod(period: Period): Period {
    const [used, setUsed] = useState(period);
    const latest = useRef(period);
    useEffect(() => { latest.current = period; });

    const wait = Math.min(60_000, Math.max(10_000, (period.to - period.from) / 50));
    const moved = period.to - used.to;
    const follows = moved > 0 && moved < 2 * wait
        && (period.from === used.from || Math.abs((period.from - used.from) - moved) < 1000);
    const changed = period.from !== used.from || period.to !== used.to;
    if (changed && !follows) setUsed(period);
    useEffect(() => {
        if (!follows) return;
        const id = setTimeout(() => setUsed(latest.current), wait);
        return () => clearTimeout(id);
    }, [follows, wait]);
    return changed && !follows ? period : used;
}

/** One question for all the views: going from one to another asks nothing. */
export function useAnalysis(ids: number[], period: Period, tz: string, limits: Record<number, HistoryLimit[]>) {
    const p = useSettledPeriod(period);
    const asked = ids.slice(0, MAX_ANALYSED);
    const query = useQuery({
        queryKey: ['history', 'analysis', asked, p.from, p.to, tz, limits],
        queryFn: ({ signal }) => historyApi.analysis({ tag_ids: asked, start: p.from, end: p.to, tz, limits }, signal),
        enabled: asked.length > 0 && p.to > p.from,
        placeholderData: keepPreviousData,
        staleTime: 60_000,
        retry: retryHistory,
    });
    return { ...query, period: p };
}
