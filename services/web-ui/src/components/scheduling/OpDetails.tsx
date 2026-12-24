// The operation selected on the Gantt: what it is, where and when the plan
// puts it, how it stands in the MES, and what the planner can do with it.
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { ExternalLink, Lock, Pin, PinOff, X } from '@/components/icons';

import type { PlanView, SchedOp } from '@/api/scheduling';
import { Button } from '@/components/ui/button';
import { StatusBadge } from '@/components/ui/status-badge';
import { Progress } from '@/components/mes/common';
import { fmtDuration } from '@/lib/scheduling/gantt';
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
    const fmt = (iso?: string) => (iso ? new Date(iso).toLocaleString(i18n.language || 'it', { weekday: 'short', day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit' }) : '—');
    const lateH = order?.due_at && op.end ? (Date.parse(op.end) - Date.parse(order.due_at)) / 3_600_000 : null;
    const editable = canEdit && view.plan.status === 'draft' && !op.locked;
    const others = op.candidates.filter((c) => c !== op.resource);
    const row = (label: string, value: ReactNode) => (
        <div className="flex justify-between gap-3 py-1 text-sm"><span className="text-muted-foreground">{label}</span><span className="text-right font-medium">{value}</span></div>
    );
    return (
        <aside className="space-y-3 rounded-md border bg-card p-4" aria-label={t('sched.details')}>
            <div className="flex items-start justify-between gap-2">
                <div className="min-w-0">
                    <div className="truncate text-base font-semibold">{order?.code} · {op.name}</div>
                    <div className="truncate text-xs text-muted-foreground">{order?.item}{op.work_center ? ` · ${op.work_center}` : ''} · {op.key}</div>
                </div>
                <Button variant="ghost" size="icon" className="size-8 shrink-0" onClick={onClose} aria-label={t('common.close')}><X className="size-4" /></Button>
            </div>
            <div className="flex flex-wrap gap-1.5">
                <StatusBadge tone={opTone[op.status] ?? 'neutral'} pulse={op.status === 'running'}>{t(`sched.op_status.${op.status}`, op.status)}</StatusBadge>
                {op.pinned && <StatusBadge tone="info"><Pin className="size-3" /> {t('sched.pinned')}</StatusBadge>}
                {op.locked && <StatusBadge tone="good"><Lock className="size-3" /> {t('sched.legend.running')}</StatusBadge>}
                {op.late && <StatusBadge tone="critical">{t('sched.late')}</StatusBadge>}
                {op.no_standard && <StatusBadge tone="warning">{t('sched.no_standard')}</StatusBadge>}
            </div>
            <div className="divide-y">
                {row(t('sched.col_machine'), machine?.name ?? '—')}
                {row(t('sched.start'), fmt(op.start))}
                {row(t('sched.end'), fmt(op.end))}
                {row(t('sched.setup'), fmtDuration(op.plan_setup_s))}
                {row(t('sched.run'), fmtDuration(op.plan_run_s))}
                {op.transfer_s > 0 && row(t('sched.transfer'), fmtDuration(op.transfer_s))}
                {row(t('sched.due'), fmt(order?.due_at))}
                {lateH !== null && row(t('sched.lateness'), <span className={lateH > 0 ? 'text-status-critical' : 'text-status-good'}>{lateH > 0 ? '+' : ''}{lateH.toFixed(1)} h</span>)}
                {row(t('sched.priority'), order?.priority ?? '—')}
                {op.family && row(t('sched.family'), op.family)}
            </div>
            <div className="space-y-1">
                <div className="flex justify-between text-xs text-muted-foreground"><span>{t('sched.progress')}</span><span>{op.good} / {op.quantity} {order?.uom}</span></div>
                <Progress value={op.progress} />
            </div>
            {editable && (
                <div className="space-y-2 border-t pt-3">
                    <Button variant="outline" size="sm" className="w-full gap-2" onClick={() => onPin(op.key, !op.pinned)}>
                        {op.pinned ? <PinOff className="size-4" /> : <Pin className="size-4" />} {op.pinned ? t('sched.unpin') : t('sched.pin')}
                    </Button>
                    {others.length > 0 && (
                        <div className="space-y-1">
                            <div className="text-xs text-muted-foreground">{t('sched.reassign')}</div>
                            <div className="flex flex-wrap gap-1.5">
                                {others.map((r) => (
                                    <Button key={r} size="sm" variant="secondary" onClick={() => onReassign(op.key, r)}>
                                        {view.resources.find((x) => x.id === r)?.name ?? r}
                                    </Button>
                                ))}
                            </div>
                        </div>
                    )}
                </div>
            )}
            <Button asChild variant="link" size="sm" className="h-auto px-0">
                <Link to={`/production-orders/${op.order_id}`}><ExternalLink className="mr-1 size-4" />{t('sched.open_order')}</Link>
            </Button>
        </aside>
    );
}
