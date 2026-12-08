import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import ReactECharts from 'echarts-for-react';
import { BarChart3 } from 'lucide-react';
import { qualityApi, type ParetoBar } from '@/api/qualityNc';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { EmptyState } from '@/components/ui/empty-state';
import { KpiGrid, KpiTile, Section } from '@/components/verticals/kit';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { chartBase, themedAxis, useChartTheme, type ChartTheme } from '@/hooks/useChartTheme';
import { money } from '@/lib/qualityNc';
import { fmtNum } from '@/lib/mesFormat';
import { daysAgoIso } from '@/lib/verticals';
import { useNavigationStore } from '@/stores/useNavigationStore';

const GROUPS = ['defect', 'machine', 'article', 'supplier', 'source', 'category'] as const;
const METRICS = ['count', 'qty', 'cost'] as const;

function paretoChart(bars: ParetoBar[], metric: string, names: { value: string; cumulative: string }, c: ChartTheme) {
    const base = chartBase(c);
    const val = (b: ParetoBar) => (metric === 'qty' ? b.qty : metric === 'cost' ? b.cost : b.count);
    return {
        ...base,
        tooltip: { ...base.tooltip, trigger: 'axis' },
        legend: { ...base.legend, data: [names.value, names.cumulative], bottom: 0 },
        grid: { left: 50, right: 50, top: 20, bottom: 70 },
        xAxis: themedAxis(c, { type: 'category', data: bars.map((b) => b.label || b.key || '—'), axisLabel: { interval: 0, rotate: bars.length > 5 ? 30 : 0 } }),
        yAxis: [themedAxis(c, { type: 'value' }), themedAxis(c, { type: 'value', name: '%', min: 0, max: 100, splitLine: { show: false } })],
        series: [
            { name: names.value, type: 'bar', data: bars.map((b) => Math.round(val(b) * 100) / 100), itemStyle: { color: c.series[0] } },
            { name: names.cumulative, type: 'line', yAxisIndex: 1, data: bars.map((b) => Math.round(b.cumulative * 10) / 10), itemStyle: { color: c.warning } },
        ],
    };
}

/** Quality at a glance: NCs, the Pareto by what the user chooses, the cost
 * of poor quality month by month, CAPA on time. */
