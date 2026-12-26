import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, CheckCircle2, ChevronLeft, ChevronRight, Thermometer } from '@/components/icons';

import { haccpApi, type PointStatus } from '@/api/compliance';
import { fmtLimits, fmtReading, fmtSpan, minutesSince } from '@/components/compliance/haccpText';
import { Alert } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { ConnectionBanner } from '@/components/verticals/kit';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { showApiError } from '@/lib/api-error-handler';
import { withinLimits } from '@/lib/haccp';
import { numberError, numberOrNull } from '@/lib/numbers';
import { fmtWhen } from '@/lib/mesFormat';
import { cn } from '@/lib/utils';

/**
 * Manual readings, made for a phone (the installed app): the points read by
 * hand (or due for a check), one big field each, the limit beside it, and
 * an immediate answer when the value is out of the limits.
 */
const HaccpReadingPage = () => {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const qc = useQueryClient();
    const online = useOnlineStatus();
    const { data, isLoading, error, refetch, dataUpdatedAt } = useQuery({ queryKey: ['haccp-status'], queryFn: haccpApi.status, refetchInterval: 30_000 });
    const [picked, setPicked] = useState<PointStatus | null>(null);
    const [value, setValue] = useState('');
    const [note, setNote] = useState('');
    const [done, setDone] = useState<{ name: string; within: boolean } | null>(null);
    const save = useMutation({
        mutationFn: () => haccpApi.reading(picked!.ccp.id, numberOrNull(value)!, note),
        onSuccess: (r) => {
            setDone({ name: picked!.ccp.name, within: r.record.within });
            leave();
            qc.invalidateQueries({ queryKey: ['haccp-status'] });
        },
        onError: (e) => showApiError(e, t('haccp.reading.failed')),
    });
    // What was typed belongs to the point it was typed for.
    const leave = () => { setPicked(null); setValue(''); setNote(''); };
    const points = (data?.points ?? []).filter((p) => p.ccp.enabled);
    const byHand = points.filter((p) => !p.ccp.tag_id);
    const groups = [
        { key: 'due', list: byHand.filter((p) => p.due) },
        { key: 'done', list: byHand.filter((p) => !p.due) },
        { key: 'probe', list: points.filter((p) => p.ccp.tag_id) },
    ].filter((g) => g.list.length > 0);
    const v = numberOrNull(value);
    // The minus comes first, from its own key.
    const unread = value === '-' ? undefined : numberError(t, value);
    const out = v !== null && picked !== null && !withinLimits(picked.ccp, v);
    const limits = (p: PointStatus) => `${fmtLimits(p.ccp, lang, t)} ${p.ccp.unit}`;

    if (picked) {
        return (
            <form className="max-w-xl space-y-5" onSubmit={(e) => { e.preventDefault(); if (v !== null) save.mutate(); }}>
                <div>
                    <Button type="button" variant="ghost" className="-ml-3 h-11 px-3 text-base" onClick={leave}><ChevronLeft size={20} /> {t('haccp.reading.all_points')}</Button>
                    <PageHeader title={picked.ccp.name} description={picked.ccp.location} />
                </div>
                <ConnectionBanner errors={error ? [error] : []} lastUpdate={dataUpdatedAt || undefined} />
                <div className="flex items-baseline justify-between gap-4 border-y py-3 text-lg"><span className="text-muted-foreground">{t('vx.reading.acceptable')}</span><strong className="text-2xl font-semibold">{limits(picked)}</strong></div>
                <div className="grid gap-2">
                    <Label htmlFor="haccp-value" className="text-base">{t('vx.reading.value')}</Label>
                    <div className="relative">
                        <Input id="haccp-value" autoFocus autoComplete="off" inputMode="decimal" className={cn('h-24 px-16 text-center text-5xl font-semibold max-sm:h-24 max-sm:text-5xl', out && 'border-2 border-signal-critical text-status-critical')}
                            value={value} onChange={(e) => setValue(e.target.value)} aria-invalid={out || !!unread} aria-describedby={out || unread ? 'haccp-out' : undefined} />
                        <span className="pointer-events-none absolute right-4 top-1/2 -translate-y-1/2 text-2xl text-muted-foreground">{picked.ccp.unit}</span>
                        {/* Some phones' number keys have no minus. */}
                        <Button type="button" variant="ghost" className="absolute left-2 top-1/2 h-12 w-12 -translate-y-1/2 p-0 text-lg sm:hidden" aria-label={t('haccp.reading.sign')} onClick={() => setValue(value.startsWith('-') ? value.slice(1) : `-${value}`)}>+/-</Button>
                    </div>
                </div>
                {(out || unread) && <Alert variant="destructive" id="haccp-out" className="text-base font-medium"><AlertTriangle /><p>{unread ?? t('haccp.reading.will_deviate')}</p></Alert>}
                <div className="grid gap-2">
                    <Label htmlFor="haccp-note" className="text-base">{t('haccp.note')} <span className="font-normal text-muted-foreground">({t('common.optional')})</span></Label>
                    <Input id="haccp-note" className="h-12 text-base" value={note} onChange={(e) => setNote(e.target.value)} />
                </div>
                <Button type="submit" className="h-16 w-full text-lg" disabled={v === null || save.isPending || !online}>{save.isPending ? t('haccp.reading.saving') : t('haccp.reading.save')}</Button>
            </form>
        );
    }

    return (
        <div className="max-w-xl space-y-5">
            <PageHeader title={t('haccp.reading.title')} description={t('vx.reading.help')} breadcrumbs={[{ label: t('haccp.title'), to: '/haccp' }, { label: t('haccp.reading.title') }]} />
            <ConnectionBanner errors={error ? [error] : []} lastUpdate={dataUpdatedAt || undefined} />
            {done && (done.within
                ? <Alert variant="success" className="text-base"><CheckCircle2 /><p className="font-medium">{t('haccp.reading.ok', { name: done.name })}</p></Alert>
                : <Alert variant="destructive" className="text-base"><AlertTriangle /><div><p className="font-medium">{t('haccp.reading.out', { name: done.name })}</p><Link className="inline-flex min-h-11 items-center font-medium text-primary hover:underline" to="/haccp">{t('haccp.reading.go_action')}</Link></div></Alert>
            )}
            {isLoading ? <PageSkeleton variant="table" rows={4} /> : !data ? <ErrorState error={error} onRetry={() => void refetch()} /> : points.length === 0 ? (
                <div className="rounded-lg border bg-card"><EmptyState icon={Thermometer} title={t('haccp.empty')} description={t('vx.reading.empty_hint')} /></div>
            ) : groups.map((g) => (
                <section key={g.key} className="space-y-2">
                    <h2 className="text-base font-semibold">{t(`haccp.reading.group.${g.key}`)}</h2>
                    <ul className="divide-y overflow-hidden rounded-lg border bg-card">
                        {g.list.map((p) => (
                            <li key={p.ccp.id}>
                                <button type="button" onClick={() => { setDone(null); setPicked(p); }} className="flex min-h-18 w-full items-center gap-3 px-4 py-3 text-left hover:bg-accent focus-visible:-outline-offset-2 active:bg-muted">
                                    <span className="min-w-0 flex-1">
                                        <span className="block text-lg font-medium leading-6">{p.ccp.name}</span>
                                        <span className="block text-sm text-muted-foreground">{t('haccp.limit')} {limits(p)}</span>
                                        {p.due
                                            ? <span className="block text-sm font-medium text-status-warning">{p.next_due ? t('haccp.late_by', { time: fmtSpan(minutesSince(p.next_due), lang) }) : t('haccp.never_checked')}</span>
                                            : p.last_record && <span className="block text-sm text-muted-foreground">{fmtWhen(p.last_record.at)}</span>}
                                    </span>
                                    {p.last_record && <span className={cn('shrink-0 text-xl font-semibold', p.state === 'deviation' && 'text-status-critical', p.state === 'out' && 'text-status-warning')}>{fmtReading(p.last_record.value, lang, p.ccp)} <span className="text-sm font-normal text-muted-foreground">{p.ccp.unit}</span></span>}
                                    <ChevronRight className="size-5 shrink-0 text-muted-foreground" aria-hidden />
                                </button>
                            </li>
                        ))}
                    </ul>
                </section>
            ))}
        </div>
    );
};

export default HaccpReadingPage;
