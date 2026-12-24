import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlarmClock, LogIn, LogOut, Users } from '@/components/icons';
import { laborApi } from '@/api/labor';
import { mesOperationsApi } from '@/api/mesOperations';
import { mesApi } from '@/api/mes';
import { Button } from '@/components/ui/button';
import { ScanInput } from '@/components/scan/ScanInput';
import { showApiError } from '@/lib/api-error-handler';
import { fmtHours, shiftEndsIn } from '@/lib/labor';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { clockToast } from './clockToast';
import { useNow } from './useNow';

/**
 * The operator panel's labor card, at the machine: who is clocked on it
 * now, a big button to clock oneself on the machine's operation (or order)
 * and off again, and a badge reader for a shared tablet — a badge clocks
 * its operator in on the operation, or out when already on it.
 */
export default function LaborPanelCard({ asset }: { asset: number }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const online = useOnlineStatus();
    const now = useNow();
    const crew = useQuery({ queryKey: ['lab-crew', asset], queryFn: () => laborApi.crew(asset), refetchInterval: 15_000 });
    const me = useQuery({ queryKey: ['lab-me'], queryFn: laborApi.me, refetchInterval: 30_000 });
    const ops = useQuery({ queryKey: ['mes-panel', 'ops', asset], queryFn: () => mesOperationsApi.onMachine(asset), refetchInterval: 15_000 });
    const order = useQuery({ queryKey: ['mes-panel', 'order', asset], queryFn: () => mesApi.current(asset), refetchInterval: 15_000 });
    const refresh = () => { qc.invalidateQueries({ queryKey: ['lab-crew', asset] }); qc.invalidateQueries({ queryKey: ['lab-me'] }); };
    const clock = useMutation({
        mutationFn: laborApi.clock,
        onSuccess: (r) => { clockToast(t, r); refresh(); },
        onError: (e) => showApiError(e, t('lab.clock_failed')),
    });
    const op = ops.data?.operation ?? null;
    const orderId = order.data?.order.id;
    const target = op ? { operation_id: op.id } : orderId ? { order_id: orderId } : null;
    const label = op ? `${op.order_code ?? ''} · ${op.seq} ${op.name}` : order.data ? order.data.order.code : '';
    const list = crew.data ?? [];
    const mine = list.find((c) => c.mine);
    const busy = !online || clock.isPending;
    const badge = (code: string) => {
        const b = code.replace(/^OE:B:/i, '');
        clock.mutate({ action: 'in', badge: b, source: 'badge', ...(target ?? { asset_id: asset, activity: 'waiting' }) }, {
            onError: () => undefined,
        });
    };
    // A badge already on the machine clocks out.
    const badgeToggle = async (code: string) => {
        try {
            const hit = await laborApi.scan(code);
            if (hit.kind !== 'operator') { badge(code); return; }
            const on = list.find((c) => c.operator_id === hit.id);
            if (on) clock.mutate({ action: 'out', badge: code.replace(/^OE:B:/i, ''), entry_id: on.entry_id, source: 'badge' });
            else badge(code);
        } catch (e) {
            showApiError(e, t('lab.scan_failed'));
        }
    };
    const warn = me.data?.open.map((e) => shiftEndsIn(e, 15, now)).find((m) => m !== null && m !== undefined);
    return (
        <section className="space-y-3 rounded-lg border-2 bg-card p-4" aria-labelledby="panel-labor">
            <div className="flex flex-wrap items-start justify-between gap-3">
                <div>
                    <h2 id="panel-labor" className="flex items-center gap-2 text-lg font-semibold"><Users className="size-5" aria-hidden />{t('lab.panel.title', { count: list.length })}</h2>
                    <p className="text-sm text-muted-foreground">{target ? t('lab.panel.on', { what: label }) : t('lab.panel.nothing_running')}</p>
                </div>
                {mine ? (
                    <Button size="lg" variant="outline" className="h-14 gap-2 text-lg" disabled={busy} onClick={() => clock.mutate({ action: 'out', entry_id: mine.entry_id, source: 'panel' })}>
                        <LogOut className="size-5" aria-hidden />{t('lab.panel.clock_me_out')}</Button>
                ) : (
                    <Button size="lg" className="h-14 gap-2 text-lg" disabled={busy || !target} onClick={() => target && clock.mutate({ action: 'in', source: 'panel', ...target })}>
                        <LogIn className="size-5" aria-hidden />{t('lab.panel.clock_me_in')}</Button>
                )}
            </div>
            {warn !== undefined && warn !== null && (
                <p className="flex items-center gap-2 rounded-md bg-status-warning/10 p-2 text-sm font-medium text-status-warning" role="status">
                    <AlarmClock className="size-4" aria-hidden />{t('lab.shift_ends_in', { count: warn })}</p>
            )}
            {list.length > 0 && (
                <ul className="flex flex-wrap gap-2">
                    {list.map((c) => (
                        <li key={c.entry_id} className={`rounded-full border px-3 py-1 text-sm ${c.mine ? 'border-primary bg-primary/10' : ''}`}>
                            {c.operator} <span className="text-muted-foreground">· {c.activity} · {fmtHours((now - new Date(c.since).getTime()) / 1000)}</span>
                        </li>
                    ))}
                </ul>
            )}
            {me.data?.allow_kiosk !== false && (
                <div className="space-y-1">
                    <p className="text-sm text-muted-foreground">{t('lab.panel.badge_hint')}</p>
                    <ScanInput onCode={(c) => void badgeToggle(c)} disabled={busy} placeholder={t('lab.panel.badge_placeholder')} autoFocus={false} />
                </div>
            )}
        </section>
    );
}
