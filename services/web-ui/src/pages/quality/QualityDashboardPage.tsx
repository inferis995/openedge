import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import ReactECharts from 'echarts-for-react';
import { BarChart3 } from '@/components/icons';
import { qualityApi, type ParetoBar, type QualityKpis } from '@/api/qualityNc';
import { EmptyState } from '@/components/ui/empty-state';
import { NativeSelect } from '@/components/ui/native-select';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile, Section } from '@/components/verticals/kit';
import { chartBase, themedAxis, useChartTheme, type ChartTheme } from '@/hooks/useChartTheme';
import { fmtNum } from '@/lib/mesFormat';
import { money } from '@/lib/qualityNc';
import { cn } from '@/lib/utils';
import { daysAgoIso } from '@/lib/verticals';
import { useNavigationStore } from '@/stores/useNavigationStore';

const GROUPS = ['defect', 'machine', 'article', 'supplier', 'source', 'category'] as const;
const METRICS = ['count', 'qty', 'cost'] as const;
const COSTS = ['scrap', 'rework', 'return', 'other'] as const;
type Metric = (typeof METRICS)[number];

/** The rows that make the first 80 % stand out. */
const FEW = 80;

/** What weighs most first, with a bar as long as the measure chosen. */
function RankedCauses({ bars, metric, by, label, currency }: { bars: ParetoBar[]; metric: Metric; by: string; label: (b: ParetoBar) => string; currency?: string }) {
    const { t, i18n } = useTranslation();
    const longest = Math.max(...bars.map((b) => b[metric]), 1e-9);
    const strong = (m: Metric, matters: boolean) => cn('whitespace-nowrap text-right', m === metric && matters && 'font-medium');
    return (
        <div className="overflow-hidden rounded-lg border bg-card">
            <Table>
                <TableHeader>
                    <TableRow>
                        <TableHead>{by}</TableHead>
                        <TableHead className="w-1/3 max-sm:hidden" aria-hidden />
                        <TableHead className="text-right">{t('qnc.dash.metric_name.count')}</TableHead>
                        <TableHead className="text-right">{t('qnc.qty')}</TableHead>
                        <TableHead className="text-right">{t('qnc.cost')}</TableHead>
                        <TableHead className="text-right">{t('vx.downtime.share')}</TableHead>
                        <TableHead className="text-right">{t('vx.downtime.cumulative')}</TableHead>
                    </TableRow>
                </TableHeader>
                <TableBody>
                    {bars.map((b, i) => {
                        const matters = i === 0 || bars[i - 1].cumulative < FEW;
                        return (
                            <TableRow key={b.key || '–'}>
                                <TableCell className={matters ? 'font-medium' : undefined}>{label(b)}</TableCell>
                                <TableCell aria-hidden data-label="" className="max-sm:!block">
                                    <div className={cn('h-4 min-w-0.5 rounded-[2px]', matters ? 'bg-chart-1' : 'bg-signal-neutral/60')} style={{ width: `${(b[metric] / longest) * 100}%` }} />
                                </TableCell>
                                <TableCell className={strong('count', matters)}>{fmtNum(b.count)}</TableCell>
                                <TableCell className={strong('qty', matters)}>{fmtNum(b.qty, 1)}</TableCell>
                                <TableCell className={strong('cost', matters)}>{money(b.cost, currency, i18n.language)}</TableCell>
                                <TableCell className="whitespace-nowrap text-right">{fmtNum(b.share, 1)} %</TableCell>
                                <TableCell className="whitespace-nowrap text-right text-muted-foreground max-sm:hidden!">{fmtNum(b.cumulative, 1)} %</TableCell>
                            </TableRow>
                        );
                    })}
                </TableBody>
            </Table>
        </div>
    );
}

function costChart(months: QualityKpis['copq_by_month'], c: ChartTheme, name: (k: string) => string, currency: string, lang: string) {
    const base = chartBase(c);
    const used = COSTS.filter((k) => months.some((m) => m.cost[k] > 0));
    const month = (m: string) => new Date(`${m.slice(0, 7)}-01T12:00:00`).toLocaleDateString(lang, { month: 'short', year: 'numeric' });
    return {
        ...base,
        tooltip: { ...base.tooltip, trigger: 'axis', axisPointer: { type: 'shadow' }, valueFormatter: (v: number) => money(v, currency, lang) },
        legend: { ...base.legend, show: used.length > 1, left: 0, top: 0, itemHeight: 10 },
        grid: { left: 0, right: 8, top: used.length > 1 ? 36 : 12, bottom: 0, outerBoundsMode: 'same', outerBoundsContain: 'axisLabel' },
        xAxis: themedAxis(c, { type: 'category', data: months.map((m) => month(m.month)), axisTick: { show: false } }),
        yAxis: themedAxis(c, { type: 'value', axisLabel: { formatter: (v: number) => new Intl.NumberFormat(lang, { style: 'currency', currency, maximumFractionDigits: 0 }).format(v) } }),
        series: used.map((k) => ({
            name: name(k), type: 'bar', stack: 'copq', barMaxWidth: 48, data: months.map((m) => m.cost[k]), itemStyle: { color: c.series[COSTS.indexOf(k)] },
        })),
    };
}

