import type { ReactNode } from 'react';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { oeeApi, type OEELossTree, type OEEReliability } from '@/api/dashboard';
import { CheckCircle2 } from '@/components/icons';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { RangeBar } from '@/components/ui/range-bar';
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
            <Reliability r={reliability.data} />
            <Pareto tree={losses.data} />
        </div>
    );
}

/** "8,2 h" is easier to compare than minutes; under an hour minutes say more. */
function Reliability({ r }: { r: OEEReliability }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const partly = r.coverage !== null && r.coverage < 95 ? t('oee.remark_coverage', { value: formatPercent(r.coverage, 0, lang) }) : undefined;
    const why = r.breakdown_count === 0 ? t('oee.no_breakdowns') : r.mtbf_minutes === null ? t('oee.run_not_measured') : undefined;
    return (
        <KpiGrid className="md:grid-cols-4 xl:grid-cols-4">
            <KpiTile label={t('oee.breakdowns')} value={formatNumber(r.breakdown_count, 0, lang)} help={t('oee.breakdowns_help')} />
            <KpiTile label={t('oee.mtbf')} value={formatMinutes(r.mtbf_minutes, lang)} period={why} help={t('oee.mtbf_help')} />
            <KpiTile label={t('oee.mttr')} value={formatMinutes(r.mttr_minutes, lang)} help={t('oee.mttr_help')} />
            <KpiTile label={t('oee.run_time')} value={r.total_run_min === null ? MISSING : formatMinutes(r.total_run_min, lang)}
                period={r.total_run_min === null ? t('oee.run_not_measured') : partly} />
        </KpiGrid>
    );
}

function Pareto({ tree }: { tree: OEELossTree }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const found = tree.categories.filter((c) => c.total_minutes > 0).sort((a, b) => b.total_minutes - a.total_minutes);
    const most = found[0]?.total_minutes ?? 0;
    return (
        <Card>
            <CardHeader className="flex-row items-baseline justify-between gap-3 space-y-0">
                <CardTitle>{t('oee.losses_title')}</CardTitle>
                {found.length > 0 && <p className="text-sm text-muted-foreground">{t('oee.losses_total', { value: formatMinutes(tree.total_minutes, lang) })}</p>}
            </CardHeader>
            <CardContent className="space-y-4">
                {found.length === 0
                    ? <EmptyState icon={CheckCircle2} title={t('oee.losses_empty')} description={t('oee.losses_from')} />
                    : (
                        <ul className="space-y-3">
                            {found.map((c) => (
                                <Loss key={c.category_id} name={t(`oee.loss_${c.code}`, { defaultValue: c.display_label })} of={t(`oee.${c.pillar}`)}
                                    share={formatPercent(c.percent_of_total, 0, lang)} bar={(100 * c.total_minutes) / most}>
                                    {t('oee.stops', { count: c.events_count, time: formatMinutes(c.total_minutes, lang) })}
                                </Loss>
                            ))}
                        </ul>
                    )}
                <PlantClock tz={tree.tz} at={tree.to}>
                    {found.length > 0 && <p>{t('oee.losses_from')}</p>}
                </PlantClock>
            </CardContent>
        </Card>
    );
}

function Loss({ name, of, share, bar, children }: { name: string; of: string; share: string; bar: number; children: ReactNode }) {
    return (
        <li>
            <div className="flex flex-wrap items-baseline justify-between gap-x-4 text-sm">
                <p><span className="font-medium">{name}</span><span className="text-muted-foreground">, {of.toLowerCase()}</span></p>
                <p className="ml-auto text-muted-foreground">{children}<span className="ml-3 inline-block w-11 text-right font-semibold text-foreground">{share}</span></p>
            </div>
            <RangeBar value={bar} className="mt-1.5 h-2.5" />
        </li>
    );
}
