import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, Check, ChevronRight, Thermometer } from '@/components/icons';

import { haccpApi, type PointStatus } from '@/api/compliance';
import { showApiError } from '@/lib/api-error-handler';
import { fmtTime } from '@/lib/mesFormat';
import { limitsText, parseReading, withinLimits } from '@/lib/haccp';
import { cn } from '@/lib/utils';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { PageHeader } from '@/components/ui/page-header';
import { StatusBadge } from '@/components/ui/status-badge';
import { ConnectionBanner } from '@/components/verticals/kit';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';

/**
 * Manual readings, made for a phone (the installed app): the points read by
 * hand (or due for a check), one big field each, the limit beside it, and
 * an immediate answer when the value is out of the limits.
 */
const HaccpReadingPage = () => {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const online = useOnlineStatus();
    const { data, isLoading, error, refetch, dataUpdatedAt } = useQuery({ queryKey: ['haccp-status'], queryFn: haccpApi.status, refetchInterval: 30_000 });
    const [picked, setPicked] = useState<PointStatus | null>(null);
    const [value, setValue] = useState('');
    const [note, setNote] = useState('');
    const [done, setDone] = useState<{ name: string; within: boolean } | null>(null);
    const save = useMutation({
        mutationFn: () => haccpApi.reading(picked!.ccp.id, parseReading(value)!, note),
        onSuccess: (r) => {
            setDone({ name: picked!.ccp.name, within: r.record.within });
            setPicked(null);
            setValue('');
            setNote('');
            qc.invalidateQueries({ queryKey: ['haccp-status'] });
        },
        onError: (e) => showApiError(e, t('haccp.reading.failed')),
    });
    const points = (data?.points ?? []).filter((p) => p.ccp.enabled)
        .sort((a, b) => Number(!!a.ccp.tag_id) - Number(!!b.ccp.tag_id) || Number(b.due) - Number(a.due));
    const v = parseReading(value);
    const out = v !== null && picked !== null && !withinLimits(picked.ccp, v);

    return (
        <div className="mx-auto max-w-md space-y-4">
            <PageHeader
                title={t('haccp.reading.title')}
                icon={Thermometer}
                description={t('vx.reading.help')}
                breadcrumbs={[{ label: t('haccp.title'), to: '/haccp' }, { label: t('haccp.reading.title') }]}
            />
            <ConnectionBanner errors={error ? [error] : []} lastUpdate={dataUpdatedAt || undefined} />
            {done && (
                <div role="status" className={cn('flex items-center gap-2 rounded-lg border-2 p-3 text-sm font-medium',
                    done.within ? 'border-status-good/50 bg-status-good/10 text-status-good' : 'border-status-critical/60 bg-status-critical/10 text-status-critical')}>
                    {done.within ? <Check size={18} aria-hidden /> : <AlertTriangle size={18} aria-hidden />}
                    {done.within ? t('haccp.reading.ok', { name: done.name }) : t('haccp.reading.out', { name: done.name })}
                </div>
            )}
            {isLoading ? <PageSkeleton variant="cards" rows={3} /> : !data ? <ErrorState error={error} onRetry={() => void refetch()} /> : !picked ? (
                <div className="space-y-2">
                    {points.length === 0 && <EmptyState icon={Thermometer} title={t('haccp.empty')} description={t('vx.reading.empty_hint')} className="rounded-lg border" />}
                    {points.map((p) => (
                        <button key={p.ccp.id} type="button" onClick={() => { setDone(null); setPicked(p); }}
                            className={cn('flex min-h-16 w-full items-center gap-3 rounded-lg border-2 bg-card p-4 text-left active:bg-muted',
                                p.state === 'deviation' ? 'border-status-critical/60' : p.due ? 'border-status-warning/70' : 'border-border')}>
                            <span className="min-w-0 flex-1">
                                <span className="block font-medium">{p.ccp.name}</span>
                                <span className="block text-sm text-muted-foreground">{t('haccp.limits')} {limitsText(p.ccp)} · {p.last_record ? fmtTime(p.last_record.at) : t('haccp.no_record')}</span>
                            </span>
                            {p.due && <StatusBadge tone="warning">{t('haccp.due')}</StatusBadge>}
                            {!p.ccp.tag_id && !p.due && <StatusBadge tone="neutral" dot={false}>{t('haccp.manual')}</StatusBadge>}
                            <ChevronRight className="size-5 shrink-0 text-muted-foreground" aria-hidden />
                        </button>
                    ))}
                </div>
            ) : (
                <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); if (v !== null) save.mutate(); }}>
                    <div className="rounded-lg border bg-card p-4">
                        <div className="text-lg font-semibold">{picked.ccp.name}</div>
                        <div className="text-sm text-muted-foreground">{t('vx.reading.acceptable')} <strong className="text-foreground">{limitsText(picked.ccp)}</strong></div>
                        {picked.ccp.location && <div className="text-xs text-muted-foreground">{picked.ccp.location}</div>}
                    </div>
                    <div className="grid gap-1">
                        <Label htmlFor="haccp-value" className="text-base">{t('vx.reading.value', { unit: picked.ccp.unit })}</Label>
                        <Input id="haccp-value" autoFocus inputMode="decimal" className={cn('h-20 text-center text-4xl font-semibold tabular-nums', out && 'border-2 border-status-critical')}
                            placeholder={picked.ccp.unit} value={value} onChange={(e) => setValue(e.target.value)} aria-invalid={out} />
                    </div>
                    {out && (
                        <p role="alert" className="flex items-start gap-2 rounded-lg border-2 border-status-critical/60 bg-status-critical/10 p-3 text-sm font-medium text-status-critical">
                            <AlertTriangle size={18} className="mt-0.5 shrink-0" aria-hidden /> {t('haccp.reading.will_deviate')}
                        </p>
                    )}
                    <div className="grid gap-1">
                        <Label htmlFor="haccp-note">{t('haccp.reading.note')}</Label>
                        <Input id="haccp-note" className="h-12" value={note} onChange={(e) => setNote(e.target.value)} />
                    </div>
                    <div className="grid grid-cols-2 gap-2">
                        <Button type="button" variant="outline" className="h-14 text-base" onClick={() => setPicked(null)}>{t('common.cancel')}</Button>
                        <Button type="submit" className="h-14 text-base" disabled={v === null || save.isPending || !online}>{t('haccp.reading.save')}</Button>
                    </div>
                </form>
            )}
        </div>
    );
};

export default HaccpReadingPage;
