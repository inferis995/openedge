import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import ReactECharts from 'echarts-for-react';
import type { EChartsOption } from 'echarts';
import { Download, Zap } from 'lucide-react';
import { toast } from 'sonner';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Skeleton } from '@/components/ui/skeleton';
import { sitesApi } from '@/api/sites';
import {
    bandTotals, energyApi, monthPeriod, sankeyOf, saveBlob,
    type Amount, type BalanceNode, type CarrierKey, type Period,
} from '@/api/energy';
import { PeriodPicker, Tile } from '@/components/energy/common';
import { apiError, fmt, money, selectClass } from '@/lib/energyFormat';
import { cn } from '@/lib/utils';

const CARRIER_COLORS: Record<string, string> = {
    electricity: '#2563eb', natural_gas: '#f59e0b', heat: '#dc2626', water: '#0891b2', compressed_air: '#7c3aed', steam: '#64748b',
};
const BAND_COLORS: Record<string, string> = { F1: '#dc2626', F2: '#f59e0b', F3: '#16a34a' };

function BalanceRows({ node, depth, bands, lang }: { node: BalanceNode; depth: number; bands: string[]; lang: string }) {
    const { t } = useTranslation();
    return (
        <>
            <TableRow>
                <TableCell style={{ paddingLeft: 12 + depth * 18 }} className={cn(depth === 0 && 'font-semibold')}>{node.meter.name}</TableCell>
                <TableCell className="text-muted-foreground">{t(`energy.carriers.${node.meter.carrier}`)}</TableCell>
                <TableCell className="text-right tabular-nums">{fmt(node.amount.quantity, 1, lang)}</TableCell>
                {bands.map((b) => <TableCell key={b} className="text-right tabular-nums">{fmt(node.amount.by_band?.[b] ?? 0, 1, lang)}</TableCell>)}
                <TableCell className="text-right tabular-nums">{money(node.amount.cost, lang)}</TableCell>
            </TableRow>
            {(node.children ?? []).map((c) => <BalanceRows key={c.meter.id} node={c} depth={depth + 1} bands={bands} lang={lang} />)}
            {node.unmetered && (
                <TableRow className="text-muted-foreground italic">
                    <TableCell style={{ paddingLeft: 12 + (depth + 1) * 18 }}>
                        {t('energy.unmetered')}{node.unmetered_pct != null && ` (${fmt(node.unmetered_pct, 1, lang)} %)`}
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

export default function EnergyDashboardPage() {
    const { t, i18n } = useTranslation();
    const lang = i18n.language?.startsWith('en') ? 'en' : 'it';
    const [period, setPeriod] = useState<Period>(() => monthPeriod(new Date()));
    const [siteId, setSiteId] = useState(0);
    const [baselineId, setBaselineId] = useState<number | null>(null);
    const { data: sites = [] } = useQuery({ queryKey: ['sites'], queryFn: () => sitesApi.getAll() });
    const { data, isLoading, error } = useQuery({
        queryKey: ['energy-dashboard', period, siteId],
        queryFn: () => energyApi.dashboard({ ...period, site_id: siteId || undefined }),
    });
    const { data: co2 } = useQuery({ queryKey: ['energy-co2', period], queryFn: () => energyApi.co2(period) });
    const { data: forecasts = [] } = useQuery({ queryKey: ['energy-forecast'], queryFn: energyApi.forecast, refetchInterval: 10_000 });
    const { data: peaks = [] } = useQuery({ queryKey: ['energy-peaks', period], queryFn: () => energyApi.peaks(period, 10) });
    const { data: baselines = [] } = useQuery({ queryKey: ['energy-baselines'], queryFn: energyApi.baselines });
    const chosenBaseline = baselineId ?? baselines.find((b) => b.model)?.id ?? null;
    const { data: cusum } = useQuery({
        queryKey: ['energy-cusum', chosenBaseline],
        queryFn: () => energyApi.cusum(chosenBaseline as number),
        enabled: chosenBaseline !== null,
    });

    const balance = data?.balance;
    const bands = balance?.bands ?? [];
    const unmeteredPct = useMemo(() => {
        const roots = balance?.roots ?? [];
        let total = 0;
        let un = 0;
        for (const r of roots) {
            if (r.unmetered) {
                total += r.amount.kwh;
                un += r.unmetered.kwh;
            }
        }
        return total > 0 ? (un / total) * 100 : null;
    }, [balance]);

    const dailyOption = useMemo<EChartsOption>(() => {
        const days = [...new Set((data?.days ?? []).map((d) => d.day))].sort();
        const carriers = [...new Set((data?.days ?? []).map((d) => d.carrier))];
        return {
            tooltip: { trigger: 'axis' },
            legend: { data: carriers.map((c) => t(`energy.carriers.${c}`)) },
            grid: { left: 50, right: 16, top: 36, bottom: 30 },
            xAxis: { type: 'category', data: days.map((d) => d.slice(8, 10) + '/' + d.slice(5, 7)) },
            yAxis: { type: 'value', name: 'kWh' },
            series: carriers.map((c) => ({
                name: t(`energy.carriers.${c}`), type: 'bar', stack: 'kwh', itemStyle: { color: CARRIER_COLORS[c] },
                data: days.map((d) => data?.days.find((x) => x.day === d && x.carrier === c)?.kwh ?? 0),
            })),
        };
    }, [data, t]);

    const bandOption = useMemo<EChartsOption>(() => {
        const totals = bandTotals(balance?.roots ?? [], 'electricity' as CarrierKey);
        return {
            tooltip: { trigger: 'item', formatter: '{b}: {c} kWh ({d}%)' },
            series: [{
                type: 'pie', radius: ['45%', '72%'],
                data: Object.entries(totals).map(([k, v]) => ({ name: k, value: Math.round(v * 10) / 10, itemStyle: { color: BAND_COLORS[k] } })),
            }],
        };
    }, [balance]);

    const sankeyOption = useMemo<EChartsOption>(() => {
        const s = sankeyOf(balance?.roots ?? [], t('energy.unmetered'));
        return {
            tooltip: { trigger: 'item' },
            series: [{ type: 'sankey', data: s.nodes, links: s.links, emphasis: { focus: 'adjacency' }, lineStyle: { color: 'gradient', curveness: 0.5 } }],
        };
    }, [balance, t]);

    const cusumOption = useMemo<EChartsOption>(() => {
        const pts = cusum?.points ?? [];
        return {
            tooltip: { trigger: 'axis' },
            legend: { data: [t('energy.actual'), t('energy.expected'), t('energy.cusum')] },
            grid: { left: 60, right: 60, top: 36, bottom: 30 },
            xAxis: { type: 'category', data: pts.map((p) => p.day.slice(8, 10) + '/' + p.day.slice(5, 7)) },
            yAxis: [{ type: 'value', name: cusum?.unit ?? '' }, { type: 'value', name: t('energy.cusum') }],
            series: [
                { name: t('energy.actual'), type: 'bar', data: pts.map((p) => Math.round(p.actual * 10) / 10), itemStyle: { color: '#2563eb' } },
                { name: t('energy.expected'), type: 'line', data: pts.map((p) => Math.round(p.expected * 10) / 10), itemStyle: { color: '#94a3b8' } },
                { name: t('energy.cusum'), type: 'line', yAxisIndex: 1, data: pts.map((p) => Math.round(p.cusum * 10) / 10), itemStyle: { color: '#16a34a' } },
            ],
        };
    }, [cusum, t]);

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

    return (
        <div className="space-y-4 p-4">
            <div className="flex flex-wrap items-end justify-between gap-3">
                <div>
                    <h1 className="text-2xl font-semibold flex items-center gap-2"><Zap className="size-6" /> {t('energy.title')}</h1>
                    <p className="text-sm text-muted-foreground">{t('energy.subtitle')}</p>
                </div>
                <PeriodPicker period={period} onPeriod={setPeriod} sites={sites} siteId={siteId} onSite={setSiteId} />
            </div>
            {error && <p className="text-sm text-red-600">{apiError(error)}</p>}
            {isLoading ? <Skeleton className="h-28 w-full" /> : (
                <div className="grid grid-cols-2 md:grid-cols-6 gap-3">
                    <Tile label={t('energy.tiles.energy')} value={fmt((balance?.totals.kwh ?? 0) / 1000, 2, lang)} unit="MWh" />
                    <Tile label={t('energy.tiles.primary')} value={fmt((balance?.totals.primary_kwh ?? 0) / 1000, 2, lang)} unit="MWh" />
                    <Tile label={t('energy.tiles.cost')} value={money(balance?.totals.cost, lang)} />
                    <Tile label={t('energy.tiles.co2')} value={fmt((balance?.totals.co2_location ?? 0) / 1000, 2, lang)} unit="t" />
                    <Tile label={t('energy.tiles.tep')} value={fmt(balance?.totals.tep, 3, lang)} unit="tep" />
                    <Tile label={t('energy.tiles.unmetered')} value={fmt(unmeteredPct, 1, lang)} unit="%" />
                </div>
            )}
            {balance && balance.roots.length === 0 && <p className="text-sm text-muted-foreground">{t('energy.no_data')}</p>}

            <div className="grid gap-4 lg:grid-cols-3">
                <Card className="lg:col-span-2">
                    <CardHeader className="pb-2"><CardTitle className="text-base">{t('energy.by_carrier_day')}</CardTitle></CardHeader>
                    <CardContent><ReactECharts option={dailyOption} style={{ height: 280 }} notMerge /></CardContent>
                </Card>
                <Card>
                    <CardHeader className="pb-2"><CardTitle className="text-base">{t('energy.by_band')}</CardTitle></CardHeader>
                    <CardContent><ReactECharts option={bandOption} style={{ height: 280 }} notMerge /></CardContent>
                </Card>
            </div>

            <div className="grid gap-4 lg:grid-cols-2">
                <Card>
                    <CardHeader className="pb-2"><CardTitle className="text-base">{t('energy.sankey')}</CardTitle></CardHeader>
                    <CardContent><ReactECharts option={sankeyOption} style={{ height: 320 }} notMerge /></CardContent>
                </Card>
                <Card>
                    <CardHeader className="pb-2"><CardTitle className="text-base">{t('energy.cost_centers')}</CardTitle></CardHeader>
                    <CardContent className="p-0">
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
                <CardContent className="p-0 overflow-x-auto">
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

            <div className="grid gap-4 lg:grid-cols-3">
                <Card className="lg:col-span-2">
                    <CardHeader className="pb-2 flex flex-row items-center justify-between gap-2">
                        <CardTitle className="text-base">{t('energy.enpi_title')}</CardTitle>
                        {baselines.length > 0 && (
                            <select className={selectClass} value={chosenBaseline ?? ''} onChange={(e) => setBaselineId(Number(e.target.value) || null)}>
                                <option value="">{t('energy.choose_baseline')}</option>
                                {baselines.map((b) => <option key={b.id} value={b.id}>{b.name}</option>)}
                            </select>
                        )}
                    </CardHeader>
                    <CardContent>
                        {baselines.length === 0 ? <p className="text-sm text-muted-foreground">{t('energy.no_baselines')}</p> : (
                            <>
                                {cusum && (
                                    <div className="grid grid-cols-2 md:grid-cols-4 gap-3 mb-3">
                                        <Tile label={t('energy.expected')} value={fmt(cusum.expected, 0, lang)} unit={cusum.unit} />
                                        <Tile label={t('energy.actual')} value={fmt(cusum.actual, 0, lang)} unit={cusum.unit} />
                                        <Tile label={t('energy.savings')} value={fmt(cusum.savings_pct, 1, lang)} unit="%" />
                                        <Tile label="R² · CV(RMSE)" value={`${fmt(cusum.baseline.model?.r2, 3, lang)} · ${fmt((cusum.baseline.model?.cv_rmse ?? 0) * 100, 1, lang)} %`} />
                                    </div>
                                )}
                                <ReactECharts option={cusumOption} style={{ height: 300 }} notMerge />
                            </>
                        )}
                    </CardContent>
                </Card>
                <Card>
                    <CardHeader className="pb-2 flex flex-row items-center justify-between gap-2">
                        <CardTitle className="text-base">{t('energy.co2_title')}</CardTitle>
                        <div className="flex gap-1">
                            <Button variant="outline" size="sm" className="gap-1" onClick={() => void exportCO2('csv')}><Download size={14} /> CSV</Button>
                            <Button variant="outline" size="sm" className="gap-1" onClick={() => void exportCO2('xlsx')}><Download size={14} /> Excel</Button>
                        </div>
                    </CardHeader>
                    <CardContent className="space-y-3">
                        <Tile label={t('energy.scope1')} value={fmt(co2?.scope1_t, 2, lang)} unit="t CO₂" />
                        <Tile label={t('energy.scope2_location')} value={fmt(co2?.scope2_location_t, 2, lang)} unit="t CO₂" />
                        <Tile label={t('energy.scope2_market')} value={fmt(co2?.scope2_market_t, 2, lang)} unit="t CO₂" />
                    </CardContent>
                </Card>
            </div>

            <div className="grid gap-4 lg:grid-cols-2">
                <Card>
                    <CardHeader className="pb-2"><CardTitle className="text-base">{t('energy.peak_title')}</CardTitle></CardHeader>
                    <CardContent className="p-0">
                        {forecasts.length === 0 ? <p className="text-sm text-muted-foreground p-4">{t('energy.peak_none')}</p> : (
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
                                        <TableRow key={f.meter_id} className={cn(f.over_threshold && 'bg-red-50 dark:bg-red-950/40')}>
                                            <TableCell className="font-medium">{f.meter}{f.over_threshold && <span className="ml-2 text-xs text-red-600">{t('energy.peak_over')}</span>}</TableCell>
                                            <TableCell className="text-right tabular-nums">{fmt(f.forecast.current_kw, 0, lang)} kW</TableCell>
                                            <TableCell className="text-right tabular-nums">{fmt(f.forecast.average_kw, 0, lang)} kW</TableCell>
                                            <TableCell className="text-right tabular-nums font-semibold">{fmt(f.forecast.forecast_kw, 0, lang)} kW</TableCell>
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
                    <CardContent className="p-0">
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
                                        <TableCell className={cn('text-right', p.exceeded && 'text-red-600 font-semibold')}>{p.exceeded ? '●' : ''}</TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </CardContent>
                </Card>
            </div>
        </div>
    );
}
