import { useMemo } from 'react';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import ReactECharts from 'echarts-for-react';
import type { EChartsOption } from 'echarts';
import { oeeApi, type OEEFactor, type OEEHistoryAnswer, type OEEHistoryRow } from '@/api/dashboard';
import { TrendingUp } from '@/components/icons';
import { Card, CardTitle } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState } from '@/components/ui/page-state';
import { Skeleton } from '@/components/ui/skeleton';
import { chartBase, themedAxis, useChartTheme, type ChartTheme } from '@/hooks/useChartTheme';
import {
    dayOf, formatMinutes, formatNumber, formatPercent, OEE_FACTORS, OEE_PERIODS, rowTitle, standsAlone, tickLabel, timeTicks, trendPoints, whyNoOee,
    type OEEPeriodName, type OEETrendPoint,
} from '@/lib/oee';
import { cn } from '@/lib/utils';
import { PlantClock } from './AnalysisBar';

type Metric = 'oee' | OEEFactor;
const METRICS: Metric[] = ['oee', ...OEE_FACTORS];

/** The OEE over a period, by the hour for a week and by the day beyond; under it the three factors that make it. What is not known is a hole. */
export function OEEHistoryChart({ line, period, target }: { line: number | null; period: OEEPeriodName; target?: number }) {
    const { t, i18n } = useTranslation();
    const { from, bucket } = OEE_PERIODS[period];
    const { data, isPending, isError, error, refetch, isPlaceholderData } = useQuery({
        queryKey: ['oee-history-v2', line, period],
        queryFn: ({ signal }) => oeeApi.historyV2({ profile_id: line, from, bucket }, signal),
        placeholderData: keepPreviousData,
        refetchInterval: 5 * 60_000,
    });
    const known = data?.rows.some((r) => METRICS.some((m) => r[m] !== null));
    return (
        <div className="space-y-3">
            <Card>
                {isPending ? <div className="p-4" aria-busy="true"><Skeleton className="h-72 w-full" /></div>
                    : isError && !data ? <ErrorState title={t('oee.history_error')} error={error} onRetry={() => void refetch()} className="border-0" />
                        : !data || !known ? <EmptyState icon={TrendingUp} title={t('oee.history_empty')} description={t('oee.history_empty_hint')} />
                            : (
                                <div className={cn('@container', isPlaceholderData && 'opacity-60')}>
                                    <div className="p-4 pb-2">
                                        <div className="mb-2 flex flex-wrap items-baseline justify-between gap-x-3">
                                            <CardTitle>{t(data.rows[0]?.bucket_size === 'day' ? 'oee.history_by_day' : 'oee.history_by_hour')}</CardTitle>
                                            {target !== undefined && (
                                                <p className="flex items-center gap-2 text-sm text-muted-foreground">
                                                    <span className="w-6 border-t border-dashed border-foreground" aria-hidden />
                                                    {t('oee.target_of', { value: formatPercent(target, Number.isInteger(target) ? 0 : 1, i18n.language) })}
                                                </p>
                                            )}
                                        </div>
                                        <Curve data={data} metric="oee" target={target} />
                                    </div>
                                    <div className="grid border-t @max-2xl:divide-y @2xl:grid-cols-3 @2xl:divide-x">
                                        {OEE_FACTORS.map((m) => (
                                            <div key={m} className="min-w-0 p-4 pb-2">
                                                <h4 className="mb-1 text-sm font-medium">{t(`oee.${m}`)}</h4>
                                                {data.rows.some((r) => r[m] !== null)
                                                    ? <Curve data={data} metric={m} />
                                                    : <p className="flex h-[130px] items-center justify-center text-sm text-muted-foreground">{t(measured(data.rows, m) ? 'oee.no_data' : 'oee.not_measured')}</p>}
                                            </div>
                                        ))}
                                    </div>
                                </div>
                            )}
            </Card>
            <PlantClock tz={data?.tz} at={data?.to} />
        </div>
    );
}

/** Whether a factor has something to be measured with, although it said nothing. */
const measured = (rows: OEEHistoryRow[], m: OEEFactor) => rows.some((r) => r[`${m}_source`] !== undefined && r[`${m}_source`] !== 'none');

