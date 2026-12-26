import { useMemo, useState } from 'react';
import { useQueries, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import ReactECharts from 'echarts-for-react';
import type { EChartsOption } from 'echarts';
import { Download, Gauge, Network, Settings2, Zap } from '@/components/icons';
import { toast } from 'sonner';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { sitesApi } from '@/api/sites';
import {
    bandTotals, energyApi, monthPeriod, sankeyOf, saveBlob, unmeteredShare,
    type Amount, type BalanceNode, type CarrierKey, type Period,
} from '@/api/energy';
import { PeriodPicker, Tile } from '@/components/energy/common';
import { coverageText, isPartial } from '@/lib/coverage';
import { apiError, fmt, money } from '@/lib/energyFormat';
import { cn } from '@/lib/utils';
import { PageHeader } from '@/components/ui/page-header';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { KpiGrid, Section } from '@/components/verticals/kit';
import { chartBase, themedAxis, useChartTheme } from '@/hooks/useChartTheme';
import { periodText } from '@/lib/verticals';
import { NativeSelect } from '@/components/ui/native-select';

function BalanceRows({ node, depth, bands, lang }: { node: BalanceNode; depth: number; bands: string[]; lang: string }) {
    const { t } = useTranslation();
    const partly = (a: Amount) => isPartial(a.coverage) && (
        <span className="block text-xs font-normal text-status-warning">{t('vx.data_for', { value: coverageText(a.coverage, lang) })}</span>
    );
    // A meter without readings has measured nothing: that is not a zero.
    const amount = node.amount.days > 0 ? node.amount : null;
    return (
        <>
            <TableRow>
                <TableCell style={{ paddingLeft: 12 + depth * 18 }} className={cn(depth === 0 && 'font-semibold')}>{node.meter.name}{partly(node.amount)}</TableCell>
                <TableCell className="text-muted-foreground">{t(`energy.carriers.${node.meter.carrier}`)}</TableCell>
                <TableCell className="text-right tabular-nums">{fmt(amount?.quantity, 1, lang)}</TableCell>
                {bands.map((b) => <TableCell key={b} className="text-right tabular-nums">{fmt(amount && (amount.by_band?.[b] ?? 0), 1, lang)}</TableCell>)}
                <TableCell className="text-right tabular-nums">{money(amount?.cost, lang)}</TableCell>
            </TableRow>
            {(node.children ?? []).map((c) => <BalanceRows key={c.meter.id} node={c} depth={depth + 1} bands={bands} lang={lang} />)}
            {node.unmetered && (
                <TableRow className="text-muted-foreground italic">
                    <TableCell style={{ paddingLeft: 12 + (depth + 1) * 18 }}>
                        {t('energy.unmetered')}{node.unmetered_pct != null && ` (${fmt(node.unmetered_pct, 1, lang)} %)`}{partly(node.unmetered)}
                    </TableCell>
                    <TableCell />
                    <TableCell className="text-right tabular-nums">{fmt(node.unmetered.quantity, 1, lang)}</TableCell>
                    {bands.map((b) => <TableCell key={b} className="text-right tabular-nums">{fmt(node.unmetered?.by_band?.[b] ?? 0, 1, lang)}</TableCell>)}
                    <TableCell className="text-right tabular-nums">{money(node.unmetered.cost, lang)}</TableCell>
                </TableRow>
            )}
        </>
    );
}

/** Energy, ISO 50001: what the plant used and what it cost in a period, the EnPIs, where the energy goes, the peaks. */
export default function EnergyDashboardPage() {
    const { t, i18n } = useTranslation();
    const lang = i18n.language?.startsWith('en') ? 'en' : 'it';
    const ct = useChartTheme();
    const [period, setPeriod] = useState<Period>(() => monthPeriod(new Date()));
    const [siteId, setSiteId] = useState(0);
    const [baselineId, setBaselineId] = useState<number | null>(null);
    const { data: sites = [] } = useQuery({ queryKey: ['sites'], queryFn: () => sitesApi.getAll() });
    const meters = useQuery({ queryKey: ['energy-meters'], queryFn: energyApi.meters });
    const { data, isLoading, error, refetch } = useQuery({
        queryKey: ['energy-dashboard', period, siteId],
        queryFn: () => energyApi.dashboard({ ...period, site_id: siteId || undefined }),
    });
    const { data: co2 } = useQuery({ queryKey: ['energy-co2', period], queryFn: () => energyApi.co2(period) });
    const { data: forecasts = [] } = useQuery({ queryKey: ['energy-forecast'], queryFn: energyApi.forecast, refetchInterval: 10_000 });
    const { data: peaks = [] } = useQuery({ queryKey: ['energy-peaks', period], queryFn: () => energyApi.peaks(period, 10) });
    const { data: baselines = [] } = useQuery({ queryKey: ['energy-baselines'], queryFn: energyApi.baselines });
    const { data: enpis = [] } = useQuery({ queryKey: ['energy-enpis'], queryFn: energyApi.enpis });
    const enpiReports = useQueries({
        queries: enpis.filter((e) => e.id).map((e) => ({
            queryKey: ['energy-enpi-series', e.id, period],
            queryFn: () => energyApi.enpiSeries(e.id as number, period),
        })),
    });
    const chosenBaseline = baselineId ?? baselines.find((b) => b.model)?.id ?? null;
    const { data: cusum } = useQuery({
        queryKey: ['energy-cusum', chosenBaseline],
        queryFn: () => energyApi.cusum(chosenBaseline as number),
        enabled: chosenBaseline !== null,
    });
    const periodLabel = periodText(period, lang);

    const balance = data?.balance;
    const bands = balance?.bands ?? [];
    const unmetered = useMemo(() => unmeteredShare(balance?.roots ?? []), [balance]);

    // ECharts writes 1,500: in Italian that is one and a half.
    const axisLabel = useMemo(() => ({ formatter: (v: number) => v.toLocaleString(lang === 'it' ? 'it-IT' : 'en-GB') }), [lang]);

    const carrierColor = useMemo<Record<string, string>>(() => ({
        electricity: ct.series[0], natural_gas: ct.series[1], heat: ct.critical, water: ct.info, compressed_air: ct.series[4], steam: ct.neutral,
    }), [ct]);

    const dailyOption = useMemo<EChartsOption>(() => {
        const days = [...new Set((data?.days ?? []).map((d) => d.day))].sort();
        const carriers = [...new Set((data?.days ?? []).map((d) => d.carrier))];
        return {
            ...chartBase(ct),
            tooltip: { ...chartBase(ct).tooltip, trigger: 'axis' },
            legend: { ...chartBase(ct).legend, data: carriers.map((c) => t(`energy.carriers.${c}`)), top: 0 },
            grid: { left: 56, right: 16, top: 36, bottom: 30 },
            xAxis: themedAxis(ct, { type: 'category' as const, data: days.map((d) => d.slice(8, 10) + '/' + d.slice(5, 7)) }),
            yAxis: themedAxis(ct, { type: 'value' as const, name: 'kWh', axisLabel }),
            series: carriers.map((c) => ({
                name: t(`energy.carriers.${c}`), type: 'bar', stack: 'kwh', itemStyle: { color: carrierColor[c] },
                data: days.map((d) => {
                    const x = data?.days.find((y) => y.day === d && y.carrier === c);
                    if (!x || x.coverage === 0) return null;
                    return isPartial(x.coverage) ? { value: x.kwh, itemStyle: { opacity: 0.5 } } : x.kwh;
                }),
            })),
        };
    }, [data, t, ct, carrierColor, axisLabel]);

    const bandOption = useMemo<EChartsOption>(() => {
        const totals = bandTotals(balance?.roots ?? [], 'electricity' as CarrierKey);
        // The Italian bands in their usual colours (F1 red, F2 amber, F3 green), the others from the series.
        const known: Record<string, string> = { F1: ct.critical, F2: ct.warning, F3: ct.good };
        const bandColor = (k: string, i: number) => known[k] ?? ct.series[i % ct.series.length];
        return {
            ...chartBase(ct),
            tooltip: { ...chartBase(ct).tooltip, trigger: 'item', formatter: '{b}: {c} kWh ({d}%)' },
            legend: { ...chartBase(ct).legend, bottom: 0 },
            series: [{
                type: 'pie', radius: ['40%', '60%'], labelLine: { length: 8, length2: 8 },
                label: { color: ct.text, formatter: (p) => `${p.name} ${Math.round(p.percent ?? 0)}%` },
                data: Object.entries(totals).map(([k, v], i) => ({ name: k, value: Math.round(v * 10) / 10, itemStyle: { color: bandColor(k, i) } })),
            }],
        };
    }, [balance, ct]);

    const sankeyOption = useMemo<EChartsOption>(() => {
        const s = sankeyOf(balance?.roots ?? [], t('energy.unmetered'));
        return {
            ...chartBase(ct),
            tooltip: { ...chartBase(ct).tooltip, trigger: 'item' },
            series: [{
                type: 'sankey', right: 180, data: s.nodes, links: s.links, emphasis: { focus: 'adjacency' }, label: { color: ct.text },
                lineStyle: { color: 'gradient', curveness: 0.5, opacity: ct.dark ? 0.35 : 0.2 },
            }],
        };
    }, [balance, t, ct]);

    const cusumOption = useMemo<EChartsOption>(() => {
        const pts = cusum?.points ?? [];
        return {
            ...chartBase(ct),
            tooltip: { ...chartBase(ct).tooltip, trigger: 'axis' },
            legend: { ...chartBase(ct).legend, data: [t('energy.actual'), t('energy.expected'), t('energy.cusum')], top: 0 },
            grid: { left: 60, right: 60, top: 36, bottom: 30 },
            xAxis: themedAxis(ct, { type: 'category' as const, data: pts.map((p) => p.day.slice(8, 10) + '/' + p.day.slice(5, 7)) }),
            yAxis: [themedAxis(ct, { type: 'value' as const, name: cusum?.unit ?? '', axisLabel }), themedAxis(ct, { type: 'value' as const, name: t('energy.cusum'), axisLabel, splitLine: { show: false } })],
            series: [
                { name: t('energy.actual'), type: 'bar', data: pts.map((p) => Math.round(p.actual * 10) / 10), itemStyle: { color: ct.series[0] } },
                { name: t('energy.expected'), type: 'line', data: pts.map((p) => Math.round(p.expected * 10) / 10), itemStyle: { color: ct.neutral } },
                { name: t('energy.cusum'), type: 'line', yAxisIndex: 1, data: pts.map((p) => Math.round(p.cusum * 10) / 10), itemStyle: { color: ct.good } },
            ],
        };
    }, [cusum, t, ct, axisLabel]);

    const costCenters = useMemo(() => {
        const out: { cc: string; carrier: string; a: Amount }[] = [];
        for (const [cc, byC] of Object.entries(balance?.cost_centers ?? {})) {
            for (const [carrier, a] of Object.entries(byC)) out.push({ cc, carrier, a });
        }
        return out.sort((x, y) => y.a.cost - x.a.cost);
    }, [balance]);

    const exportCO2 = async (format: 'csv' | 'xlsx') => {
        try {
            saveBlob(await energyApi.co2Export(period, format), `co2-${period.from}-${period.to}.${format}`);
        } catch (e) {
            toast.error(apiError(e));
        }
    };

    const header = (
        <PageHeader
            title={t('energy.title')}
            icon={Zap}
            description={t('vx.energy.help')}
            secondaryActions={<>
                <Button asChild variant="outline" size="sm"><Link to="/energy/meters"><Network size={16} /> {t('vx.energy.meters_link')}</Link></Button>
                <Button asChild variant="ghost" size="sm"><Link to="/settings/modules/energy"><Settings2 size={16} /> {t('vx.energy.settings_link')}</Link></Button>
            </>}
        />
    );

    if (meters.isSuccess && meters.data.length === 0) {
        return (
            <div className="space-y-4">
                {header}
                <EmptyState icon={Gauge} title={t('vx.energy.no_meters')} description={t('vx.energy.no_meters_hint')}
                    action={<Button asChild><Link to="/energy/meters">{t('vx.energy.create_tree')}</Link></Button>} />
            </div>
        );
    }

    return (
        <div className="space-y-6">
            {header}
            <div className="rounded-lg border bg-card p-3">
                <PeriodPicker period={period} onPeriod={setPeriod} sites={sites} siteId={siteId} onSite={setSiteId} />
            </div>
            {error ? <ErrorState title={t('vx.energy.load_failed')} error={error} onRetry={() => void refetch()} /> : isLoading ? <PageSkeleton variant="cards" rows={3} /> : (
                <>
                    <Section title={t('vx.overview')} description={periodLabel}>
                        <KpiGrid>
                            <Tile label={t('energy.tiles.energy')} value={fmt((balance?.totals.kwh ?? 0) / 1000, 2, lang)} unit="MWh" hint={periodLabel} help={t('vx.energy.kpi.energy')} />
                            <Tile label={t('energy.tiles.primary')} value={fmt((balance?.totals.primary_kwh ?? 0) / 1000, 2, lang)} unit="MWh" hint={periodLabel} help={t('vx.energy.kpi.primary')} />
                            <Tile label={t('energy.tiles.cost')} value={money(balance?.totals.cost, lang)} hint={periodLabel} help={t('vx.energy.kpi.cost')} />
                            <Tile label={t('energy.tiles.co2')} value={fmt((balance?.totals.co2_location ?? 0) / 1000, 2, lang)} unit="t" hint={periodLabel} help={t('vx.energy.kpi.co2')} />
                            <Tile label={t('energy.tiles.tep')} value={fmt(balance?.totals.tep, 3, lang)} unit="tep" hint={periodLabel} help={t('vx.energy.kpi.tep')} />
                            <Tile label={t('energy.tiles.unmetered')} hint={isPartial(unmetered.coverage) ? t('vx.data_for', { value: coverageText(unmetered.coverage, lang) }) : periodLabel} value={fmt(unmetered.pct, 1, lang)} unit="%" help={t('vx.energy.kpi.unmetered')} />
                        </KpiGrid>
                        {isPartial(balance?.totals.coverage) && (
                            <p className="text-sm text-status-warning">{t('vx.energy.partial', { value: coverageText(balance.totals.coverage, lang) })}</p>
                        )}
                        {balance && balance.roots.length === 0 && <p className="text-sm text-muted-foreground">{t('energy.no_data')}</p>}
                    </Section>

                    <div className="grid gap-4 lg:grid-cols-3">
                        <Card className="lg:col-span-2">
                            <CardHeader className="pb-2"><CardTitle className="text-base">{t('energy.by_carrier_day')}</CardTitle></CardHeader>
                            <CardContent>
                                <ReactECharts option={dailyOption} style={{ height: 280 }} notMerge />
                                {data?.days.some((d) => isPartial(d.coverage) && d.coverage > 0) && <p className="text-xs text-muted-foreground">{t('vx.energy.partial_days')}</p>}
                            </CardContent>
                        </Card>
                        <Card>
                            <CardHeader className="pb-2"><CardTitle className="text-base">{t('energy.by_band')}</CardTitle></CardHeader>
                            <CardContent><ReactECharts option={bandOption} style={{ height: 280 }} notMerge /></CardContent>
                        </Card>
                    </div>

                    <Section title={t('vx.energy.enpi')} description={t('vx.energy.enpi_help')}>
                        {enpis.length === 0 ? (
                            <p className="rounded-lg border border-dashed p-4 text-sm text-muted-foreground">{t('vx.energy.no_enpi')}</p>
                        ) : (
                            <KpiGrid className="xl:grid-cols-4">
                                {enpis.map((e, i) => {
                                    const r = enpiReports[i]?.data;
                                    const imp = r?.improvement_pct;
                                    const hint = imp != null ? t('vx.energy.vs_baseline', { pct: fmt(imp, 1, lang) }) : periodLabel;
                                    return (
                                        <Tile key={e.id} label={e.name} value={fmt(r?.value, 3, lang)} unit={e.unit}
                                            hint={isPartial(r?.coverage) ? `${hint}, ${t('vx.data_for', { value: coverageText(r.coverage, lang) })}` : hint}
                                            help={t('vx.energy.kpi.enpi', { unit: e.unit || '—' })} />
                                    );
                                })}
                            </KpiGrid>
                        )}
                        <Card>
                            <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 pb-2">
                                <CardTitle className="text-base">{t('energy.enpi_title')}</CardTitle>
                                {baselines.length > 0 && (
                                    <NativeSelect value={chosenBaseline ?? ''} aria-label={t('energy.baseline')} onChange={(e) => setBaselineId(Number(e.target.value) || null)}>
                                        <option value="">{t('energy.choose_baseline')}</option>
                                        {baselines.map((b) => <option key={b.id} value={b.id}>{b.name}</option>)}
                                    </NativeSelect>
                                )}
                            </CardHeader>
                            <CardContent>
                                {baselines.length === 0 ? <p className="text-sm text-muted-foreground">{t('energy.no_baselines')}</p> : (
                                    <>
                                        {cusum && (
                                            <div className="mb-3 grid grid-cols-2 gap-3 md:grid-cols-4">
                                                <Tile label={t('energy.expected')} value={fmt(cusum.expected, 0, lang)} unit={cusum.unit} />
                                                <Tile label={t('energy.actual')} value={fmt(cusum.actual, 0, lang)} unit={cusum.unit} />
                                                <Tile label={t('energy.savings')} value={fmt(cusum.savings_pct, 1, lang)} unit="%" help={t('vx.energy.kpi.savings')} />
                                                <Tile label="R² · CV(RMSE)" value={`${fmt(cusum.baseline.model?.r2, 3, lang)} · ${fmt((cusum.baseline.model?.cv_rmse ?? 0) * 100, 1, lang)} %`} help={t('vx.energy.kpi.model')} />
                                            </div>
                                        )}
                                        <ReactECharts option={cusumOption} style={{ height: 300 }} notMerge />
                                        {(cusum?.skipped_days ?? 0) > 0 && <p className="text-xs text-muted-foreground">{t('vx.energy.skipped_days', { count: cusum?.skipped_days })}</p>}
                                    </>
                                )}
                            </CardContent>
                        </Card>
                    </Section>

                    <Section title={t('vx.energy.where')}>
                        <div className="grid gap-4 lg:grid-cols-2">
                            <Card>
                                <CardHeader className="pb-2"><CardTitle className="text-base">{t('energy.sankey')}</CardTitle></CardHeader>
                                <CardContent><ReactECharts option={sankeyOption} style={{ height: 320 }} notMerge /></CardContent>
                            </Card>
                            <Card>
                                <CardHeader className="pb-2"><CardTitle className="text-base">{t('energy.cost_centers')}</CardTitle></CardHeader>
                                <CardContent className="overflow-x-auto p-0">
                                    <Table>
                                        <TableHeader>
                                            <TableRow>
                                                <TableHead>{t('energy.cost_center')}</TableHead>
                                                <TableHead>{t('energy.carrier')}</TableHead>
                                                <TableHead className="text-right">{t('energy.quantity')}</TableHead>
                                                <TableHead className="text-right">{t('energy.cost')}</TableHead>
                                            </TableRow>
                                        </TableHeader>
                                        <TableBody>
                                            {costCenters.map((r) => (
                                                <TableRow key={r.cc + r.carrier}>
                                                    <TableCell className="font-medium">{r.cc || t('energy.unassigned')}</TableCell>
                                                    <TableCell>{t(`energy.carriers.${r.carrier}`)}</TableCell>
                                                    <TableCell className="text-right tabular-nums">{fmt(r.a.quantity, 1, lang)}</TableCell>
                                                    <TableCell className="text-right tabular-nums">{money(r.a.cost, lang)}</TableCell>
                                                </TableRow>
                                            ))}
                                        </TableBody>
                                    </Table>
                                </CardContent>
                            </Card>
                        </div>
                        <Card>
                            <CardHeader className="pb-2"><CardTitle className="text-base">{t('energy.balance')}</CardTitle></CardHeader>
                            <CardContent className="overflow-x-auto p-0">
                                <Table>
                                    <TableHeader>
                                        <TableRow>
                                            <TableHead>{t('energy.meters.name')}</TableHead>
                                            <TableHead>{t('energy.carrier')}</TableHead>
                                            <TableHead className="text-right">{t('energy.total')}</TableHead>
                                            {bands.map((b) => <TableHead key={b} className="text-right">{b}</TableHead>)}
                                            <TableHead className="text-right">{t('energy.cost')}</TableHead>
                                        </TableRow>
                                    </TableHeader>
                                    <TableBody>
                                        {(balance?.roots ?? []).map((r) => <BalanceRows key={r.meter.id} node={r} depth={0} bands={bands} lang={lang} />)}
                                    </TableBody>
                                </Table>
                            </CardContent>
                        </Card>
                    </Section>

                    <Section title={t('vx.energy.power')}>
                        <div className="grid gap-4 lg:grid-cols-2">
                            <Card>
                                <CardHeader className="pb-2"><CardTitle className="text-base">{t('energy.peak_title')}</CardTitle></CardHeader>
                                <CardContent className="overflow-x-auto p-0">
                                    {forecasts.length === 0 ? <p className="p-4 text-sm text-muted-foreground">{t('energy.peak_none')}</p> : (
                                        <Table>
                                            <TableHeader>
                                                <TableRow>
                                                    <TableHead>{t('energy.meters.name')}</TableHead>
                                                    <TableHead className="text-right">{t('energy.peak_now')}</TableHead>
                                                    <TableHead className="text-right">{t('energy.peak_average')}</TableHead>
                                                    <TableHead className="text-right">{t('energy.peak_forecast')}</TableHead>
                                                    <TableHead className="text-right">{t('energy.peak_threshold')}</TableHead>
                                                </TableRow>
                                            </TableHeader>
                                            <TableBody>
                                                {forecasts.map((f) => (
                                                    <TableRow key={f.meter_id} className={cn(f.over_threshold && 'bg-status-critical/5')}>
                                                        <TableCell className="font-medium">{f.meter}{f.over_threshold && <StatusBadge tone="critical" pulse className="ml-2">{t('energy.peak_over')}</StatusBadge>}</TableCell>
                                                        <TableCell className="text-right tabular-nums">{fmt(f.forecast.current_kw, 0, lang)} kW</TableCell>
                                                        <TableCell className="text-right tabular-nums">{fmt(f.forecast.average_kw, 0, lang)} kW</TableCell>
                                                        <TableCell className="text-right font-semibold tabular-nums">{fmt(f.forecast.forecast_kw, 0, lang)} kW</TableCell>
                                                        <TableCell className="text-right tabular-nums">{fmt(f.threshold_kw, 0, lang)} kW</TableCell>
                                                    </TableRow>
                                                ))}
                                            </TableBody>
                                        </Table>
                                    )}
                                </CardContent>
                            </Card>
                            <Card>
                                <CardHeader className="pb-2"><CardTitle className="text-base">{t('energy.peaks_history')}</CardTitle></CardHeader>
                                <CardContent className="overflow-x-auto p-0">
                                    {peaks.length === 0 ? <p className="p-4 text-sm text-muted-foreground">{t('vx.energy.no_peaks')}</p> : (
                                        <Table>
                                            <TableHeader>
                                                <TableRow>
                                                    <TableHead>{t('energy.meters.name')}</TableHead>
                                                    <TableHead>{t('energy.quarter')}</TableHead>
                                                    <TableHead className="text-right">kW</TableHead>
                                                    <TableHead className="text-right">{t('energy.exceeded')}</TableHead>
                                                </TableRow>
                                            </TableHeader>
                                            <TableBody>
                                                {peaks.map((p) => (
                                                    <TableRow key={p.meter_id + p.quarter_start}>
                                                        <TableCell>{p.meter}</TableCell>
                                                        <TableCell className="tabular-nums">{new Date(p.quarter_start).toLocaleString(lang === 'it' ? 'it-IT' : 'en-GB')}</TableCell>
                                                        <TableCell className="text-right tabular-nums">{fmt(p.average_kw, 0, lang)}</TableCell>
                                                        <TableCell className="text-right">{p.exceeded ? <StatusBadge tone="critical">{t('energy.exceeded')}</StatusBadge> : ''}</TableCell>
                                                    </TableRow>
                                                ))}
                                            </TableBody>
                                        </Table>
                                    )}
                                </CardContent>
                            </Card>
                        </div>
                    </Section>

                    <Section title={t('energy.co2_title')} description={t('vx.energy.co2_help')}
                        actions={<>
                            <Button variant="outline" size="sm" onClick={() => void exportCO2('csv')}><Download size={16} /> CSV</Button>
                            <Button variant="outline" size="sm" onClick={() => void exportCO2('xlsx')}><Download size={16} /> Excel</Button>
                        </>}>
                        <div className="grid gap-3 sm:grid-cols-3">
                            <Tile label={t('energy.scope1')} value={fmt(co2?.scope1_t, 2, lang)} unit="t CO₂" hint={periodLabel} help={t('vx.energy.kpi.scope1')} />
                            <Tile label={t('energy.scope2_location')} value={fmt(co2?.scope2_location_t, 2, lang)} unit="t CO₂" hint={periodLabel} help={t('vx.energy.kpi.scope2_location')} />
                            <Tile label={t('energy.scope2_market')} value={fmt(co2?.scope2_market_t, 2, lang)} unit="t CO₂" hint={periodLabel} help={t('vx.energy.kpi.scope2_market')} />
                        </div>
                    </Section>
                </>
            )}
        </div>
    );
}
