import { useMemo } from 'react';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { CartesianGrid, Legend, Line, LineChart, ReferenceLine, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts';
import { oeeApi, type OEEHistoryAnswer, type OEEHistoryRow } from '@/api/dashboard';
import { Gauge } from '@/components/icons';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState } from '@/components/ui/page-state';
import { Skeleton } from '@/components/ui/skeleton';
import { useChartTheme } from '@/hooks/useChartTheme';
import { dayOf, dayTicks, formatMinutes, formatNumber, formatPercent, OEE_FACTORS, OEE_PERIODS, onClock, standsAlone, trendPoints, whyNoOee, type OEEPeriodName, type OEETrendPoint } from '@/lib/oee';
import { cn } from '@/lib/utils';
import { PlantClock } from './AnalysisBar';

const KEYS = ['oee', ...OEE_FACTORS] as const;

/** The OEE and its factors over a period: by the hour for a week, by the day beyond. What is not known is a hole. */
export function OEEHistoryChart({ line, period, target }: { line: number | null; period: OEEPeriodName; target?: number }) {
    const { t } = useTranslation();
    const { from, bucket } = OEE_PERIODS[period];
    const { data, isPending, isError, error, refetch, isPlaceholderData } = useQuery({
        queryKey: ['oee-history-v2', line, period],
        queryFn: ({ signal }) => oeeApi.historyV2({ profile_id: line, from, bucket }, signal),
        placeholderData: keepPreviousData,
        refetchInterval: 5 * 60_000,
    });
    const known = data?.rows.some((r) => r.oee !== null || r.availability !== null || r.quality !== null);
    return (
        <Card>
            <CardHeader><CardTitle>{t(bucket === 'hour' ? 'oee.history_by_hour' : 'oee.history_by_day')}</CardTitle></CardHeader>
            <CardContent className="space-y-3">
                {isPending ? <Skeleton className="h-80 w-full" />
                    : isError && !data ? <ErrorState title={t('oee.history_error')} error={error} onRetry={() => void refetch()} />
                        : !data || !known ? <EmptyState icon={Gauge} title={t('oee.history_empty')} description={t('oee.history_empty_hint')} />
                            : (
                                <div className={cn(isPlaceholderData && 'opacity-60')}>
                                    <Curves data={data} target={target} />
                                </div>
                            )}
                <PlantClock tz={data?.tz} at={data?.to} />
            </CardContent>
        </Card>
    );
}

