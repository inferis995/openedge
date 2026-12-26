import { useQuery } from '@tanstack/react-query';
import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import ReactECharts from 'echarts-for-react';
import type { EChartsOption } from 'echarts';
import { TrendingUp } from '@/components/icons';

import { oeeApi, OEEHistoryRow } from '@/api/dashboard';
import { Card, CardTitle } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState } from '@/components/ui/page-state';
import { Skeleton } from '@/components/ui/skeleton';
import { chartBase, themedAxis, useChartTheme, type ChartTheme } from '@/hooks/useChartTheme';
import { AnalysisBar, num } from './shared';

// The history of a profile, or of the whole plant, from /api/oee/history-v2:
// the hourly and daily figures the server has already saved, so a long window
// costs nothing. OEE first and large; under it the three factors that make it,
// on the same scale, to see which one moved.

interface Props {
    profileId: number | null; // null = the whole plant
    target?: number;
    picker?: ReactNode;
    onExport?: () => void;
}

type Range = '7d' | '30d' | '90d';

const RANGE_CONFIG: Record<Range, { days: number; bucket: 'hour' | 'day'; label: string }> = {
    '7d':  { days: 7,  bucket: 'hour', label: 'oee.range_7d' },
    '30d': { days: 30, bucket: 'day',  label: 'oee.range_30d' },
    '90d': { days: 90, bucket: 'day',  label: 'oee.range_90d' },
};

type Metric = 'oee' | 'availability' | 'performance' | 'quality';
const FACTORS: Metric[] = ['availability', 'performance', 'quality'];

/** A hole in the data stays a hole: no line drawn across a night without production. */
const points = (rows: OEEHistoryRow[], metric: Metric, stepMs: number): [number, number | null][] => {
    const out: [number, number | null][] = [];
    for (const r of rows) {
        const at = Date.parse(r.bucket_start);
        const prev = out[out.length - 1];
        if (prev && at - prev[0] > stepMs * 1.5) out.push([prev[0] + stepMs, null]);
        out.push([at, Math.round(r[metric] * 10) / 10]);
    }
    return out;
};

function lineOption({ c, data, name, lang, bucket, target, small }: {
    c: ChartTheme; data: [number, number | null][]; name: string; lang: string; bucket: 'hour' | 'day';
    target?: number; small?: boolean;
}): EChartsOption {
    const day = (ms: number) => new Date(ms).toLocaleDateString(lang, { day: 'numeric', month: 'short' });
    return {
        ...chartBase(c),
        legend: { show: false },
        grid: { left: 44, right: 12, top: 10, bottom: 24 },
        tooltip: {
            ...chartBase(c).tooltip, trigger: 'axis',
            axisPointer: { type: 'line', lineStyle: { color: c.muted, width: 1 } },
            formatter: (p: unknown) => {
                const v = (p as { value: [number, number | null] }[])[0]?.value;
                if (!v || v[1] === null) return '';
                const when = bucket === 'hour'
                    ? new Date(v[0]).toLocaleString(lang, { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })
                    : day(v[0]);
                return `${when}<br/>${name} <b>${num(v[1], lang, 1)}%</b>`;
            },
        },
        xAxis: themedAxis(c, {
            type: 'time' as const, splitLine: { show: false }, axisTick: { show: false }, splitNumber: small ? 3 : 7, minInterval: 86400_000,
            axisLabel: { formatter: (v: number) => day(v), hideOverlap: true },
        }),
        yAxis: themedAxis(c, {
            type: 'value' as const, min: 0, max: 100, interval: small ? 50 : 25, axisLine: { show: false },
            axisLabel: { formatter: '{value}%' },
        }),
        series: [{
            type: 'line', name, data, connectNulls: false, showSymbol: data.length <= 31, symbolSize: 5, symbol: 'circle',
            lineStyle: { width: small ? 1.5 : 2, color: c.series[0] }, itemStyle: { color: c.series[0] },
            markLine: target ? {
                silent: true, symbol: 'none', lineStyle: { color: c.text, type: 'dashed', width: 1 },
                label: { show: false },
                data: [{ yAxis: target }],
            } : undefined,
        }],
    };
}

export const OEEHistoryChart = ({ profileId, target, picker, onExport }: Props) => {
    const { t, i18n } = useTranslation();
    const c = useChartTheme();
    const [range, setRange] = useState<Range>('7d');
    const cfg = RANGE_CONFIG[range];

    const { data, isLoading, isError, error, refetch } = useQuery({
        queryKey: ['oee-history-v2', profileId, range],
        // Window computed at fetch time: reading the clock during render is impure.
        queryFn: () => {
            const now = Date.now();
            return oeeApi.historyV2({
                profile_id: profileId,
                from: new Date(now - cfg.days * 86400_000).toISOString(),
                to: new Date(now).toISOString(),
                bucket: cfg.bucket,
            });
        },
    });

    // The endpoint once answered 200 with an empty body (NaN poisoned the JSON):
    // r.data was "" and "".map crashed the whole tab. Only arrays render.
    const rows = Array.isArray(data) ? [...data].sort((a, b) => a.bucket_start.localeCompare(b.bucket_start)) : [];
    const stepMs = cfg.bucket === 'hour' ? 3600_000 : 86400_000;
    const common = { c, lang: i18n.language, bucket: cfg.bucket };

    return (
        <div className="space-y-4">
            <AnalysisBar picker={picker} range={range} onRange={setRange} onExport={onExport}
                ranges={(Object.keys(RANGE_CONFIG) as Range[]).map((r) => ({ value: r, label: t(RANGE_CONFIG[r].label) }))}
                help={t('oee.history_help')} />
            <Card>
                {isLoading ? (
                    <div className="p-4" aria-busy="true"><Skeleton className="h-72 w-full" /></div>
                ) : isError ? (
                    <ErrorState title={t('oee.history_error')} error={error} onRetry={() => void refetch()} className="border-0" />
                ) : rows.length === 0 ? (
                    <EmptyState icon={TrendingUp} title={t('oee.history_empty')} description={t('oee.history_empty_hint')} />
                ) : (
                    <>
                        <div className="p-4 pb-2">
                            <div className="mb-2 flex items-baseline justify-between gap-3">
                                <CardTitle>OEE</CardTitle>
                                {target ? (
                                    <p className="flex items-center gap-2 text-sm text-muted-foreground">
                                        <span className="w-6 border-t border-dashed border-foreground" aria-hidden />{t('oee.target_line', { value: target })}
                                    </p>
                                ) : null}
                            </div>
                            <ReactECharts style={{ height: 260 }} notMerge aria-label={t('oee.history_title')}
                                option={lineOption({ ...common, name: 'OEE', data: points(rows, 'oee', stepMs), target })} />
                        </div>
                        <div className="grid border-t max-md:divide-y md:grid-cols-3 md:divide-x">
                            {FACTORS.map((m) => (
                                <div key={m} className="min-w-0 p-4 pb-2">
                                    <h4 className="mb-1 text-sm font-medium">{t(`oee.${m}`)}</h4>
                                    <ReactECharts style={{ height: 130 }} notMerge option={lineOption({ ...common, name: t(`oee.${m}`), data: points(rows, m, stepMs), small: true })} />
                                </div>
                            ))}
                        </div>
                    </>
                )}
            </Card>
        </div>
    );
};
