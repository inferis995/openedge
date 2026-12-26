import { useQuery } from '@tanstack/react-query';
import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { BarChart3 } from '@/components/icons';

import { oeeApi, type OEELossCategoryAgg } from '@/api/dashboard';
import { Card, CardHeader, CardTitle } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState } from '@/components/ui/page-state';
import { Skeleton } from '@/components/ui/skeleton';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { AnalysisBar, num, Pct } from './shared';

// Where the time went: the big losses (ISO 22400-2) from the largest down,
// with the running total, and above them how often the line fails and how long
// it takes to put right. Filled by the server on its own (PopulateLossEvents).

interface Props {
    profileId: number;
    picker?: ReactNode;
    onExport?: () => void;
}

type Range = '24h' | '7d' | '30d';

const RANGE_CFG: Record<Range, { hours: number; label: string }> = {
    '24h': { hours: 24,      label: 'oee.range_24h' },
    '7d':  { hours: 24 * 7,  label: 'oee.range_7d' },
    '30d': { hours: 24 * 30, label: 'oee.range_30d' },
};

/** Minutes as people say them: 12 min, 3,4 h, 2,1 g. */
const duration = (m: number, lang: string, day: string): { value: string; unit: string } => {
    if (m < 60) return { value: num(m, lang), unit: 'min' };
    if (m < 1440) return { value: num(m / 60, lang, 1), unit: 'h' };
    return { value: num(m / 1440, lang, 1), unit: day };
};

// Window computed at fetch time (inside queryFn): reading the clock during render is impure.
const windowEndingNow = (hours: number): { from: string; to: string } => {
    const now = Date.now();
    return {
        from: new Date(now - hours * 3600_000).toISOString(),
        to: new Date(now).toISOString(),
    };
};

