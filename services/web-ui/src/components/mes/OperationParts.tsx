// Pieces the routing's views share: an operation's state as a badge, and
// its action buttons with the confirmation a completion asks for.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';

import { operationActions, type OperationAction, type OperationStatus } from '@/api/mesOperations';
import { Button } from '@/components/ui/button';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { StatusBadge } from '@/components/ui/status-badge';
import { BIG } from '@/components/mes/WorkPanel';
import { ReasonDialog, type ReasonAsk } from '@/components/mes/ReasonDialog';
import { MAIN_ACTION } from '@/lib/mesFormat';
import type { StatusTone } from '@/lib/status';
import { cn } from '@/lib/utils';

const TONES: Record<OperationStatus, StatusTone> = {
    pending: 'neutral',
    ready: 'info',
    running: 'good',
    paused: 'warning',
    completed: 'neutral',
};

export function OperationStatusBadge({ status }: { status: OperationStatus }) {
    const { t } = useTranslation();
    return <StatusBadge tone={TONES[status]}>{t(`mesRouting.status.${status}`)}</StatusBadge>;
}

/** The buttons of an operation's next actions. Completing asks first: the
 * next operations become ready (and the last one completes the order). */
export function OperationActions({ status, last, name, busy, size = 'sm', canReopen, onAction }: {
    status: OperationStatus;
    last: boolean;
    name: string;
    busy?: boolean;
    /** 'lg' at the machine, 'sm' in a table row. */
    size?: 'sm' | 'lg';
    /** Whether a completed one may be taken back: the managers'. */
    canReopen?: boolean;
    onAction: (a: OperationAction, reason?: string) => void;
}) {
    const { t } = useTranslation();
    const [confirming, setConfirming] = useState(false);
    const [ask, setAsk] = useState<ReasonAsk | null>(null);
    const press = (a: OperationAction) => {
        if (a === 'complete') setConfirming(true);
        else if (a === 'pause' && size === 'lg') setAsk({ title: t('prod.order.pause'), confirm: t('mesRouting.action.pause'), onConfirm: (r) => onAction('pause', r) });
        else onAction(a);
    };
    const lg = size === 'lg';
    return (
        <div className={cn('flex gap-2', lg ? 'gap-3 max-sm:grid max-sm:w-full max-sm:auto-cols-fr max-sm:grid-flow-col' : 'justify-end')}>
            {operationActions(status).map((a) => (
                <Button key={a} size={size} className={lg ? BIG : undefined} variant={lg && a === MAIN_ACTION[status as 'ready'] ? 'default' : 'outline'} disabled={busy}
                    onClick={() => press(a)}>
                    {t(`mesRouting.action.${a}`)}
                </Button>
            ))}
            {canReopen && status === 'completed' && <Button size={size} variant="outline" disabled={busy}
                onClick={() => setAsk({ title: t('prod.order.reopen_operation', { name }), description: t('prod.order.reopen_operation_hint'), confirm: t('mes.action.reopen'), onConfirm: (r) => onAction('reopen', r) })}>{t('mes.action.reopen')}</Button>}
            <ReasonDialog ask={ask} large={lg} onClose={() => setAsk(null)} />
            <ConfirmDialog open={confirming} title={t('mesRouting.complete_title', { name })}
                description={last ? t('mesRouting.complete_last') : t('mesRouting.complete_next')}
                confirmLabel={t('mesRouting.action.complete')} onConfirm={() => onAction('complete')} onCancel={() => setConfirming(false)} />
        </div>
    );
}
