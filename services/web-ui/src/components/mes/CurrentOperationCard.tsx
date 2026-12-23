// The operator panel's view of a routing at the machine: the operation
// active on it (its order, its pieces) with big start, pause, resume and
// complete buttons, or the operations ready to start on it.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { mesOperationsApi, type OperationAction } from '@/api/mesOperations';
import { showApiError } from '@/lib/api-error-handler';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { fmtNum } from '@/lib/mesFormat';
import { quantityEntry, untilAnswered, type QuantityEntry } from '@/lib/quantityEntry';
import { Button } from '@/components/ui/button';
import { Progress, Unanswered } from '@/components/mes/common';
import { OperationActions, OperationStatusBadge } from '@/components/mes/OperationParts';

export function CurrentOperationCard({ asset }: { asset: number }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data } = useQuery({
        queryKey: ['mes-panel', 'operation', asset],
        queryFn: () => mesOperationsApi.onMachine(asset),
        refetchInterval: 3_000,
    });
    const act = useMutation({
        mutationFn: ({ order, op, a }: { order: number; op: number; a: OperationAction }) => mesOperationsApi.action(order, op, a),
        onSuccess: () => qc.invalidateQueries({ queryKey: ['mes-panel'] }),
        onError: (e) => showApiError(e, t('mesRouting.action_failed')),
    });
    const qty = useMutation({
        ...untilAnswered,
        mutationFn: ({ order, op, entry }: { order: number; op: number; entry: QuantityEntry }) => mesOperationsApi.quantity(order, op, entry),
        onSuccess: () => qc.invalidateQueries({ queryKey: ['mes-panel'] }),
        onError: (e) => showApiError(e, t('mes.orders.quantity_failed')),
    });
    // Offline, nothing can be sent: the buttons wait, like the order's.
    const online = useOnlineStatus();
    const busy = !online || act.isPending || qty.isPending;
    const op = data?.operation;
    const ready = data?.ready ?? [];
    if (!op && ready.length === 0) return null;
    if (!op) {
        return (
            <section className="space-y-3 rounded-xl border bg-card p-4">
                <h2 className="text-lg font-semibold">{t('mesRouting.panel.ready', { count: ready.length })}</h2>
                <div className="grid gap-3 sm:grid-cols-2">
                    {ready.map((r) => (
                        <Button key={r.id} variant="outline" className="h-auto justify-between gap-3 py-4 text-left text-base" disabled={busy}
                            onClick={() => act.mutate({ order: r.order_id, op: r.id, a: 'start' })}>
                            <span>
                                <span className="block font-semibold">{r.order_code} · {r.name}</span>
                                <span className="text-sm text-muted-foreground">{t('mesRouting.seq')} {r.external_ref || r.seq} · {fmtNum(r.quantity)}</span>
                            </span>
                            <span className="text-primary">{t('mesRouting.action.start')}</span>
                        </Button>
                    ))}
                </div>
            </section>
        );
    }
    const count = (good: number, scrap: number) => qty.mutate({ order: op.order_id, op: op.id, entry: quantityEntry(good, scrap, t('mes.panel.title')) });
    return (
        <section className="space-y-4 rounded-xl border-2 border-status-good/60 bg-card p-4">
            <div className="flex flex-wrap items-center justify-between gap-3">
                <div>
                    <div className="text-sm text-muted-foreground">{t('mesRouting.panel.current')}</div>
                    <div className="flex flex-wrap items-center gap-3 text-2xl font-bold">
                        {op.order_code} · {op.name} <OperationStatusBadge status={op.status} />
                    </div>
                    <div className="text-muted-foreground">{t('mesRouting.seq')} {op.external_ref || op.seq}{op.work_center && ` · ${op.work_center}`}</div>
                </div>
                <OperationActions status={op.status} last={op.last} name={op.name} busy={busy} size="lg"
                    onAction={(a) => act.mutate({ order: op.order_id, op: op.id, a })} />
            </div>
            <Unanswered entry={qty} />
            <Progress value={op.progress} />
            <div className="flex flex-wrap items-center gap-2">
                <span className="text-lg tabular-nums">{fmtNum(op.good_qty)} / {fmtNum(op.quantity)} · {t('mesRouting.scrap')} {fmtNum(op.scrap_qty)}</span>
                {op.status === 'running' && (
                    <>
                        <Button size="lg" variant="outline" className="h-12 text-base" disabled={busy}
                            onClick={() => count(1, 0)}>+1 {t('mesRouting.good').toLowerCase()}</Button>
                        <Button size="lg" variant="outline" className="h-12 border-status-warning/60 text-base text-status-warning" disabled={busy}
                            onClick={() => count(0, 1)}>+1 {t('mesRouting.scrap').toLowerCase()}</Button>
                    </>
                )}
            </div>
        </section>
    );
}