export const OEELossPareto = ({ profileId, picker, onExport }: Props) => {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const [range, setRange] = useState<Range>('7d');
    const cfg = RANGE_CFG[range];

    const { data: lossData, isLoading, error, refetch } = useQuery({
        queryKey: ['oee-loss-tree', profileId, range],
        queryFn: () => {
            const { from, to } = windowEndingNow(cfg.hours);
            return oeeApi.lossTree({ profile_id: profileId, from, to });
        },
    });

    const { data: reliab } = useQuery({
        queryKey: ['oee-reliability', profileId, range],
        queryFn: () => {
            const { from, to } = windowEndingNow(cfg.hours);
            return oeeApi.reliability(profileId, from, to);
        },
    });

    const dur = (m: number) => duration(m, lang, t('oee.unit_days_short'));
    const none = <span className="text-muted-foreground">–</span>;
    const mttr = reliab && reliab.mttr_minutes > 0 ? dur(reliab.mttr_minutes) : null;
    const total = lossData ? dur(lossData.total_minutes) : null;
    const rows = [...(lossData?.categories ?? [])].sort((a, b) => b.total_minutes - a.total_minutes);
    const cause = (r: OEELossCategoryAgg) => t(`oee.loss_${r.code}`, { defaultValue: r.display_label });
    const biggest = Math.max(1, ...rows.map((r) => r.percent_of_total));

    return (
        <div className="space-y-4">
            <AnalysisBar picker={picker} range={range} onRange={setRange} onExport={onExport}
                ranges={(Object.keys(RANGE_CFG) as Range[]).map((r) => ({ value: r, label: t(RANGE_CFG[r].label) }))}
                help={t('oee.pareto_empty_hint')} />

            <KpiGrid className="md:grid-cols-4 xl:grid-cols-4">
                <KpiTile label={t('oee.lost_time')} value={total ? total.value : none} unit={total?.unit} />
                <KpiTile label={t('oee.breakdowns')} value={reliab?.breakdown_count ?? 0} />
                <KpiTile label={t('oee.mtbf_label')} help={t('oee.mtbf_desc')}
                    value={reliab && reliab.mtbf_hours > 0 ? num(reliab.mtbf_hours, lang, 1) : none} unit={reliab && reliab.mtbf_hours > 0 ? 'h' : undefined} />
                <KpiTile label={t('oee.mttr_label')} help={t('oee.mttr_desc')} value={mttr ? mttr.value : none} unit={mttr?.unit} />
            </KpiGrid>

            <Card className="overflow-hidden">
                <CardHeader><CardTitle>{t('oee.pareto_title')}</CardTitle></CardHeader>
                {isLoading ? (
                    <div className="space-y-3 px-4 pb-4" aria-busy="true">{[0, 1, 2, 3].map((i) => <Skeleton key={i} className="h-7 w-full" />)}</div>
                ) : error ? (
                    <ErrorState error={error} onRetry={() => void refetch()} className="m-4 mt-0" />
                ) : !lossData || lossData.total_minutes === 0 ? (
                    <EmptyState icon={BarChart3} title={t('oee.pareto_empty')} description={t('oee.pareto_empty_hint')} className="border-t" />
                ) : (
                    <>
                        <div className="max-sm:hidden">
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('oee.loss_cause')}</TableHead>
                                        <TableHead>{t('oee.loss_factor')}</TableHead>
                                        <TableHead className="text-right">{t('oee.loss_events')}</TableHead>
                                        <TableHead className="text-right">{t('oee.loss_time')}</TableHead>
                                        <TableHead className="w-[26%] max-sm:hidden" aria-hidden />
                                        <TableHead className="text-right">{t('oee.loss_share')}</TableHead>
                                        <TableHead className="text-right">{t('oee.loss_cumulative')}</TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {rows.map((r, i) => {
                                        const d = dur(r.total_minutes);
                                        const cumulative = rows.slice(0, i + 1).reduce((a, x) => a + x.percent_of_total, 0);
                                        const zero = r.total_minutes === 0;
                                        return (
                                            <TableRow key={r.category_id} className={zero ? 'text-muted-foreground' : undefined}>
                                                <TableCell className={zero ? undefined : 'font-medium'}>{cause(r)}</TableCell>
                                                <TableCell className="text-muted-foreground">{t(`oee.${r.pillar}`, { defaultValue: r.pillar })}</TableCell>
                                                <TableCell className="text-right">{r.events_count}</TableCell>
                                                <TableCell className="whitespace-nowrap text-right">
                                                    <span className={zero ? undefined : 'font-semibold'}>{d.value}</span> <span className="text-muted-foreground">{d.unit}</span>
                                                </TableCell>
                                                <TableCell className="max-sm:hidden" aria-hidden>
                                                    <div className="h-3 rounded-[2px] bg-signal-neutral" style={{ width: `${(r.percent_of_total / biggest) * 100}%` }} />
                                                </TableCell>
                                                <TableCell className="text-right"><Pct value={r.percent_of_total} /></TableCell>
                                                <TableCell className="text-right text-muted-foreground">{zero ? '–' : <Pct value={Math.min(100, cumulative)} />}</TableCell>
                                            </TableRow>
                                        );
                                    })}
                                </TableBody>
                            </Table>
                        </div>
                        <ul className="divide-y border-t sm:hidden">
                            {rows.filter((r) => r.total_minutes > 0).map((r) => {
                                const d = dur(r.total_minutes);
                                return (
                                    <li key={r.category_id} className="space-y-1.5 px-4 py-3">
                                        <div className="flex items-baseline justify-between gap-3">
                                            <span className="min-w-0 font-medium">{cause(r)}</span>
                                            <span className="whitespace-nowrap font-semibold">{d.value} <span className="font-normal text-muted-foreground">{d.unit}</span></span>
                                        </div>
                                        <div aria-hidden className="h-2 rounded-[2px] bg-signal-neutral" style={{ width: `${(r.percent_of_total / biggest) * 100}%` }} />
                                        <div className="flex justify-between gap-3 text-sm text-muted-foreground">
                                            <span>{t(`oee.${r.pillar}`, { defaultValue: r.pillar })}, {t('oee.events', { count: r.events_count })}</span>
                                            <Pct value={r.percent_of_total} />
                                        </div>
                                    </li>
                                );
                            })}
                        </ul>
                    </>
                )}
            </Card>
        </div>
    );
};
