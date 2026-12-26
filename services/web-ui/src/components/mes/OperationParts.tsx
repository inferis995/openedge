// Pieces the routing's views share: an operation's state as a badge, and
// its action buttons with the confirmation a completion asks for.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';

import { operationActions, type OperationAction, type OperationStatus } from '@/api/mesOperations';
import { Button } from '@/components/ui/button';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { StatusBadge } from '@/components/ui/status-badge';
import { BIG } from '@/components/mes/WorkPanel';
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
export function OperationActions({ status, last, name, busy, size = 'sm', onAction }: {
    status: OperationStatus;
    last: boolean;
    name: string;
    busy?: boolean;
    /** 'lg' at the machine, 'sm' in a table row. */
    size?: 'sm' | 'lg';
    onAction: (a: OperationAction) => void;
}) {
    const { t } = useTranslation();
    const [confirming, setConfirming] = useState(false);
    const lg = size === 'lg';
    return (
        <div className={cn('flex gap-2', lg ? 'gap-3 max-sm:grid max-sm:w-full max-sm:auto-cols-fr max-sm:grid-flow-col' : 'justify-end')}>
            {operationActions(status).map((a) => (
                <Button key={a} size={size} className={lg ? BIG : undefined} variant={lg && a === MAIN_ACTION[status as 'ready'] ? 'default' : 'outline'} disabled={busy}
                    onClick={() => (a === 'complete' ? setConfirming(true) : onAction(a))}>
                    {t(`mesRouting.action.${a}`)}
                </Button>
            ))}
            <ConfirmDialog open={confirming} title={t('mesRouting.complete_title', { name })}
                description={last ? t('mesRouting.complete_last') : t('mesRouting.complete_next')}
                confirmLabel={t('mesRouting.action.complete')} onConfirm={() => onAction('complete')} onCancel={() => setConfirming(false)} />
        </div>
    );
}