function Curves({ data, target }: { data: OEEHistoryAnswer; target?: number }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const theme = useChartTheme();
    const points = useMemo(() => trendPoints(data.rows), [data]);
    const from = points[0]?.at ?? Date.parse(data.from), to = points[points.length - 1]?.at ?? Date.parse(data.to);
    const ticks = useMemo(() => dayTicks(from, to, data.tz, 7), [from, to, data.tz]);
    const axis = { stroke: theme.grid, tick: { fontSize: 13, fill: theme.muted }, tickLine: false };
    const dot = (key: (typeof KEYS)[number], colour: string) => function Dot({ cx, cy, index }: { cx?: number; cy?: number; index?: number }) {
        const alone = index !== undefined && cx !== undefined && cy !== undefined && standsAlone(points, index, key);
        return alone ? <circle key={index} cx={cx} cy={cy} r={3} fill={colour} /> : <g key={index} />;
    };
    return (
        <div role="img" aria-label={t('oee.chart_label', { from: dayOf(data.rows[0]?.date ?? data.from.slice(0, 10), lang), to: dayOf(data.to.slice(0, 10), lang) })}>
            <ResponsiveContainer width="100%" height={340}>
                <LineChart data={points} margin={{ top: 8, right: 12, left: -12, bottom: 0 }}>
                    <CartesianGrid stroke={theme.grid} vertical={false} />
                    <XAxis dataKey="at" type="number" scale="time" domain={[from, to]} ticks={ticks} {...axis}
                        tickFormatter={(at: number) => onClock(at, data.tz, lang, { day: '2-digit', month: '2-digit' })} />
                    <YAxis domain={[0, 100]} ticks={[0, 25, 50, 75, 100]} {...axis} axisLine={false} tickFormatter={(v: number) => `${v}%`} />
                    <Tooltip cursor={{ stroke: theme.muted }} isAnimationActive={false}
                        content={({ active, payload }) => {
                            const row = (payload?.[0]?.payload as OEETrendPoint | undefined)?.row;
                            return active && row ? <Told row={row} tz={data.tz} colours={theme.series} /> : null;
                        }} />
                    <Legend itemSorter={(item) => KEYS.findIndex((key) => key === item.dataKey)} iconType="plainline" wrapperStyle={{ fontSize: 14, paddingTop: 8 }} formatter={(name) => <span className="text-foreground">{name}</span>} />
                    {target !== undefined && target > 0 && (
                        <ReferenceLine y={target} stroke={theme.text} strokeDasharray="4 4"
                            label={{ value: t('oee.target_line', { value: formatNumber(target, 0, lang) }), position: 'insideBottomLeft', fontSize: 13, fill: theme.text }} />
                    )}
                    {/* The OEE last: over the others. */}
                    {[...KEYS].reverse().map((key) => {
                        const i = KEYS.indexOf(key), colour = theme.series[i];
                        return (
                            <Line key={key} dataKey={key} type="linear" name={key === 'oee' ? 'OEE' : t(`oee.${key}`)} stroke={colour}
                                strokeWidth={key === 'oee' ? 2.5 : 1.25} dot={dot(key, colour)} activeDot={{ r: 4 }} isAnimationActive={false} connectNulls={false} />
                        );
                    })}
                </LineChart>
            </ResponsiveContainer>
        </div>
    );
}

/** Which hour, day or shift a row is, on the plant's clock. */
export function rowTitle(r: OEEHistoryRow, tz: string, lang: string): string {
    const day = dayOf(r.date, lang);
    if (r.bucket_size === 'day' || !r.bucket_end) return day;
    const clock = (at: string) => onClock(at, tz, lang, { hour: '2-digit', minute: '2-digit' });
    return `${day}, ${clock(r.bucket_start)}–${clock(r.bucket_end)}`;
}

function Told({ row, tz, colours }: { row: OEEHistoryRow; tz: string; colours: string[] }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const why = whyNoOee(row);
    return (
        <div className="rounded-md border border-input bg-popover px-3 py-2 text-sm shadow-md">
            <p className="font-medium">{rowTitle(row, tz, lang)}{row.ongoing && `, ${t('oee.ongoing')}`}</p>
            {why && <p className="text-muted-foreground">{t(`oee.why_${why}`)}</p>}
            {why !== 'off_shift' && (
                <dl className="mt-1 space-y-0.5">
                    {KEYS.map((key, i) => row[key] !== null && (
                        <div key={key} className="flex items-center gap-2">
                            <span className="h-0.5 w-3.5 shrink-0" style={{ background: colours[i] }} aria-hidden />
                            <dt className="mr-3">{key === 'oee' ? 'OEE' : t(`oee.${key}`)}</dt>
                            <dd className="ml-auto font-medium">{formatPercent(row[key], 1, lang)}</dd>
                        </div>
                    ))}
                    {row.coverage !== null && row.known_min > 0 && <Fact label={t('oee.downtime')} value={formatMinutes(row.downtime_min, lang)} />}
                    {row.pieces_produced !== null && <Fact label={t('oee.pieces_produced')} value={formatNumber(row.pieces_produced, 0, lang)} />}
                    {row.coverage !== null && row.coverage < 95 && <Fact label={t('oee.known_time')} value={formatPercent(row.coverage, 0, lang)} />}
                </dl>
            )}
        </div>
    );
}

const Fact = ({ label, value }: { label: string; value: string }) => (
    <div className="flex justify-between gap-6 text-muted-foreground"><dt>{label}</dt><dd>{value}</dd></div>
);
