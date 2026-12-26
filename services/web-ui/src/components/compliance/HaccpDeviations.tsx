import { useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { CheckCircle2 } from '@/components/icons';

import { haccpApi, type Deviation } from '@/api/compliance';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { Segmented } from '@/components/ui/filters';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { fmtWhen } from '@/lib/mesFormat';
import { fmtLimits, fmtReading, fmtSpan, minutesSince } from './haccpText';
import SignaturesList from './SignaturesList';

const FILTERS = ['', 'open', 'action_recorded', 'closed'] as const;

/** Every time a point stayed out of its limits: how long, how far, what was done, who signed it. */
export default function HaccpDeviations({ onAction }: { onAction: (d: Deviation) => void }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const [status, setStatus] = useState<(typeof FILTERS)[number]>('');
    const { data: list = [], isLoading, error, refetch, dataUpdatedAt } = useQuery({ queryKey: ['haccp-deviations', status], queryFn: () => haccpApi.deviations(status || undefined), refetchInterval: 30_000 });
    const { data: ccps } = useQuery({ queryKey: ['haccp-ccps'], queryFn: haccpApi.ccps });
    const lasted = (d: Deviation) => minutesSince(d.started_at, d.ended_at ? new Date(d.ended_at).getTime() : dataUpdatedAt);
    return (
        <div className="space-y-3">
            <Segmented label={t('compliance.status')} value={status} onValueChange={setStatus}
                options={FILTERS.map((s) => ({ value: s, label: s ? t(`haccp.dev_filter.${s}`) : t('common.all_f') }))} />
            <QueryState isLoading={isLoading} error={list.length ? undefined : error} onRetry={() => void refetch()}>
                <div className="rounded-lg border bg-card">
                    {list.length === 0 && <EmptyState icon={CheckCircle2} title={status ? t('haccp.no_deviations_filter') : t('haccp.no_deviations')} description={status ? undefined : t('haccp.no_deviations_hint')} />}
                    <ul className="divide-y">
                        {list.map((d) => {
                            const unit = ccps?.find((c) => c.id === d.ccp_id)?.unit ?? '';
                            const facts: [string, ReactNode][] = [
                                [t('haccp.started'), fmtWhen(d.started_at)],
                                [t('haccp.ended'), d.ended_at ? fmtWhen(d.ended_at) : t('haccp.ongoing')],
                                [t('haccp.lasted'), fmtSpan(lasted(d), lang)],
                                [t('haccp.peak'), <>{fmtReading(d.peak_value, lang, d)} <span className="font-normal text-muted-foreground">{unit}</span></>],
                                [t('haccp.limit'), <>{fmtLimits(d, lang, t)} <span className="font-normal text-muted-foreground">{unit}</span></>],
                                ...(d.alarm_event_id ? [[t('haccp.alarm'), <Link key="a" className="text-primary hover:underline" to={`/alarms/${d.alarm_event_id}`}>{t('compliance.audit.id_n', { id: d.alarm_event_id })}</Link>] as [string, ReactNode]] : []),
                            ];
                            return (
                                <li key={d.id} className="space-y-3 p-4 text-sm">
                                    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
                                        <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
                                            <h3 className="text-base font-semibold">{d.ccp_name}</h3>
                                            <StatusBadge tone={d.status === 'open' ? 'critical' : d.status === 'closed' ? 'neutral' : 'info'}>{t(`haccp.dev_status.${d.status}`)}</StatusBadge>
                                        </div>
                                        {d.status !== 'closed' && <Button variant="outline" size="sm" className="max-sm:h-11 max-sm:w-full" onClick={() => onAction(d)}>{t('haccp.corrective.record_long')}</Button>}
                                    </div>
                                    <dl className="grid grid-cols-2 gap-x-6 gap-y-2 sm:flex sm:flex-wrap sm:gap-x-10">
                                        {facts.map(([k, v]) => <div key={k}><dt className="text-xs text-muted-foreground">{k}</dt><dd className="font-medium">{v}</dd></div>)}
                                    </dl>
                                    {d.corrective_actions?.map((a) => (
                                        <div key={a.id} className="space-y-0.5 border-l-2 pl-3">
                                            <p className="font-medium">{a.action_taken}</p>
                                            <p>{t('haccp.product_line', { what: t(`haccp.disposition.${a.product_disposition}`, { defaultValue: a.product_disposition }).toLowerCase() })}{a.disposition_note && `. ${a.disposition_note}`}</p>
                                            <p className="text-xs text-muted-foreground">{a.performed_by_name || a.performed_by}, {fmtWhen(a.performed_at)}</p>
                                        </div>
                                    ))}
                                    {d.corrective_actions?.some((a) => a.signature_id) && <SignaturesList recordType="haccp_deviation" recordId={String(d.id)} compact />}
                                </li>
                            );
                        })}
                    </ul>
                </div>
            </QueryState>
        </div>
    );
}