export default function QualityDashboardPage() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const theme = useChartTheme();
    const [days, setDays] = useState(90);
    const [group, setGroup] = useState<(typeof GROUPS)[number]>('defect');
    const [metric, setMetric] = useState<(typeof METRICS)[number]>('count');
    const from = daysAgoIso(days);
    const kpis = useQuery({ queryKey: ['qnc-kpis', selectedOrgId, days], queryFn: () => qualityApi.kpis(from), enabled: !!selectedOrgId });
    const pareto = useQuery({ queryKey: ['qnc-pareto', selectedOrgId, days, group, metric], queryFn: () => qualityApi.pareto(group, metric, from), enabled: !!selectedOrgId });
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('qnc.pick_org')}</p>;
    const k = kpis.data;
    const lang = i18n.language;
    const period = t('qnc.last_days', { count: days });
    const rate = (r: number | null | undefined) => (r == null ? '—' : fmtNum(r, 0));
    const bars = pareto.data?.bars ?? [];
    const months = k?.copq_by_month ?? [];
    const sel = 'h-9 rounded-md border border-input bg-background px-2 text-sm';
    return (
        <div className="space-y-5">
            <PageHeader title={t('qnc.dash.title')} icon={BarChart3} description={t('qnc.dash.help')}
                actions={<select aria-label={t('qnc.dash.period')} className={sel} value={days} onChange={(e) => setDays(Number(e.target.value))}>
                    {[30, 90, 180, 365].map((d) => <option key={d} value={d}>{t('qnc.last_days', { count: d })}</option>)}
                </select>} />
            <QueryState isLoading={kpis.isLoading} error={kpis.error} onRetry={() => void kpis.refetch()} skeleton="cards">
                <KpiGrid>
                    <KpiTile label={t('qnc.kpi.opened')} value={String(k?.opened ?? '—')} period={period} />
                    <KpiTile label={t('qnc.kpi.open')} value={String(k?.open_now ?? '—')} period={t('qnc.now')} />
                    <KpiTile label={t('qnc.kpi.overdue')} value={String(k?.overdue_now ?? '—')} tone={k?.overdue_now ? 'critical' : undefined} period={t('qnc.now')} />
                    <KpiTile label={t('qnc.kpi.copq')} value={money(k?.copq.total, k?.currency, lang)} period={period} help={t('qnc.kpi.copq_help')} />
                    <KpiTile label={t('qnc.kpi.capa_on_time')} value={rate(k?.capa_on_time_rate)} unit="%" period={period} help={t('qnc.kpi.capa_on_time_help')} />
                    <KpiTile label={t('qnc.kpi.effective')} value={rate(k?.effectiveness_rate)} unit="%" period={period} help={t('qnc.kpi.effective_help')} />
                </KpiGrid>
            </QueryState>
            <Section title={t('qnc.dash.pareto')} description={t('qnc.dash.pareto_help')}
                actions={<div className="flex flex-wrap gap-2">
                    <select aria-label={t('qnc.dash.group_by')} className={sel} value={group} onChange={(e) => setGroup(e.target.value as (typeof GROUPS)[number])}>
                        {GROUPS.map((g) => <option key={g} value={g}>{t(`qnc.dash.by.${g}`)}</option>)}
                    </select>
                    <select aria-label={t('qnc.dash.metric')} className={sel} value={metric} onChange={(e) => setMetric(e.target.value as (typeof METRICS)[number])}>
                        {METRICS.map((m) => <option key={m} value={m}>{t(`qnc.dash.metric_name.${m}`)}</option>)}
                    </select>
                </div>}>
                {bars.length === 0 ? <EmptyState icon={BarChart3} title={t('qnc.dash.no_data')} className="rounded-md border" /> : (
                    <div className="grid gap-4 xl:grid-cols-[2fr_1fr]">
                        <ReactECharts style={{ height: 320 }} option={paretoChart(bars, metric, { value: t(`qnc.dash.metric_name.${metric}`), cumulative: t('qnc.dash.cumulative') }, theme)} notMerge />
                        <div className="overflow-x-auto rounded-md border">
                            <Table>
                                <TableHeader><TableRow><TableHead>{t(`qnc.dash.by.${group}`)}</TableHead><TableHead className="text-right">NC</TableHead>
                                    <TableHead className="text-right">{t('qnc.qty')}</TableHead><TableHead className="text-right">{t('qnc.cost')}</TableHead><TableHead className="text-right">%</TableHead></TableRow></TableHeader>
                                <TableBody>{bars.map((b) => (
                                    <TableRow key={b.key || '—'}><TableCell className="max-w-40 truncate">{group === 'source' ? t(`qnc.source.${b.key}`, { defaultValue: b.key }) : group === 'category' ? t(`qnc.six_m.${b.key}`, { defaultValue: b.key }) : (b.label || b.key || '—')}</TableCell>
                                        <TableCell className="text-right tabular-nums">{b.count}</TableCell><TableCell className="text-right tabular-nums">{fmtNum(b.qty, 1)}</TableCell>
                                        <TableCell className="text-right tabular-nums">{money(b.cost, k?.currency, lang)}</TableCell><TableCell className="text-right tabular-nums">{fmtNum(b.share, 1)}</TableCell></TableRow>
                                ))}</TableBody>
                            </Table>
                        </div>
                    </div>
                )}
            </Section>
            <Section title={t('qnc.dash.copq')} description={t('qnc.kpi.copq_help')}>
                {months.length === 0 ? <EmptyState icon={BarChart3} title={t('qnc.dash.no_data')} className="rounded-md border" /> : (
                    <ReactECharts style={{ height: 280 }} notMerge option={(() => {
                        const base = chartBase(theme);
                        const keys = ['scrap', 'rework', 'return', 'other'] as const;
                        return {
                            ...base, tooltip: { ...base.tooltip, trigger: 'axis' }, legend: { ...base.legend, bottom: 0 },
                            grid: { left: 60, right: 20, top: 20, bottom: 50 },
                            xAxis: themedAxis(theme, { type: 'category', data: months.map((m) => m.month) }),
                            yAxis: themedAxis(theme, { type: 'value', name: k?.currency ?? 'EUR' }),
                            series: keys.map((key, i) => ({ name: t(`qnc.dash.cost.${key}`), type: 'bar', stack: 'copq', data: months.map((m) => m.cost[key]),
                                itemStyle: { color: theme.series[i % theme.series.length] } })),
                        };
                    })()} />
                )}
            </Section>
        </div>
    );
}
