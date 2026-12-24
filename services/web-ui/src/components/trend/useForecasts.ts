import { useEffect, useMemo } from 'react';
import { useQueries } from '@tanstack/react-query';
import { forecastApi, type TagForecast } from '@/api/forecast';
import { forecastCurve, forecastEnd, isDrawable } from '@/lib/forecastTrend';
import type { HistoryAnswer } from '@/api/history';
import { lastReading, valueAt } from '@/lib/trendData';
import type { Stage } from './chart/stage';

/** The forecasts of the pens on the stage, and how far they go. */
export function useForecasts(stage: Stage, orgId: number, ids: number[], on: boolean, answer: HistoryAnswer | undefined): { end: number; found: number; settled: boolean; byTag: ReadonlyMap<number, TagForecast> } {
    const answers = useQueries({
        queries: (on ? ids : []).map(id => ({
            queryKey: ['trend-forecast', orgId, id], queryFn: () => forecastApi.getTagForecast(id), staleTime: 5 * 60_000, refetchInterval: 5 * 60_000, retry: 1,
        })),
        combine: r => ({ data: r.map(x => x.data), settled: r.every(x => !x.isLoading) }),
    });
    const { data, settled } = answers;
    useEffect(() => {
        // Joined to the last value on screen: again whenever there is a newer answer.
        const known = new Set(answer?.series.map(s => s.id));
        stage.forecasts = new Map((on ? data : []).filter(isDrawable).filter(fc => known.has(fc.tag_id)).map(fc => {
            const tr = stage.traces.get(fc.tag_id);
            const v = tr && valueAt(tr, tr.known);
            return [fc.tag_id, forecastCurve(fc, lastReading(tr) ?? (tr && v && v.value !== null ? { time: tr.known, value: v.value } : null))];
        }));
        stage.changed();
    }, [stage, on, data, answer]);
    return useMemo(() => ({
        end: on ? forecastEnd(data) : 0, found: data.filter(isDrawable).length, settled,
        byTag: new Map(data.filter(x => x !== undefined).map(x => [x.tag_id, x])),
    }), [on, data, settled]);
}
