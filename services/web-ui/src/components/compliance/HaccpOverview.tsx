import type { ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Thermometer } from '@/components/icons';

import { haccpApi, type Deviation, type PointStatus } from '@/api/compliance';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { ConnectionBanner, KpiGrid, KpiTile } from '@/components/verticals/kit';
import { livePoll } from '@/lib/livePoll';
import { fmtWhen } from '@/lib/mesFormat';
import type { StatusTone } from '@/lib/status';
import { cn } from '@/lib/utils';
import { fmtLimits, fmtReading, fmtSpan, minutesSince } from './haccpText';

const TONE: Record<PointStatus['state'], StatusTone> = { within: 'good', out: 'warning', deviation: 'critical', no_data: 'neutral' };
/** What needs a person first. */
const rank = (p: PointStatus) => (!p.ccp.enabled ? 9 : p.state === 'deviation' ? 0 : p.state === 'out' ? 1 : p.due ? 2 : p.state === 'no_data' ? 3 : 4);

const None = () => <span className="text-muted-foreground">–</span>;

/** The control points now: what waits for a corrective action, then every point with its limits, last check and what is late. */
export default function HaccpOverview({ onAction, onNew }: { onAction: (d: Deviation) => void; onNew?: () => void }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const { data, isLoading, error, refetch, dataUpdatedAt } = useQuery({ queryKey: ['haccp-status'], queryFn: haccpApi.status, refetchInterval: livePoll(15_000) });
    if (isLoading) return <PageSkeleton variant="table" rows={6} />;
    if (!data) return <ErrorState error={error} onRetry={() => void refetch()} />;
    if (data.points.length === 0) {
        return (
            <div className="rounded-lg border bg-card">
                <EmptyState icon={Thermometer} title={t('haccp.empty')} description={t('haccp.empty_hint')} action={onNew && <Button variant="outline" onClick={onNew}>{t('haccp.new')}</Button>} />
            </div>
        );
    }
    const points = [...data.points].sort((a, b) => rank(a) - rank(b) || a.ccp.name.localeCompare(b.ccp.name, lang));
    const on = points.filter((p) => p.ccp.enabled);
    const outside = on.filter((p) => p.state === 'out' || p.state === 'deviation').length;
    const late = on.filter((p) => p.due).length;
    const waiting = data.actions_required;
    const unitOf = (d: Deviation) => points.find((p) => p.ccp.id === d.ccp_id)?.ccp.unit ?? '';

    const state = (p: PointStatus) => (p.ccp.enabled ? <StatusBadge tone={TONE[p.state]}>{t(`haccp.state.${p.state}`)}</StatusBadge> : <StatusBadge tone="neutral">{t('vx.ccp.off')}</StatusBadge>);
    const value = (p: PointStatus): ReactNode => p.last_record ? (
        <span title={String(p.last_record.value)} className={cn('font-semibold', p.ccp.enabled && p.state === 'deviation' && 'text-status-critical', p.ccp.enabled && p.state === 'out' && 'text-status-warning')}>
            {fmtReading(p.last_record.value, lang, p.ccp)} <span className="text-xs font-normal text-muted-foreground">{p.ccp.unit}</span>
        </span>
    ) : <None />;
    const next = (p: PointStatus): ReactNode => {
        if (!p.ccp.enabled) return <None />;
        if (p.due) return <StatusBadge tone="warning">{p.next_due ? t('haccp.late_by', { time: fmtSpan(minutesSince(p.next_due), lang) }) : t('haccp.never_checked')}</StatusBadge>;
        return p.next_due ? t('haccp.by_time', { at: fmtWhen(p.next_due) }) : <None />;
    };

    return (
        <div className="space-y-6">
            <ConnectionBanner errors={error ? [error] : []} lastUpdate={dataUpdatedAt || undefined} />
            {waiting.length > 0 && (
                <section role="alert" className="overflow-hidden rounded-lg border border-status-critical/40 bg-card">
                    <h2 className="bg-status-critical/10 px-4 py-2 font-semibold text-status-critical">{t('haccp.actions_required', { count: waiting.length })}</h2>
                    <ul className="divide-y">
                        {waiting.map((d) => (
                            <li key={d.id} className="flex flex-wrap items-center justify-between gap-x-6 gap-y-2 px-4 py-2.5 text-sm">
                                <div className="min-w-0">
                                    <p className="font-medium">{d.ccp_name}</p>
                                    <p className="text-muted-foreground">{t('haccp.waiting_line', { value: `${fmtReading(d.peak_value, lang, d)} ${unitOf(d)}`, limits: `${fmtLimits(d, lang, t)} ${unitOf(d)}`, at: fmtWhen(d.started_at) })}</p>
                                </div>
                                <Button variant="outline" size="sm" className="max-sm:h-11 max-sm:w-full" onClick={() => onAction(d)}>{t('haccp.corrective.record_long')}</Button>
                            </li>
                        ))}
                    </ul>
                </section>
            )}
            <KpiGrid className="md:grid-cols-4 xl:grid-cols-4">
                <KpiTile label={t('haccp.kpi.points')} value={on.length} />
                <KpiTile label={t('haccp.kpi.outside')} value={outside} tone={outside ? 'critical' : undefined} />
                <KpiTile label={t('haccp.kpi.late')} value={late} tone={late ? 'warning' : undefined} />
                <KpiTile label={t('haccp.kpi.waiting')} value={waiting.length} tone={waiting.length ? 'critical' : undefined} />
            </KpiGrid>

            <div className="rounded-lg border bg-card">
                <ul className="divide-y sm:hidden">
                    {points.map((p) => (
                        <li key={p.ccp.id} className={cn('space-y-1.5 px-4 py-3 text-sm', !p.ccp.enabled && 'opacity-60')}>
                            <div className="flex items-start justify-between gap-3">
                                <span className="min-w-0"><span className="block text-base font-medium">{p.ccp.name}</span><span className="block text-xs text-muted-foreground">{p.ccp.location}</span></span>
                                <span className="shrink-0 text-xl">{value(p)}</span>
                            </div>
                            <div className="flex items-center justify-between gap-3">{state(p)}<span className="text-muted-foreground">{t('haccp.limit')} {fmtLimits(p.ccp, lang, t)} {p.ccp.unit}</span></div>
                            <div className="flex items-center justify-between gap-3 text-xs text-muted-foreground"><span>{p.last_record ? fmtWhen(p.last_record.at) : t('haccp.no_record')}</span><span>{next(p)}</span></div>
                        </li>
                    ))}
                </ul>
                <div className="max-sm:hidden">
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('haccp.ccp')}</TableHead><TableHead>{t('compliance.status')}</TableHead>
                            <TableHead className="text-right">{t('haccp.last_value')}</TableHead><TableHead className="text-right">{t('haccp.limits')}</TableHead>
                            <TableHead>{t('haccp.last_check')}</TableHead><TableHead>{t('haccp.next_check')}</TableHead><TableHead>{t('haccp.source')}</TableHead>
                        </TableRow></TableHeader>
                        <TableBody>
                            {points.map((p) => (
                                <TableRow key={p.ccp.id} className={cn(!p.ccp.enabled && 'text-muted-foreground')}>
                                    <TableCell><span className="block font-medium">{p.ccp.name}</span><span className="block text-xs text-muted-foreground">{p.ccp.location}</span></TableCell>
                                    <TableCell>{state(p)}</TableCell>
                                    <TableCell className="whitespace-nowrap text-right text-base">{value(p)}</TableCell>
                                    <TableCell className="whitespace-nowrap text-right">{fmtLimits(p.ccp, lang, t)} <span className="text-xs text-muted-foreground">{p.ccp.unit}</span></TableCell>
                                    <TableCell className="whitespace-nowrap">{p.last_record ? fmtWhen(p.last_record.at) : <None />}</TableCell>
                                    <TableCell className="whitespace-nowrap">{next(p)}</TableCell>
                                    <TableCell>{p.ccp.tag_id ? p.ccp.tag_alias : t('haccp.manual')}</TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
            </div>
        </div>
    );
}