/** Quality at a glance: the figures, the causes by weight, the cost of poor
 * quality month by month, whether CAPA arrive on time. */
export default function QualityDashboardPage() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const theme = useChartTheme();
    const [days, setDays] = useState(90);
    const [group, setGroup] = useState<(typeof GROUPS)[number]>('defect');
    const [metric, setMetric] = useState<Metric>('count');
    const from = daysAgoIso(days);
    const kpis = useQuery({ queryKey: ['qnc-kpis', selectedOrgId, days], queryFn: () => qualityApi.kpis(from), enabled: !!selectedOrgId });
    const pareto = useQuery({ queryKey: ['qnc-pareto', selectedOrgId, days, group, metric], queryFn: () => qualityApi.pareto(group, metric, from), enabled: !!selectedOrgId });
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('qnc.pick_org')}</p>;
    const k = kpis.data;
    const lang = i18n.language;
    const period = t('qnc.last_days', { count: days });
    const rate = (r: number | null | undefined) => ({ value: r == null ? '–' : fmtNum(r, 0), unit: r == null ? undefined : '%' });
    const bars = pareto.data?.bars ?? [];
    const months = k?.copq_by_month ?? [];
    const label = (b: ParetoBar) => (group === 'source' ? t(`qnc.source.${b.key}`, { defaultValue: b.key }) : group === 'category' ? t(`qnc.six_m.${b.key}`, { defaultValue: b.key }) : b.label || b.key)
        || t('qnc.dash.unnamed');
    const none = <div className="rounded-lg border bg-card"><EmptyState icon={BarChart3} title={t('qnc.dash.no_data')} description={t('qnc.dash.no_data_hint')} /></div>;
    return (
        <div className="space-y-6">
            <PageHeader title={t('qnc.dash.title')} description={t('qnc.dash.help')}
                actions={<NativeSelect aria-label={t('qnc.dash.period')} value={days} onChange={(e) => setDays(Number(e.target.value))}>
                    {[30, 90, 180, 365].map((d) => <option key={d} value={d}>{t('qnc.last_days', { count: d })}</option>)}
                </NativeSelect>} />
            <QueryState isLoading={kpis.isLoading} error={kpis.error} onRetry={() => void kpis.refetch()} skeleton="cards">
                <KpiGrid>
                    <KpiTile label={t('qnc.kpi.opened')} value={String(k?.opened ?? '–')} period={period} />
                    <KpiTile label={t('qnc.kpi.open')} value={String(k?.open_now ?? '–')} period={t('qnc.now')} />
                    <KpiTile label={t('qnc.kpi.overdue')} value={String(k?.overdue_now ?? '–')} tone={k?.overdue_now ? 'critical' : undefined} period={t('qnc.now')} help={t('qnc.kpi.overdue_help')} />
                    <KpiTile label={t('qnc.kpi.copq')} value={money(k?.copq.total, k?.currency, lang)} period={period} help={t('qnc.kpi.copq_help')} />
                    <KpiTile label={t('qnc.kpi.capa_on_time')} {...rate(k?.capa_on_time_rate)} period={period} help={t('qnc.kpi.capa_on_time_help')} />
                    <KpiTile label={t('qnc.kpi.effective')} {...rate(k?.effectiveness_rate)} period={period} help={t('qnc.kpi.effective_help')} />
                </KpiGrid>
            </QueryState>
            <Section title={t('qnc.dash.pareto')} description={t('qnc.dash.pareto_help')}
                actions={<>
                    <NativeSelect aria-label={t('qnc.dash.group_by')} value={group} onChange={(e) => setGroup(e.target.value as (typeof GROUPS)[number])}>
                        {GROUPS.map((g) => <option key={g} value={g}>{t(`qnc.dash.by.${g}`)}</option>)}
                    </NativeSelect>
                    <NativeSelect aria-label={t('qnc.dash.metric')} value={metric} onChange={(e) => setMetric(e.target.value as Metric)}>
                        {METRICS.map((m) => <option key={m} value={m}>{t(`qnc.dash.metric_name.${m}`)}</option>)}
                    </NativeSelect>
                </>}>
                <QueryState isLoading={pareto.isLoading} error={pareto.error} onRetry={() => void pareto.refetch()}>
                    {bars.length === 0 ? none : <RankedCauses bars={bars} metric={metric} by={t(`qnc.dash.by.${group}`)} label={label} currency={k?.currency} />}
                </QueryState>
            </Section>
            {!kpis.error && !kpis.isLoading && (
                <Section title={t('qnc.dash.copq')}>
                    {!months.some((m) => m.cost.total > 0) ? none : (
                        <div className="rounded-lg border bg-card p-4">
                            <ReactECharts style={{ height: 260 }} notMerge option={costChart(months, theme, (key) => t(`qnc.dash.cost.${key}`), k?.currency ?? 'EUR', lang)} />
                        </div>
                    )}
                </Section>
            )}
        </div>
    );
}
