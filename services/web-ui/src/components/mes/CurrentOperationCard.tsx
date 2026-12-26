// The operator panel's view of a routing at the machine: the operation
// active on it (its order, its pieces) with big start, pause, resume and
// complete buttons, or the operations ready to start on it.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { mesOperationsApi, type OperationAction, type OperationStatus } from '@/api/mesOperations';
import { showApiError } from '@/lib/api-error-handler';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { useQuantityEntry } from '@/hooks/useQuantityEntry';
import { fmtNum } from '@/lib/mesFormat';
import type { EntryDetails } from '@/lib/quantityEntry';
import type { StatusTone } from '@/lib/status';
import { Unanswered } from '@/components/mes/common';
import { OperationActions } from '@/components/mes/OperationParts';
import { StartList } from '@/components/mes/StartList';
import { CountButtons, PanelFigure, PieceCount, WorkPanel } from '@/components/mes/WorkPanel';

const TONES: Record<OperationStatus, StatusTone> = { pending: 'neutral', ready: 'info', running: 'good', paused: 'warning', completed: 'neutral' };

export function CurrentOperationCard({ asset }: { asset: number }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data } = useQuery({
        queryKey: ['mes-panel', 'operation', asset],
        queryFn: () => mesOperationsApi.onMachine(asset),
        refetchInterval: 3_000,
    });
    const act = useMutation({
        mutationFn: ({ order, op, a, reason }: { order: number; op: number; a: OperationAction; reason?: string }) => mesOperationsApi.action(order, op, a, reason),
        onSuccess: () => qc.invalidateQueries({ queryKey: ['mes-panel'] }),
        onError: (e) => showApiError(e, t('mesRouting.action_failed')),
    });
    const pieces = useQuantityEntry(data?.operation?.order_id, () => void qc.invalidateQueries({ queryKey: ['mes-panel'] }));
    // Offline, nothing can be sent: the buttons wait, like the order's.
    const online = useOnlineStatus();
    const busy = !online || act.isPending || pieces.busy;
    const op = data?.operation;
    const ready = data?.ready ?? [];
    if (!op && ready.length === 0) return null;
    if (!op) {
        return (
            <StartList id="panel-ready" title={t('mesRouting.panel.ready', { count: ready.length })} start={t('mesRouting.action.start')} disabled={busy}
                items={ready.map((r) => ({
                    id: r.id, name: r.name, detail: `${r.order_code}, ${t('mesRouting.seq').toLowerCase()} ${r.external_ref || r.seq}`, quantity: fmtNum(r.quantity),
                    onStart: () => act.mutate({ order: r.order_id, op: r.id, a: 'start' }),
                }))} />
        );
    }
    const count = (good: number, scrap: number, details?: EntryDetails) => pieces.enter(good, scrap, t('mes.panel.title'), op.id, details);
    return (
        <WorkPanel id="panel-operation" tone={TONES[op.status]} state={t(`mesRouting.status.${op.status}`)}
            title={op.name} subtitle={[op.order_code, `${t('mesRouting.seq').toLowerCase()} ${op.external_ref || op.seq}`, op.work_center].filter(Boolean).join(', ')}
            actions={<OperationActions status={op.status} last={op.last} name={op.name} busy={busy} size="lg"
                onAction={(a, reason) => act.mutate({ order: op.order_id, op: op.id, a, reason })} />}>
            <PieceCount good={op.good_qty} quantity={op.quantity} progress={op.progress}>
                <PanelFigure label={t('mesRouting.scrap')} value={fmtNum(op.scrap_qty)} />
            </PieceCount>
            {(op.status === 'running' || pieces.waiting) && (
                <div className="space-y-3 px-4 py-4 sm:px-5">
                    <Unanswered entry={pieces.waiting} />
                    {op.status === 'running' && <CountButtons good={[1]} scrap={[1]} disabled={busy} title={`${op.order_code}, ${op.name}`} onCount={count} />}
                </div>
            )}
        </WorkPanel>
    );
}
