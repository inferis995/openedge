import { useMemo, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import ReactECharts from 'echarts-for-react';
import { Plus, ShieldCheck } from '@/components/icons';
import { assessmentApi, type Assessment } from '@/api/assessment';
import { NoOrg, OrgPicker, StatusPill } from '@/components/assessment/common';
import { splitName } from '@/components/assessment/format';
import { LevelBar } from '@/components/assessment/Levels';
import { NewAssessmentDialog } from '@/components/assessment/NewAssessmentDialog';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { FilterChip } from '@/components/ui/filters';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile, Section } from '@/components/verticals/kit';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { chartBase, themedAxis, useChartTheme } from '@/hooks/useChartTheme';
import { fmtPct } from '@/lib/assessment';

const none = <span className="text-muted-foreground">–</span>;

function Percent({ value }: { value: number | null | undefined }) {
    const { i18n } = useTranslation();
    return value == null ? none : <span>{fmtPct(value, i18n.language)}<span className="text-muted-foreground"> %</span></span>;
}

/** The assessments: how far each one is and what it found, across the customers for who follows several. */
export default function AssessmentsPage() {
    const { t, i18n } = useTranslation();
    const navigate = useNavigate();
    const theme = useChartTheme();
    const { org, isGlobal, writer, orgs } = useAssessmentOrg();
    const [creating, setCreating] = useState(false);
    const [onlyOpen, setOnlyOpen] = useState(false);
    const list = useQuery({ queryKey: ['asm-list', org, onlyOpen], queryFn: () => assessmentApi.list(org as number, onlyOpen ? 'in_progress,review' : undefined), enabled: !!org });
    const all = isGlobal || orgs.length > 1;
    const dash = useQuery({ queryKey: ['asm-dash', org, all], queryFn: () => assessmentApi.dashboard(org, all), enabled: !!org || isGlobal });
    const lang = i18n.language;
    const customers = useMemo(() => dash.data ?? [], [dash.data]);
    const mine = customers.find((o) => o.org_id === org);
    const trendOption = useMemo(() => {
        const base = chartBase(theme);
        return {
            ...base, tooltip: { ...base.tooltip, trigger: 'axis', valueFormatter: (v: number) => `${fmtPct(v, lang)} %` }, legend: { ...base.legend, bottom: 0, type: 'scroll', show: all },
            grid: { left: 44, right: 16, top: 16, bottom: all ? 48 : 28 },
            xAxis: themedAxis(theme, { type: 'time', splitLine: { show: false } }),
            yAxis: themedAxis(theme, { type: 'value', min: 0, max: 100, axisLabel: { formatter: '{value} %' } }),
            series: customers.filter((o) => o.trend.length > 0).slice(0, theme.series.length).map((o, i) => ({
                name: o.name, type: 'line', showSymbol: true, symbolSize: 7, data: o.trend.map((p) => [p.at, p.compliance]), itemStyle: { color: theme.series[i] },
            })),
        };
    }, [customers, theme, lang, all]);
    const header = <PageHeader title={t('asm.title')} description={t('asm.help')}
        secondaryActions={<><OrgPicker /><Button asChild variant="outline"><Link to="/assessments/actions">{t('asm.nav.actions')}</Link></Button></>}
        actions={writer && org ? <Button onClick={() => setCreating(true)}><Plus className="size-4" aria-hidden />{t('asm.new')}</Button> : undefined} />;
    if (!org && !isGlobal) return <NoOrg header={<PageHeader title={t('asm.title')} description={t('asm.help')} />} />;
    const hasTrend = customers.some((o) => o.trend.length > 0);
    const rows = list.data ?? [];
    const names = (a: Assessment) => a.frameworks.map((f) => splitName(f.name, lang).short).join(', ');
    const canAnswer = (a: Assessment) => a.status === 'in_progress' && a.can_write;
    const interview = (a: Assessment, className?: string) => (
        <Button size="sm" variant="outline" asChild className={className}><Link to={`/assessments/${a.id}/interview`} onClick={(e) => e.stopPropagation()}>{t(a.summary.unanswered < a.summary.applicable ? 'asm.interview_continue' : 'asm.interview_start')}</Link></Button>
    );
    return (
        <div className="space-y-6">
            {header}
            {all && (
                <Section title={t('asm.by_customer')}>
                    <QueryState isLoading={dash.isLoading} error={dash.data ? undefined : dash.error} onRetry={() => void dash.refetch()}>
                        {customers.length === 0 ? <p className="text-sm text-muted-foreground">{t('asm.no_customers')}</p> : (
                            <div className="overflow-hidden rounded-lg border bg-card">
                                <Table>
                                    <TableHeader><TableRow>
                                        <TableHead>{t('asm.customer')}</TableHead><TableHead className="text-right">{t('asm.kpi.assessments')}</TableHead>
                                        <TableHead>{t('asm.latest')}</TableHead><TableHead className="text-right">{t('asm.kpi.compliance')}</TableHead>
                                        <TableHead className="text-right">{t('asm.kpi.open_gaps')}</TableHead><TableHead className="whitespace-nowrap text-right">{t('asm.kpi.high_gaps')}</TableHead>
                                        <TableHead className="text-right">{t('asm.kpi.open_actions')}</TableHead><TableHead className="text-right">{t('asm.act.overdue')}</TableHead>
                                    </TableRow></TableHeader>
                                    <TableBody>{customers.map((o) => (
                                        <TableRow key={o.org_id}>
                                            <TableCell className="font-medium">{o.name}</TableCell>
                                            <TableCell className="text-right">{o.assessments || none}</TableCell>
                                            <TableCell>{o.latest ? <span className="inline-flex items-center gap-3 whitespace-nowrap">{o.latest.number}<StatusPill status={o.latest.status} /></span> : none}</TableCell>
                                            <TableCell className="whitespace-nowrap text-right font-semibold"><Percent value={o.latest?.summary.compliance} /></TableCell>
                                            <TableCell className="text-right">{o.latest ? o.open_gaps : none}</TableCell>
                                            <TableCell className="text-right">{o.latest ? o.high_gaps : none}</TableCell>
                                            <TableCell className="text-right">{o.open_actions || none}</TableCell>
                                            <TableCell className={o.overdue_actions ? 'text-right font-semibold text-status-critical' : 'text-right'}>{o.overdue_actions || none}</TableCell>
                                        </TableRow>
                                    ))}</TableBody>
                                </Table>
                            </div>
                        )}
                    </QueryState>
                </Section>
            )}
            {org && mine && mine.assessments > 0 && (
                <KpiGrid className="md:grid-cols-2 lg:grid-cols-4 xl:grid-cols-4">
                    <KpiTile label={t('asm.kpi.compliance')} value={fmtPct(mine.latest?.summary.compliance, lang)} unit={mine.latest?.summary.compliance == null ? undefined : '%'} period={mine.latest && t('asm.kpi.of_latest', { number: mine.latest.number })} help={t('asm.kpi.compliance_help')} />
                    <KpiTile label={t('asm.kpi.maturity')} value={fmtPct(mine.latest?.summary.maturity, lang)} unit={mine.latest?.summary.maturity == null ? undefined : '/ 5'} period={mine.latest && t('asm.kpi.of_latest', { number: mine.latest.number })} />
                    <KpiTile label={t('asm.kpi.open_gaps')} value={mine.open_gaps} period={t('asm.kpi.high', { count: mine.high_gaps })} tone={mine.high_gaps ? 'warning' : undefined} />
                    <KpiTile label={t('asm.kpi.open_actions')} value={mine.open_actions} period={t('asm.kpi.overdue', { count: mine.overdue_actions })} tone={mine.overdue_actions ? 'critical' : undefined} />
                </KpiGrid>
            )}
            {org ? (
                <Section title={t('asm.list')} actions={(onlyOpen || rows.length > 0) && <FilterChip pressed={onlyOpen} onPressedChange={setOnlyOpen}>{t('asm.only_open')}</FilterChip>}>
                    <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()} errorTitle={t('asm.load_failed')}>
                        {rows.length === 0 ? (
                            <div className="rounded-lg border bg-card">{onlyOpen
                                ? <EmptyState icon={ShieldCheck} title={t('asm.empty_open')} action={<Button variant="outline" onClick={() => setOnlyOpen(false)}>{t('asm.show_all')}</Button>} />
                                : <EmptyState icon={ShieldCheck} title={t('asm.empty')} description={writer ? t('asm.empty_help') : undefined}
                                    action={writer ? <Button variant="outline" onClick={() => setCreating(true)}>{t('asm.new')}</Button> : undefined} />}</div>
                        ) : (
                            <>
                                <div className="overflow-hidden rounded-lg border bg-card max-lg:hidden">
                                    <Table>
                                        <TableHeader><TableRow>
                                            <TableHead className="w-[34%]">{t('asm.one')}</TableHead><TableHead>{t('asm.status_label')}</TableHead><TableHead className="xl:w-[18%]">{t('asm.progress')}</TableHead>
                                            <TableHead className="text-right">{t('asm.kpi.compliance')}</TableHead><TableHead className="text-right">{t('asm.kpi.open_gaps')}</TableHead><TableHead className="whitespace-nowrap text-right max-xl:hidden">{t('asm.kpi.high_gaps')}</TableHead>
                                            <TableHead><span className="sr-only">{t('asm.actions_col')}</span></TableHead>
                                        </TableRow></TableHeader>
                                        <TableBody>{rows.map((a) => (
                                            <TableRow key={a.id} className="cursor-pointer" onClick={() => navigate(`/assessments/${a.id}`)}>
                                                <TableCell><Link to={`/assessments/${a.id}`} onClick={(e) => e.stopPropagation()} className="font-medium hover:underline">{a.title}</Link>
                                                    <span className="block text-xs text-muted-foreground">{a.number}, {names(a)}</span></TableCell>
                                                <TableCell><StatusPill status={a.status} /></TableCell>
                                                <TableCell>{a.summary.applicable ? <span className="flex items-center gap-3"><LevelBar value={a.summary.coverage} className="max-xl:hidden" /><span className="shrink-0 xl:w-12 xl:text-right">{Math.round(a.summary.coverage)}<span className="text-muted-foreground"> %</span></span></span> : none}</TableCell>
                                                <TableCell className="whitespace-nowrap text-right font-semibold"><Percent value={a.summary.compliance} /></TableCell>
                                                <TableCell className="text-right">{a.summary.gaps}</TableCell>
                                                <TableCell className="text-right max-xl:hidden">{a.summary.high_gaps}</TableCell>
                                                <TableCell className="text-right">{canAnswer(a) && interview(a)}</TableCell>
                                            </TableRow>
                                        ))}</TableBody>
                                    </Table>
                                </div>
                                <ul className="divide-y rounded-lg border bg-card lg:hidden">{rows.map((a) => (
                                    <li key={a.id} className="space-y-3 px-4 py-3">
                                        <Link to={`/assessments/${a.id}`} className="block space-y-2">
                                            <span className="block"><span className="block font-medium">{a.title}</span><span className="block text-xs text-muted-foreground">{a.number}, {names(a)}</span></span>
                                            <span className="flex items-center justify-between gap-3 text-sm"><StatusPill status={a.status} />
                                                <span>{t('asm.kpi.compliance')} <span className="font-semibold"><Percent value={a.summary.compliance} /></span></span></span>
                                            {a.summary.applicable > 0 && <span className="flex items-center gap-3 text-sm"><LevelBar value={a.summary.coverage} /><span className="shrink-0 text-muted-foreground">{t('asm.kpi.answered', { done: a.summary.applicable - a.summary.unanswered, total: a.summary.applicable })}</span></span>}
                                        </Link>
                                        {canAnswer(a) && interview(a, 'min-h-11 max-sm:w-full')}
                                    </li>
                                ))}</ul>
                            </>
                        )}
                    </QueryState>
                </Section>
            ) : <p className="text-sm text-muted-foreground">{t('asm.pick_org_help')}</p>}
            {hasTrend && (
                <Section title={t('asm.trend')} description={t('asm.trend_help')}>
                    <div className="rounded-lg border bg-card p-4"><ReactECharts style={{ height: 260 }} option={trendOption} notMerge aria-label={t('asm.trend')} /></div>
                </Section>
            )}
            {creating && org && <NewAssessmentDialog org={org} onClose={(id) => { setCreating(false); if (id) navigate(`/assessments/${id}`); }} />}
        </div>
    );
}
