import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import ReactECharts from 'echarts-for-react';
import type { EChartsOption } from 'echarts';
import { Card, CardHeader, CardTitle } from '@/components/ui/card';
import { NativeSelect } from '@/components/ui/native-select';
import { ErrorState } from '@/components/ui/page-state';
import { Skeleton } from '@/components/ui/skeleton';
import { InfoTip, KpiGrid, KpiTile, Section } from '@/components/verticals/kit';
import { energyApi, type Baseline, type CusumReport } from '@/api/energy';
import { chartBase, themedAxis, useChartTheme } from '@/hooks/useChartTheme';
import { fmt } from '@/lib/energyFormat';
import { dayText } from './period';
import { useModelReason } from './modelReason';

/** Measured against expected, and under it on its own scale how much has been saved so far. */
function CusumChart({ data, lang }: { data: CusumReport; lang: string }) {
    const { t } = useTranslation();
    const ct = useChartTheme();
    const option = useMemo<EChartsOption>(() => {
        const base = chartBase(ct);
        const pts = data.points;
        const days = pts.map((p) => dayText(p.day, lang));
        const number = { formatter: (v: number) => fmt(v, 0, lang) };
        const y = (name: string, gridIndex: number) => themedAxis(ct, {
            type: 'value' as const, gridIndex, name, nameLocation: 'end' as const, nameTextStyle: { align: 'left' as const }, splitNumber: gridIndex ? 2 : 4, axisLabel: number,
        });
        return {
            ...base,
            tooltip: { ...base.tooltip, trigger: 'axis', valueFormatter: (v) => `${fmt(Number(v), 0, lang)} ${data.unit}` },
            axisPointer: { link: [{ xAxisIndex: 'all' }] },
            legend: { ...base.legend, top: 0, left: 0, data: [t('energy.actual'), t('energy.expected')] },
            grid: [{ left: 72, right: 8, top: 64, height: 170 }, { left: 72, right: 8, top: 296, height: 84 }],
            xAxis: [
                themedAxis(ct, { type: 'category' as const, gridIndex: 0, data: days, axisLabel: { show: false }, axisTick: { show: false } }),
                themedAxis(ct, { type: 'category' as const, gridIndex: 1, data: days, axisTick: { show: false }, axisLine: { onZero: false } }),
            ],
            yAxis: [y(data.unit, 0), y(t('energy.cusum'), 1)],
            series: [
                { name: t('energy.actual'), type: 'bar', barMaxWidth: 24, data: pts.map((p) => p.actual), itemStyle: { color: ct.series[0] } },
                { name: t('energy.expected'), type: 'line', symbol: 'none', data: pts.map((p) => p.expected), itemStyle: { color: ct.text }, lineStyle: { color: ct.text, width: 1.5 } },
                { name: t('energy.cusum'), type: 'line', symbol: 'none', xAxisIndex: 1, yAxisIndex: 1, data: pts.map((p) => p.cusum), itemStyle: { color: ct.series[0] }, lineStyle: { width: 1.5 }, areaStyle: { opacity: 0.12 } },
            ],
        };
    }, [data, lang, t, ct]);
    return <div role="img" aria-label={t('energy.enpi_title')}><ReactECharts option={option} style={{ height: 412 }} notMerge /></div>;
}

/** How the plant is doing against its model: the same meters, the same days, had nothing changed. */
export function BaselineReport({ baselines, lang }: { baselines: Baseline[]; lang: string }) {
    const { t } = useTranslation();
    const reason = useModelReason();
    const [picked, setPicked] = useState<number | null>(null);
    const chosen = picked ?? baselines.find((b) => b.model)?.id ?? baselines[0]?.id ?? null;
    const baseline = baselines.find((b) => b.id === chosen);
    const { data, isLoading, error, refetch } = useQuery({
        queryKey: ['energy-cusum', chosen],
        queryFn: () => energyApi.cusum(chosen as number),
        enabled: !!baseline?.model,
    });
    const settings = <Link to="/settings/modules/energy?tab=enpi" className="font-medium text-primary hover:underline">{t('energy.open_baselines')}</Link>;
    const model = data?.baseline.model;
    // Totals over no day at all are not zero: they are not there.
    const known = (v: number) => (data?.points.length ? v : null);
    return (
        <Section title={t('energy.enpi_title')} description={t('energy.baseline_help')} actions={baselines.length > 1 && (
            <NativeSelect value={chosen ?? ''} aria-label={t('energy.baseline')} onChange={(e) => setPicked(Number(e.target.value) || null)}>
                {baselines.map((b) => <option key={b.id} value={b.id}>{b.name}</option>)}
            </NativeSelect>
        )}>
            {!baseline ? <Card className="p-4 text-sm text-muted-foreground">{t('energy.no_baselines')} {settings}</Card>
                : !baseline.model ? <Card className="p-4 text-sm text-muted-foreground">{t('energy.no_model', { name: baseline.name })} {reason(baseline.reason)} {settings}</Card>
                    : error ? <ErrorState error={error} onRetry={() => void refetch()} />
                        : isLoading || !data ? <Skeleton className="h-80 w-full" /> : (
                            <>
                                <KpiGrid className="md:grid-cols-5 xl:grid-cols-5">
                                    <KpiTile label={t('energy.savings')} value={fmt(data.savings_pct, 1, lang)} unit="%" help={t('vx.energy.kpi.savings')}
                                        // More than the model's own error over the expected: worth a look.
                                        tone={model && (data.savings_pct ?? 0) < -model.cv_rmse * 100 ? 'warning' : undefined} />
                                    <KpiTile label={t('energy.actual')} value={fmt(known(data.actual), 0, lang)} unit={data.unit} />
                                    <KpiTile label={t('energy.expected')} value={fmt(known(data.expected), 0, lang)} unit={data.unit} />
                                    <KpiTile label="R²" value={fmt(model?.r2, 3, lang)} help={t('vx.energy.kpi.model')} />
                                    <KpiTile label="CV(RMSE)" value={fmt((model?.cv_rmse ?? 0) * 100, 1, lang)} unit="%" help={t('vx.energy.kpi.model')} className="max-md:col-span-2" />
                                </KpiGrid>
                                <Card>
                                    <CardHeader className="flex-row items-center gap-1 space-y-0"><CardTitle>{baseline.name}</CardTitle><InfoTip label={t('energy.cusum')}>{t('energy.cusum_help')}</InfoTip></CardHeader>
                                    <div className="px-4 pb-4">
                                        <CusumChart data={data} lang={lang} />
                                        {data.skipped_days > 0 && <p className="mt-2 text-xs text-muted-foreground">{t('vx.energy.skipped_days', { count: data.skipped_days })}</p>}
                                    </div>
                                </Card>
                            </>
                        )}
        </Section>
    );
}
