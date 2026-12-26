// The operation selected on the Gantt: what it is, where and when the plan
// puts it, how it stands in the MES, and what the planner can do with it.
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { X } from '@/components/icons';

import type { PlanView, SchedOp } from '@/api/scheduling';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { IconButton } from '@/components/ui/icon-button';
import { StatusBadge } from '@/components/ui/status-badge';
import { Progress } from '@/components/mes/common';
import { fmtDuration } from '@/lib/scheduling/gantt';
import { fmtNum } from '@/lib/mesFormat';
import type { StatusTone } from '@/lib/status';

const opTone: Record<string, StatusTone> = { pending: 'neutral', ready: 'info', running: 'good', paused: 'warning', completed: 'neutral' };

export function OpDetails({ view, op, canEdit, onPin, onReassign, onClose }: {
    view: PlanView;
    op: SchedOp;
    canEdit: boolean;
    onPin: (key: string, pinned: boolean) => void;
    /** Move the operation to another machine at the same start. */
    onReassign: (key: string, resource: number) => void;
    onClose: () => void;
}) {
    const { t, i18n } = useTranslation();
    const order = view.orders.find((o) => o.id === op.order_id);
    const machine = view.resources.find((r) => r.id === op.resource);
    const fmt = (iso?: string) => (iso ? new Date(iso).toLocaleString(i18n.language || 'it', { weekday: 'short', day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit' }) : '–');
    const lateH = order?.due_at && op.end ? (Date.parse(op.end) - Date.parse(order.due_at)) / 3_600_000 : null;
    const editable = canEdit && view.plan.status === 'draft' && !op.locked;
    const others = op.candidates.filter((c) => c !== op.resource);
    return (
        <aside className="divide-y rounded-lg border bg-card" aria-label={t('sched.details')}>
            <div className="space-y-2 p-4">
                <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                        <h2 className="truncate text-base font-semibold">{op.name}</h2>
                        <p className="truncate text-sm text-muted-foreground">
                            <Link to={`/production-orders/${op.order_id}`} className="font-medium text-primary hover:underline" title={t('sched.open_order')}>{order?.code}</Link>
                            {order?.item && `, ${order.item}`}
                        </p>
                    </div>
                    <IconButton size="sm" className="-mr-1 -mt-1" icon={X} label={t('common.close')} onClick={onClose} />
                </div>
                <div className="flex flex-wrap gap-1.5">
                    <StatusBadge tone={opTone[op.status] ?? 'neutral'}>{t(`sched.op_status.${op.status}`, t(`mes.status.${op.status}`))}</StatusBadge>
                    {op.late && <StatusBadge tone="critical">{t('sched.late')}</StatusBadge>}
                    {op.pinned && <StatusBadge tone="info">{t('sched.pinned')}</StatusBadge>}
                    {op.no_standard && <StatusBadge tone="warning">{t('sched.no_standard')}</StatusBadge>}
                </div>
                <div className="flex items-center gap-3 pt-1">
                    <Progress value={op.progress} label={t('sched.progress')} />
                    <span className="shrink-0 text-sm"><span className="font-medium">{fmtNum(op.good)}</span> <span className="text-muted-foreground">{t('vx.panel.of', { total: fmtNum(op.quantity) })} {order?.uom}</span></span>
                </div>
            </div>
            <DetailList className="px-4 py-1">
                <DetailItem label={t('sched.col_machine')}>{machine?.name ?? '–'}</DetailItem>
                {op.work_center && <DetailItem label={t('sched.res.work_center')}>{op.work_center}</DetailItem>}
                <DetailItem label={t('sched.start')}>{fmt(op.start)}</DetailItem>
                <DetailItem label={t('sched.end')}>{fmt(op.end)}</DetailItem>
                <DetailItem label={t('sched.due')}>{fmt(order?.due_at)}</DetailItem>
                {lateH !== null && lateH > 0 && <DetailItem label={t('sched.lateness')}><span className="text-status-critical">{fmtNum(lateH, 1)} h</span></DetailItem>}
                <DetailItem label={t('sched.setup')}>{fmtDuration(op.plan_setup_s)}</DetailItem>
                <DetailItem label={t('sched.run')}>{fmtDuration(op.plan_run_s)}</DetailItem>
                {op.transfer_s > 0 && <DetailItem label={t('sched.transfer')}>{fmtDuration(op.transfer_s)}</DetailItem>}
                <DetailItem label={t('sched.priority')}>{order?.priority ?? '–'}</DetailItem>
                {op.family && <DetailItem label={t('sched.family')}>{op.family}</DetailItem>}
            </DetailList>
            {editable && (
                <div className="space-y-3 p-4">
                    <Button variant="outline" size="sm" className="w-full" onClick={() => onPin(op.key, !op.pinned)}>{op.pinned ? t('sched.unpin') : t('sched.pin')}</Button>
                    {others.length > 0 && (
                        <div className="space-y-2">
                            <div className="text-sm text-muted-foreground">{t('sched.reassign')}</div>
                            <div className="flex flex-wrap gap-2">
                                {others.map((r) => (
                                    <Button key={r} size="sm" variant="outline" onClick={() => onReassign(op.key, r)}>
                                        {view.resources.find((x) => x.id === r)?.name ?? r}
                                    </Button>
                                ))}
                            </div>
                        </div>
                    )}
                </div>
            )}
        </aside>
    );
}
