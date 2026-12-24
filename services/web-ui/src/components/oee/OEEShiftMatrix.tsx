import { useQuery } from '@tanstack/react-query';
import { useMemo, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { CalendarClock } from '@/components/icons';

import { oeeApi, OEEShiftRow } from '@/api/dashboard';
import { Card } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { cn } from '@/lib/utils';
import { AnalysisBar, num, oeeTone, TYPICAL } from './shared';

// Shifts down, days across, the most recent day first: the sheet a production
// manager asks for in the morning. The figures come from the hourly snapshots
// (/api/oee/by-shift).

interface Props {
    profileId: number | null; // null = the whole plant
    target?: number;
    picker?: ReactNode;
    onExport?: () => void;
}

type Range = '7d' | '30d';

const RANGE_CFG: Record<Range, { days: number; label: string }> = {
    '7d':  { days: 7,  label: 'oee.range_7d' },
    '30d': { days: 30, label: 'oee.range_30d' },
};

const formatDayLabel = (iso: string, lang: string): string =>
    new Date(iso).toLocaleDateString(lang, { weekday: 'short', day: 'numeric', month: 'numeric' });

export const OEEShiftMatrix = ({ profileId, target, picker, onExport }: Props) => {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const [range, setRange] = useState<Range>('7d');
    const cfg = RANGE_CFG[range];

    const { data, isLoading, isError, error, refetch } = useQuery({
        queryKey: ['oee-by-shift', profileId, range],
        // Window computed at fetch time: reading the clock during render is impure.
        queryFn: () => {
            const now = Date.now();
            return oeeApi.byShift({
                profile_id: profileId,
                from: new Date(now - cfg.days * 86400_000).toISOString(),
                to: new Date(now).toISOString(),
            });
        },
    });

    const { shifts, dates } = useMemo(() => {
        const shiftMap = new Map<number, { id: number; name: string; byDate: Map<string, OEEShiftRow> }>();
        const dateSet = new Set<string>();
        for (const r of data ?? []) {
            dateSet.add(r.date);
            const shift = shiftMap.get(r.shift_id) ?? { id: r.shift_id, name: r.shift_name, byDate: new Map<string, OEEShiftRow>() };
            shiftMap.set(r.shift_id, shift);
            shift.byDate.set(r.date, r);
        }
        return {
            shifts: Array.from(shiftMap.values()).sort((a, b) => a.id - b.id),
            dates: Array.from(dateSet).sort().reverse(),
        };
    }, [data]);

    const detail = (r: OEEShiftRow) => t('oee.shift_cell', {
        oee: num(r.oee, lang, 1), a: num(r.availability, lang), p: num(r.performance, lang), q: num(r.quality, lang), h: num(r.hours, lang),
    });

    return (
        <div className="space-y-4">
            <AnalysisBar picker={picker} range={range} onRange={setRange} onExport={onExport}
                ranges={(Object.keys(RANGE_CFG) as Range[]).map((r) => ({ value: r, label: t(RANGE_CFG[r].label) }))}
                help={t('oeeProfiles.by_shift_hint')} />
            {isLoading ? <PageSkeleton variant="table" rows={3} />
                : isError ? <ErrorState title={t('oee.shift_matrix_error')} error={error} onRetry={() => void refetch()} />
                    : shifts.length === 0 ? (
                        <Card><EmptyState icon={CalendarClock} title={t('oee.shift_matrix_empty')} description={t('oee.shift_matrix_check')} /></Card>
                    ) : (
                        <>
                            <Card className="overflow-hidden">
                                <Table>
                                    <TableHeader>
                                        <TableRow>
                                            <TableHead className="sticky left-0 bg-muted">{t('oee.shift')}</TableHead>
                                            {dates.map((d) => <TableHead key={d} className="whitespace-nowrap text-right">{formatDayLabel(d, lang)}</TableHead>)}
                                        </TableRow>
                                    </TableHeader>
                                    <TableBody>
                                        {shifts.map((s) => (
                                            <TableRow key={s.id}>
                                                <TableCell className="sticky left-0 whitespace-nowrap bg-card font-medium">{s.name}</TableCell>
                                                {dates.map((d) => {
                                                    const row = s.byDate.get(d);
                                                    if (!row) return <TableCell key={d} className="text-right text-muted-foreground">–</TableCell>;
                                                    const low = oeeTone(row.oee, target) === 'warning';
                                                    return (
                                                        <TableCell key={d} className="text-right" title={detail(row)}>
                                                            <span className={cn('rounded-sm px-1.5 py-0.5 text-base', low ? 'bg-status-warning/12 font-semibold text-status-warning' : 'font-medium')}>
                                                                {num(row.oee, lang)}
                                                            </span>
                                                        </TableCell>
                                                    );
                                                })}
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            </Card>
                            <p className="text-sm text-muted-foreground">{t('oee.shift_matrix_legend', { target: target || TYPICAL })}</p>
                        </>
                    )}
        </div>
    );
};