function Curve({ data, metric, target }: { data: OEEHistoryAnswer; metric: Metric; target?: number }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const theme = useChartTheme();
    const option = useMemo(() => curveOption({ c: theme, data, metric, target, lang, t }), [theme, data, metric, target, lang, t]);
    const label = t('oee.chart_label', { of: metric === 'oee' ? 'OEE' : t(`oee.${metric}`), from: dayOf(data.rows[0]?.date ?? data.from.slice(0, 10), lang), to: dayOf(data.to.slice(0, 10), lang) });
    return (
        <div role="img" aria-label={label}>
            <ReactECharts style={{ height: metric === 'oee' ? 260 : 130 }} notMerge option={option} />
        </div>
    );
}

function curveOption({ c, data, metric, target, lang, t }: {
    c: ChartTheme; data: OEEHistoryAnswer; metric: Metric; target?: number; lang: string; t: TFunction;
}): EChartsOption {
    const small = metric !== 'oee';
    const points = trendPoints(data.rows);
    const from = points[0]?.at ?? Date.parse(data.from), to = points[points.length - 1]?.at ?? Date.parse(data.to);
    // The days begin at the plant's midnight, wherever the reader is.
    const ticks = timeTicks(from, to, data.tz, small ? 3 : 7);
    const few = points.length <= 31;
    const name = small ? t(`oee.${metric}`) : 'OEE';
    return {
        ...chartBase(c),
        legend: { show: false },
        grid: { left: 44, right: 12, top: 10, bottom: 24 },
        tooltip: {
            ...chartBase(c).tooltip, trigger: 'axis',
            axisPointer: { type: 'line', lineStyle: { color: c.muted, width: 1 } },
            formatter: (p: unknown) => told(points[(p as { dataIndex: number }[])[0]?.dataIndex], metric, data.tz, lang, t),
        },
        xAxis: themedAxis(c, {
            type: 'time' as const, min: from, max: to, splitLine: { show: false }, axisTick: { show: false },
            axisLabel: { customValues: ticks, hideOverlap: true, formatter: (v: number) => tickLabel(v, data.tz, lang) },
        }),
        yAxis: themedAxis(c, {
            type: 'value' as const, min: 0, max: 100, interval: small ? 50 : 25, axisLine: { show: false },
            axisLabel: { formatter: '{value}%' },
        }),
        series: [{
            type: 'line', name, connectNulls: false, showAllSymbol: true,
            // Between two holes a line has nothing to join: that point is a dot.
            data: points.map((p, i) => ({ value: [p.at, p[metric]], symbol: few || standsAlone(points, i, metric) ? 'circle' : 'none' })),
            symbolSize: 5, lineStyle: { width: small ? 1.5 : 2, color: c.series[0] }, itemStyle: { color: c.series[0] },
            markLine: target !== undefined ? {
                silent: true, symbol: 'none', animation: false, lineStyle: { color: c.text, type: 'dashed', width: 1 }, label: { show: false }, data: [{ yAxis: target }],
            } : undefined,
        }],
    };
}

/** What a point is: when, the figure, and on the OEE what it is made of; or why there is none. */
function told(p: OEETrendPoint | undefined, metric: Metric, tz: string, lang: string, t: TFunction): string {
    const row = p?.row;
    if (!row) return '';
    const line = (name: string, value: string, strong = false) =>
        `<div style="display:flex;justify-content:space-between;gap:24px"><span>${name}</span>${strong ? `<b>${value}</b>` : `<span>${value}</span>`}</div>`;
    const title = `<div>${rowTitle(row, tz, lang)}${row.ongoing ? `, ${t('oee.ongoing')}` : ''}</div>`;
    const why = whyNoOee(row);
    if (metric !== 'oee') return title + (row[metric] === null ? (why ? t(`oee.why_${why}`) : t('oee.no_data')) : line(t(`oee.${metric}`), formatPercent(row[metric], 1, lang), true));
    return [
        title,
        why && `<div>${t(`oee.why_${why}`)}</div>`,
        row.oee !== null && line('OEE', formatPercent(row.oee, 1, lang), true),
        ...(why === 'off_shift' ? [] : [
            ...OEE_FACTORS.map((f) => row[f] !== null && line(t(`oee.${f}`), formatPercent(row[f], 1, lang))),
            row.coverage !== null && row.known_min > 0 && line(t('oee.downtime'), formatMinutes(row.downtime_min, lang)),
            row.pieces_produced !== null && line(t('oee.pieces_produced'), formatNumber(row.pieces_produced, 0, lang)),
            row.coverage !== null && row.coverage < 95 && line(t('oee.known_time'), formatPercent(row.coverage, 0, lang)),
        ]),
    ].filter(Boolean).join('');
}
