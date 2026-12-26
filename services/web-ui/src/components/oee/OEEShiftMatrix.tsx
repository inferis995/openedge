import { useMemo } from 'react';
import { Link } from 'react-router-dom';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { oeeApi, type OEEHistoryRow } from '@/api/dashboard';
import { CalendarClock } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { RangeBar } from '@/components/ui/range-bar';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { dayOf, formatMinutes, formatPercent, MISSING, OEE_FACTORS, OEE_PERIODS, oeeTone, shiftGrid, whyNoOee, type OEEPeriodName } from '@/lib/oee';
import { cn } from '@/lib/utils';
import { PlantClock } from './AnalysisBar';
import { OEEFigure } from './figures';

/** The OEE of every shift, a day under the other: a night shift is of the day it began. */
export function OEEShiftMatrix({ line, period, target }: { line: number | null; period: OEEPeriodName; target?: number }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const { data, isPending, isError, error, refetch, isPlaceholderData } = useQuery({
        queryKey: ['oee-by-shift', line, period],
        queryFn: ({ signal }) => oeeApi.byShift({ profile_id: line, from: OEE_PERIODS[period].from }, signal),
        placeholderData: keepPreviousData,
        refetchInterval: 5 * 60_000,
    });
    const grid = useMemo(() => (data ? shiftGrid(data.rows, data.tz) : null), [data]);
    if (isPending) return <PageSkeleton variant="table" rows={7} />;
    if (isError && !data) return <ErrorState title={t('oee.shifts_error')} error={error} onRetry={() => void refetch()} />;
    if (!grid || grid.shifts.length === 0) {
        return (
            <Card>
                <EmptyState icon={CalendarClock} title={t('oee.shifts_empty')} description={t('oee.shifts_empty_hint')}
                    action={<Button variant="outline" asChild><Link to="/shifts">{t('oee.open_shifts')}</Link></Button>} />
            </Card>
        );
    }
    return (
        <div className={cn('space-y-3', isPlaceholderData && 'opacity-60')}>
            <Card className="hidden overflow-hidden sm:block">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead className="w-32">{t('oee.day')}</TableHead>
                            {grid.shifts.map((s) => <TableHead key={s.id}>{s.name}</TableHead>)}
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {grid.days.map((d) => (
                            <TableRow key={d.date}>
                                <TableCell className="whitespace-nowrap align-top font-medium">{dayOf(d.date, lang)}</TableCell>
                                {d.cells.map((r, i) => <TableCell key={grid.shifts[i].id} className="align-top"><Shift r={r} target={target} /></TableCell>)}
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </Card>
            {/* On a phone a card a day, its shifts one under the other. */}
            <ul className="space-y-3 sm:hidden">
                {grid.days.map((d) => (
                    <li key={d.date}>
                        <Card className="p-4">
                            <h3 className="font-semibold">{dayOf(d.date, lang)}</h3>
                            <dl className="divide-y">
                                {d.cells.map((r, i) => (
                                    <div key={grid.shifts[i].id} className="py-3 last:pb-0">
                                        <dt className="mb-1 text-sm">{grid.shifts[i].name}</dt>
                                        <dd><Shift r={r} target={target} /></dd>
                                    </div>
                                ))}
                            </dl>
                        </Card>
                    </li>
                ))}
            </ul>
            <PlantClock tz={data?.tz} at={data?.to}>
                {target !== undefined && <p>{t('oee.notch_target', { value: formatPercent(target, Number.isInteger(target) ? 0 : 1, lang) })}</p>}
            </PlantClock>
        </div>
    );
}

function Shift({ r, target }: { r?: OEEHistoryRow; target?: number }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    if (!r) return <span className="text-muted-foreground">{MISSING}</span>;
    const why = whyNoOee(r);
    if (why) return <span className="text-muted-foreground">{t(`oee.why_${why}`)}</span>;
    const partly = r.coverage !== null && r.coverage < 95;
    const facts = [
        r.downtime_min > 0 && t('oee.stopped_for', { value: formatMinutes(r.downtime_min, lang) }),
        partly && t('oee.remark_coverage', { value: formatPercent(r.coverage, 0, lang) }),
    ].filter(Boolean);
    return (
        <div className="min-w-0 sm:max-w-72">
            <div className="flex items-center gap-3">
                <OEEFigure value={r.oee} className="text-base" />
                <RangeBar value={r.oee} target={target} tone={oeeTone(r.oee, target)} />
                {r.ongoing && <span className="shrink-0 text-xs text-muted-foreground">{t('oee.ongoing')}</span>}
            </div>
            <p className="mt-0.5 text-xs text-muted-foreground">
                {OEE_FACTORS.filter((f) => r[f] !== null).map((f) => `${t(`oee.${f}`)} ${formatPercent(r[f], 0, lang)}`).join(', ')}
            </p>
            {facts.map((x) => <p key={String(x)} className="text-xs text-muted-foreground">{x}</p>)}
        </div>
    );
}
