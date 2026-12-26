import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { clockToast, scanFailed } from './clockToast';
import { useNow } from './useNow';
import { laborApi, type ClockInput, type Entry, type ScanHit } from '@/api/labor';
import { Button } from '@/components/ui/button';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { ScanInput } from '@/components/scan/ScanInput';
import { showApiError } from '@/lib/api-error-handler';
import { fmtHours, shiftEndsIn } from '@/lib/labor';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { cn } from '@/lib/utils';

/** The target picked by a scan, waiting for an activity. */
interface Target { hit: ScanHit; label: string }

/** A button for a hand in a glove: 56px, and a long name goes on two lines. */
const BIG = 'h-auto min-h-14 whitespace-normal py-2 text-base leading-tight';

function OpenEntry({ e, onStop, busy }: { e: Entry; onStop: () => void; busy: boolean }) {
    const { t } = useTranslation();
    const now = useNow();
    const left = shiftEndsIn(e, 30, now);
    const running = Math.max(e.elapsed_s, (now - new Date(e.start_at).getTime()) / 1000);
    const name = e.operation_name || e.order_code || e.work_order || e.activity_name;
    const where = [e.activity_name, e.order_code, e.asset].filter((x) => x && x !== name).join(', ');
    return (
        <li className="flex flex-wrap items-center gap-x-6 gap-y-3 p-4">
            <div className="min-w-0 flex-1 basis-56">
                <p className="text-lg font-semibold leading-snug">{name}</p>
                {where && <p className="text-muted-foreground">{where}</p>}
                <p className="mt-1"><span className="text-2xl font-semibold">{fmtHours(running)}</span> <span className="text-muted-foreground">{t('lab.since', { time: new Date(e.start_at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) })}</span></p>
                {left !== null && <StatusBadge tone="warning" className="mt-2 whitespace-normal">{t('lab.shift_ends_in', { count: left })}</StatusBadge>}
            </div>
            <Button className={cn(BIG, 'min-w-32 text-lg max-sm:w-full')} disabled={busy} onClick={onStop}>{t('lab.stop')}</Button>
        </li>
    );
}

/**
 * Clocking for oneself: what is running, a big stop per entry, and a scan
 * (or typed code) of the order, operation or work order to clock on, then
 * the activity. Indirect activities (cleaning, training…) need no scan.
 */
export default function LaborClock({ source = 'mobile', wide }: {
    source?: string;
    /** On a desktop: what is running beside what can be started. */
    wide?: boolean;
}) {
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
        onError: (e) => scanFailed(t, e),
    });
    if (me.isLoading) return <PageSkeleton variant="form" rows={3} />;
    if (me.error && !me.data) return <ErrorState error={me.error} onRetry={() => void me.refetch()} />;
    const open = me.data?.open ?? [];
    const busy = !online || clock.isPending;
    const activities = acts.data ?? [];
    const indirect = activities.filter((a) => a.target === 'none');
    const forTarget = (h: ScanHit) => activities.filter((a) => (h.kind === 'work_order' ? a.target === 'work_order' : a.target === 'operation' || a.target === 'order'));
    const inOn = (activityId: number, h?: ScanHit) => clock.mutate({
        action: 'in', activity_id: activityId,
        operation_id: h?.kind === 'operation' ? h.id : undefined,
        order_id: h?.kind === 'order' ? h.id : undefined,
        work_order_id: h?.kind === 'work_order' ? h.id : undefined,
        asset_id: h?.kind === 'machine' ? h.id : undefined,
    });
    return (
        <div className={cn('space-y-4', wide && 'lg:grid lg:grid-cols-2 lg:items-start lg:gap-6 lg:space-y-0')}>
            <section className="divide-y rounded-lg border bg-card" aria-labelledby="lab-now">
                <div className="flex items-end justify-between gap-4 p-4">
                    <div className="min-w-0">
                        <h2 id="lab-now" className="text-lg font-semibold leading-snug">{open.length > 0 ? t('lab.running') : t('lab.not_clocked')}</h2>
                        <p className="text-sm text-muted-foreground">{me.data?.operator ? t('lab.you_are', { name: me.data.operator.name }) : t('lab.first_clock')}</p>
                    </div>
                    <p className="shrink-0 text-right"><span className="block text-sm text-muted-foreground">{t('lab.today')}</span><span className="text-3xl font-semibold leading-none">{fmtHours(me.data?.today_s ?? 0)}</span></p>
                </div>
                {open.length > 0 && (
                    <ul className="divide-y" aria-label={t('lab.running')}>
                        {open.map((e) => <OpenEntry key={e.id} e={e} busy={busy} onStop={() => clock.mutate({ action: 'out', entry_id: e.id })} />)}
                    </ul>
                )}
                {open.length > 1 && <div className="p-4"><Button variant="outline" className={cn(BIG, 'w-full')} disabled={busy} onClick={() => clock.mutate({ action: 'out' })}>{t('lab.stop_all')}</Button></div>}
            </section>
            <section className="space-y-4 rounded-lg border bg-card p-4" aria-labelledby="lab-start">
                <div>
                    <h2 id="lab-start" className="text-lg font-semibold leading-snug">{t('lab.start_title')}</h2>
                    <p className="text-sm text-muted-foreground">{t('lab.start_help')}</p>
                </div>
                <ScanInput onCode={(c) => scan.mutate(c)} disabled={busy} placeholder={t('lab.scan_placeholder')} autoFocus={false} />
                {target ? (
                    <div className="space-y-3 border-t pt-4">
                        <p><span className="text-muted-foreground">{t(`lab.kind.${target.hit.kind}`)}</span> <span className="text-lg font-semibold">{target.label}</span></p>
                        <div className="grid gap-2 sm:grid-cols-2">
                            {forTarget(target.hit).map((a) => (
                                <Button key={a.id} variant="outline" className={BIG} disabled={busy} onClick={() => inOn(a.id, target.hit)}>{a.name}</Button>
                            ))}
                        </div>
                        <Button variant="ghost" className={cn(BIG, 'w-full')} onClick={() => setTarget(null)}>{t('common.cancel')}</Button>
                    </div>
                ) : indirect.length > 0 && (
                    <div className="space-y-2 border-t pt-4">
                        <h3 className="text-sm font-medium">{t('lab.or_indirect')}</h3>
                        <div className="grid grid-cols-2 gap-2 xl:grid-cols-3">
                            {indirect.map((a) => <Button key={a.id} variant="outline" className={BIG} disabled={busy} onClick={() => inOn(a.id)}>{a.name}</Button>)}
                        </div>
                    </div>
                )}
            </section>
        </div>
    );
}
