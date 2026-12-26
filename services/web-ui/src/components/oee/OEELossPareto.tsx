import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { oeeApi, type OEELossTree, type OEEReliability } from '@/api/dashboard';
import { BarChart3 } from '@/components/icons';
import { Card, CardHeader, CardTitle } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { RangeBar } from '@/components/ui/range-bar';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { formatMinutes, formatNumber, formatPercent, MISSING, OEE_PERIODS, type OEEPeriodName } from '@/lib/oee';
import { cn } from '@/lib/utils';
import { PlantClock } from './AnalysisBar';

/** Where the time of a line went, the largest loss first, and how often it breaks down. */
export function OEELossPareto({ line, period }: { line: number; period: OEEPeriodName }) {
    const { t } = useTranslation();
    const { from } = OEE_PERIODS[period];
    const losses = useQuery({
        queryKey: ['oee-loss-tree', line, period],
        queryFn: ({ signal }) => oeeApi.lossTree({ profile_id: line, from }, signal),
        placeholderData: keepPreviousData,
    });
    const reliability = useQuery({
        queryKey: ['oee-reliability', line, period],
        queryFn: ({ signal }) => oeeApi.reliability(line, { from }, signal),
        placeholderData: keepPreviousData,
    });
    if (losses.isPending || reliability.isPending) return <PageSkeleton variant="table" rows={5} />;
    const failed = losses.error ?? reliability.error;
    if (failed && (!losses.data || !reliability.data)) {
        return <ErrorState title={t('oee.losses_error')} error={failed} onRetry={() => { void losses.refetch(); void reliability.refetch(); }} />;
    }
    if (!losses.data || !reliability.data) return null;
    return (
        <div className={cn('space-y-4', (losses.isPlaceholderData || reliability.isPlaceholderData) && 'opacity-60')}>
            <Reliability r={reliability.data} lost={losses.data.total_minutes} />
            <Pareto tree={losses.data} />
            <PlantClock tz={losses.data.tz} at={losses.data.to} />
        </div>
    );
}

function Reliability({ r, lost }: { r: OEEReliability; lost: number }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const partly = r.coverage !== null && r.coverage < 95 ? t('oee.remark_coverage', { value: formatPercent(r.coverage, 0, lang) }) : undefined;
    const why = r.breakdown_count === 0 ? t('oee.no_breakdowns') : r.mtbf_minutes === null ? t('oee.run_not_measured') : undefined;
    return (
        <KpiGrid className="xl:grid-cols-5">
            <KpiTile label={t('oee.lost_time')} value={formatMinutes(lost, lang)} />
            <KpiTile label={t('oee.breakdowns')} value={formatNumber(r.breakdown_count, 0, lang)} help={t('oee.breakdowns_help')} />
            <KpiTile label={t('oee.mtbf')} value={formatMinutes(r.mtbf_minutes, lang)} period={why} help={t('oee.mtbf_help')} />
            <KpiTile label={t('oee.mttr')} value={formatMinutes(r.mttr_minutes, lang)} help={t('oee.mttr_help')} />
            <KpiTile className="max-xl:col-span-2" label={t('oee.run_time')} value={r.total_run_min === null ? MISSING : formatMinutes(r.total_run_min, lang)}
                period={r.total_run_min === null ? t('oee.run_not_measured') : partly} />
        </KpiGrid>
    );
}

function Pareto({ tree }: { tree: OEELossTree }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    // A category without minutes may be one that nothing measures: it is not told as a zero.
    const found = tree.categories.filter((c) => c.total_minutes > 0).sort((a, b) => b.total_minutes - a.total_minutes);
    const rows = found.map((c, i) => ({
        id: c.category_id, name: t(`oee.loss_${c.code}`, { defaultValue: c.display_label }), factor: t(`oee.${c.pillar}`), count: c.events_count,
        time: formatMinutes(c.total_minutes, lang), bar: (100 * c.total_minutes) / found[0].total_minutes,
        share: formatPercent(c.percent_of_total, 0, lang),
        cumulative: formatPercent(Math.min(100, found.slice(0, i + 1).reduce((sum, x) => sum + x.percent_of_total, 0)), 0, lang),
    }));
    return (
        <Card className="@container overflow-hidden">
            <CardHeader><CardTitle>{t('oee.losses_title')}</CardTitle></CardHeader>
            {rows.length === 0 ? <EmptyState icon={BarChart3} title={t('oee.losses_empty')} description={t('oee.losses_from')} className="border-t" />
                : (
                    <>
                        <div className="hidden @2xl:block">
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('oee.loss_cause')}</TableHead>
                                        <TableHead>{t('oee.loss_factor')}</TableHead>
                                        <TableHead className="text-right">{t('oee.loss_stops')}</TableHead>
                                        <TableHead className="text-right">{t('oee.loss_time')}</TableHead>
                                        <TableHead className="w-[26%]" aria-hidden />
                                        <TableHead className="text-right">{t('oee.loss_share')}</TableHead>
                                        <TableHead className="text-right">{t('oee.loss_cumulative')}</TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {rows.map((r) => (
                                        <TableRow key={r.id}>
                                            <TableCell className="font-medium">{r.name}</TableCell>
                                            <TableCell className="text-muted-foreground">{r.factor}</TableCell>
                                            <TableCell className="text-right">{r.count}</TableCell>
                                            <TableCell className="whitespace-nowrap text-right font-semibold">{r.time}</TableCell>
                                            <TableCell aria-hidden><RangeBar value={r.bar} className="h-3" /></TableCell>
                                            <TableCell className="text-right">{r.share}</TableCell>
                                            <TableCell className="text-right text-muted-foreground">{r.cumulative}</TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                        <ul className="divide-y border-t @2xl:hidden">
                            {rows.map((r) => (
                                <li key={r.id} className="space-y-1.5 px-4 py-3">
                                    <div className="flex items-baseline justify-between gap-3">
                                        <span className="min-w-0 font-medium">{r.name}</span>
                                        <span className="whitespace-nowrap font-semibold">{r.time}</span>
                                    </div>
                                    <RangeBar value={r.bar} />
                                    <div className="flex justify-between gap-3 text-sm text-muted-foreground">
                                        <span>{r.factor}, {t('oee.stops', { count: r.count })}</span>
                                        <span>{r.share}</span>
                                    </div>
                                </li>
                            ))}
                        </ul>
                    </>
                )}
        </Card>
    );
}
