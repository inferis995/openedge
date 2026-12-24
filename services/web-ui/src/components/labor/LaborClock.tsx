import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlarmClock, LogIn, LogOut, Timer } from '@/components/icons';
import { toast } from 'sonner';
import { clockToast } from './clockToast';
import { useNow } from './useNow';
import { laborApi, type ClockInput, type Entry, type ScanHit } from '@/api/labor';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { ScanInput } from '@/components/scan/ScanInput';
import { showApiError } from '@/lib/api-error-handler';
import { fmtHours, shiftEndsIn } from '@/lib/labor';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { cn } from '@/lib/utils';

/** The target picked by a scan, waiting for an activity. */
interface Target { hit: ScanHit; label: string }

function OpenEntry({ e, onStop, busy }: { e: Entry; onStop: () => void; busy: boolean }) {
    const { t } = useTranslation();
    const now = useNow();
    const left = shiftEndsIn(e, 30, now);
    const running = Math.max(e.elapsed_s, (now - new Date(e.start_at).getTime()) / 1000);
    return (
        <li className="flex flex-wrap items-center justify-between gap-3 rounded-lg border-2 border-status-good/50 bg-card p-3">
            <div className="min-w-0">
                <div className="font-semibold">{e.operation_name || e.order_code || e.work_order || e.activity_name}</div>
                <div className="text-sm text-muted-foreground">{e.activity_name}{e.order_code && e.operation_name ? ` · ${e.order_code}` : ''}{e.asset ? ` · ${e.asset}` : ''}</div>
                <div className="flex items-center gap-1 text-sm tabular-nums"><Timer className="size-4" aria-hidden />{fmtHours(running)} {t('lab.since', { time: new Date(e.start_at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) })}</div>
                {left !== null && <div className="flex items-center gap-1 text-sm font-medium text-status-warning"><AlarmClock className="size-4" aria-hidden />{t('lab.shift_ends_in', { count: left })}</div>}
            </div>
            <Button size="lg" variant="outline" className="h-14 gap-2 text-lg" disabled={busy} onClick={onStop}><LogOut className="size-5" aria-hidden />{t('lab.stop')}</Button>
        </li>
    );
}

/**
 * Clocking for oneself: what is running, a big stop per entry, and a scan
 * (or typed code) of the order, operation or work order to clock on, then
 * the activity. Indirect activities (cleaning, training…) need no scan.
 */
export default function LaborClock({ source = 'mobile' }: { source?: string }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const online = useOnlineStatus();
    const { selectedOrgId } = useNavigationStore();
    const me = useQuery({ queryKey: ['lab-me', selectedOrgId], queryFn: laborApi.me, enabled: !!selectedOrgId, refetchInterval: 30_000 });
    const acts = useQuery({ queryKey: ['lab-acts', selectedOrgId], queryFn: () => laborApi.activities(), enabled: !!selectedOrgId, staleTime: 5 * 60_000 });
    const [target, setTarget] = useState<Target | null>(null);
    const refresh = () => { qc.invalidateQueries({ queryKey: ['lab-me'] }); qc.invalidateQueries({ queryKey: ['lab-entries'] }); qc.invalidateQueries({ queryKey: ['lab-crew'] }); };
    const clock = useMutation({
        mutationFn: (c: ClockInput) => laborApi.clock({ source, ...c }),
        onSuccess: (r) => { clockToast(t, r); setTarget(null); refresh(); },
        onError: (e) => showApiError(e, t('lab.clock_failed')),
    });
    const scan = useMutation({
        mutationFn: laborApi.scan,
        onSuccess: (hit) => {
            if (hit.kind === 'activity') {
                const a = (acts.data ?? []).find((x) => x.id === hit.id);
                if (a && a.target === 'none') clock.mutate({ action: 'in', activity_id: a.id });
                else toast.info(t('lab.scan_target_first'));
                return;
            }
            if (hit.kind === 'operator') { toast.info(t('lab.badge_on_panel')); return; }
            setTarget({ hit, label: hit.label });
        },
        onError: (e) => showApiError(e, t('lab.scan_failed')),
    });
    if (me.isLoading) return <PageSkeleton variant="cards" rows={2} />;
    if (me.error && !me.data) return <ErrorState error={me.error} onRetry={() => void me.refetch()} />;
    const open = me.data?.open ?? [];
    const busy = !online || clock.isPending;
    const activities = acts.data ?? [];
    const forTarget = (h: ScanHit) => activities.filter((a) => (h.kind === 'work_order' ? a.target === 'work_order' : a.target === 'operation' || a.target === 'order'));
    const inOn = (activityId: number, h?: ScanHit) => clock.mutate({
        action: 'in', activity_id: activityId,
        operation_id: h?.kind === 'operation' ? h.id : undefined,
        order_id: h?.kind === 'order' ? h.id : undefined,
        work_order_id: h?.kind === 'work_order' ? h.id : undefined,
        asset_id: h?.kind === 'machine' ? h.id : undefined,
    });
    return (
        <div className="space-y-4">
            <div className="flex flex-wrap items-baseline justify-between gap-2">
                <div className="text-sm text-muted-foreground">{me.data?.operator ? t('lab.you_are', { name: me.data.operator.name }) : t('lab.first_clock')}</div>
                <div className="text-sm">{t('lab.today')} <b className="tabular-nums">{fmtHours(me.data?.today_s ?? 0)}</b></div>
            </div>
            {open.length === 0 ? (
                <EmptyState icon={Timer} title={t('lab.not_clocked')} description={t('lab.not_clocked_hint')} className="rounded-lg border py-6" />
            ) : (
                <ul className="space-y-2" aria-label={t('lab.running')}>
                    {open.map((e) => <OpenEntry key={e.id} e={e} busy={busy} onStop={() => clock.mutate({ action: 'out', entry_id: e.id })} />)}
                </ul>
            )}
            {open.length > 1 && <Button variant="outline" className="h-12 w-full" disabled={busy} onClick={() => clock.mutate({ action: 'out' })}>{t('lab.stop_all')}</Button>}
            <section className="space-y-2 rounded-lg border p-3" aria-labelledby="lab-start">
                <h2 id="lab-start" className="flex items-center gap-2 font-semibold"><LogIn className="size-5" aria-hidden />{t('lab.start_title')}</h2>
                <ScanInput onCode={(c) => scan.mutate(c)} disabled={busy} placeholder={t('lab.scan_placeholder')} autoFocus={false} />
                {target && (
                    <div className="space-y-2 rounded-md bg-muted/40 p-2">
                        <div className="text-sm">{t(`lab.kind.${target.hit.kind}`)}: <b>{target.label}</b></div>
                        <div className="grid gap-2 sm:grid-cols-2">
                            {forTarget(target.hit).map((a) => (
                                <Button key={a.id} size="lg" className="h-14 text-base" disabled={busy} onClick={() => inOn(a.id, target.hit)}>{a.name}</Button>
                            ))}
                        </div>
                        <Button variant="ghost" size="sm" onClick={() => setTarget(null)}>{t('common.cancel')}</Button>
                    </div>
                )}
                <div className="text-sm text-muted-foreground">{t('lab.or_indirect')}</div>
                <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
                    {activities.filter((a) => a.target === 'none').map((a) => (
                        <Button key={a.id} variant="outline" className={cn('h-14 text-base')} disabled={busy} onClick={() => inOn(a.id)}>{a.name}</Button>
                    ))}
                </div>
            </section>
        </div>
    );
}
