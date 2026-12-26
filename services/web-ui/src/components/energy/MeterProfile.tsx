import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import ReactECharts from 'echarts-for-react';
import type { EChartsOption } from 'echarts';
import { ChevronLeft, ChevronRight } from '@/components/icons';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { ErrorState } from '@/components/ui/page-state';
import { Skeleton } from '@/components/ui/skeleton';
import { KpiGrid, KpiTile, PartNote } from '@/components/verticals/kit';
import { energyApi, type Meter } from '@/api/energy';
import { chartBase, themedAxis, useChartTheme } from '@/hooks/useChartTheme';
import { isPartial } from '@/lib/coverage';
import { fmt } from '@/lib/energyFormat';
import { formatClock } from '@/lib/historyFormat';
import { useCarrierUnits } from './common';
import { addDays, dayText } from './period';

/** One day of a meter, quarter hour by quarter hour: the load curve, with the power it should stay under. */
export function MeterProfile({ meter, onClose }: { meter: Meter; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language?.startsWith('en') ? 'en' : 'it';
    const ct = useChartTheme();
    const units = useCarrierUnits();
    // Without a day it is today at the meter's site, which the server knows.
    const [picked, setDay] = useState('');
    const of = (day: string) => ({ queryKey: ['energy-profile', meter.id, day], queryFn: () => energyApi.profile(meter.id, day || undefined) });
    const today = useQuery(of('')).data?.day ?? '';
    const { data, isLoading, error, refetch, dataUpdatedAt } = useQuery(of(picked));
    const day = picked || today;
    const kw = meter.carrier === 'electricity';
    const unit = kw ? 'kW' : units[meter.carrier] ?? '';
    const threshold = kw ? meter.peak_threshold_kw ?? meter.contracted_kw : null;
    const points = useMemo(() => (data?.points ?? []).map((p) => ({
        // The site's clock, whatever the clock of who is looking.
        at: formatClock(Date.parse(p.start), data?.timezone || 'UTC', lang, 'minute'),
        value: kw ? p.average_kw : p.quantity, quantity: p.quantity ?? 0,
    })), [data, kw, lang]);
    const measured = points.filter((p) => p.value !== null) as { at: string; value: number; quantity: number }[];
    const top = measured.reduce<{ at: string; value: number } | null>((m, p) => (!m || p.value > m.value ? p : m), null);

    // How much of the day, up to when it was read, the total is of.
    const known = (data?.points ?? []).reduce((s, p) => {
        const past = Math.min(Math.max((dataUpdatedAt - Date.parse(p.start)) / 1000, 0), 900);
        return { s: s.s + Math.min(p.known_s, past), of: s.of + past };
    }, { s: 0, of: 0 });
    const coverage = known.of > 0 ? known.s / known.of : null;

    const option = useMemo<EChartsOption>(() => {
        const base = chartBase(ct);
        return {
            ...base,
            tooltip: { ...base.tooltip, trigger: 'axis', valueFormatter: (v) => (v == null ? '–' : `${fmt(Number(v), 1, lang)} ${unit}`) },
            legend: { show: false },
            grid: { left: 4, right: 12, top: 32, bottom: 0, containLabel: true },
            xAxis: themedAxis(ct, { type: 'category' as const, data: points.map((p) => p.at), axisTick: { show: false }, axisLabel: { interval: 15 } }),
            yAxis: themedAxis(ct, {
                type: 'value' as const, name: unit, nameTextStyle: { align: 'right' as const }, splitNumber: 4,
                max: threshold ? (v: { max: number }) => Math.ceil(Math.max(v.max, threshold) * 1.1) : undefined,
                axisLabel: { showMaxLabel: false, formatter: (v: number) => v.toLocaleString(lang, { maximumFractionDigits: 2 }) },
            }),
            series: [{
                name: meter.name, type: 'line', step: 'start', symbol: 'none', data: points.map((p) => p.value),
                itemStyle: { color: ct.series[0] }, lineStyle: { width: 1.5 }, areaStyle: { opacity: 0.12 },
                markLine: threshold ? {
                    silent: true, symbol: 'none', data: [{ yAxis: threshold }], lineStyle: { color: ct.text, type: 'dashed', width: 1 },
                    label: { formatter: `${t('energy.peak_threshold')} ${fmt(threshold, 0, lang)} kW`, position: 'insideStartTop', color: ct.text, fontSize: 13 },
                } : undefined,
            }],
        };
    }, [points, meter.name, unit, threshold, lang, t, ct]);

    return (
        <Dialog open onOpenChange={(v) => !v && onClose()}>
            <DialogContent className="max-w-4xl">
                <DialogHeader><DialogTitle>{meter.name}{day && `, ${dayText(day, lang, { weekday: 'long', day: 'numeric', month: 'long' })}`}</DialogTitle></DialogHeader>
                <div className="flex flex-wrap items-center gap-1">
                    <IconButton icon={ChevronLeft} label={t('energy.meters.day_before')} variant="outline" disabled={!day} onClick={() => setDay(addDays(day, -1))} />
                    <Input type="date" className="w-44" aria-label={t('energy.meters.profile_day')} value={day} onChange={(e) => e.target.value && setDay(e.target.value)} />
                    <IconButton icon={ChevronRight} label={t('energy.meters.day_after')} variant="outline" disabled={day >= today} onClick={() => setDay(addDays(day, 1))} />
                    {data?.timezone && data.timezone !== Intl.DateTimeFormat().resolvedOptions().timeZone && (
                        <span className="ml-2 text-sm text-muted-foreground">{t('energy.meters.clock_of', { zone: data.timezone })}</span>
                    )}
                </div>
                {error ? <ErrorState error={error} onRetry={() => void refetch()} /> : isLoading ? <Skeleton className="h-96 w-full" /> : measured.length === 0 ? (
                    <p className="grid h-60 place-items-center rounded-lg border text-sm text-muted-foreground">{t('energy.meters.no_profile')}</p>
                ) : (
                    <>
                        <KpiGrid className="sm:grid-cols-3 md:grid-cols-3 xl:grid-cols-3">
                            <KpiTile className="max-sm:col-span-2" label={t('energy.meters.day_total')} value={fmt(points.reduce((s, p) => s + p.quantity, 0), 1, lang)} unit={units[meter.carrier]}
                                period={isPartial(coverage) && <PartNote coverage={coverage} />} />
                            <KpiTile label={t('energy.meters.day_top')} value={fmt(top?.value, 1, lang)} unit={unit} period={top ? t('energy.meters.at_time', { time: top.at }) : undefined}
                                tone={threshold && top && top.value > threshold ? 'critical' : undefined} />
                            <KpiTile label={t('energy.meters.day_mean')} value={fmt(measured.reduce((s, p) => s + p.value, 0) / measured.length, 1, lang)} unit={unit} />
                        </KpiGrid>
                        <div role="img" aria-label={t('energy.meters.profile')}><ReactECharts option={option} style={{ height: 300 }} notMerge /></div>
                    </>
                )}
            </DialogContent>
        </Dialog>
    );
}
