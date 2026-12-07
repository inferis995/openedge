// Pieces the routing's views share: an operation's state as a badge, and
// its action buttons with the confirmation a completion asks for.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';

import { operationActions, type OperationAction, type OperationStatus } from '@/api/mesOperations';
import { Button } from '@/components/ui/button';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { StatusBadge } from '@/components/ui/status-badge';
import type { StatusTone } from '@/lib/status';

const TONES: Record<OperationStatus, StatusTone> = {
    pending: 'neutral',
    ready: 'info',
    running: 'good',
    paused: 'warning',
    completed: 'neutral',
};

export function OperationStatusBadge({ status }: { status: OperationStatus }) {
    const { t } = useTranslation();
    return <StatusBadge tone={TONES[status]} pulse={status === 'running'}>{t(`mesRouting.status.${status}`)}</StatusBadge>;
}

/** The buttons of an operation's next actions. Completing asks first: the
 * next operations become ready (and the last one completes the order). */
export function OperationActions({ status, last, name, busy, size = 'sm', onAction }: {
    status: OperationStatus;
    last: boolean;
    name: string;
    busy?: boolean;
    size?: 'sm' | 'lg';
    onAction: (a: OperationAction) => void;
}) {
    const { t } = useTranslation();
    const [confirming, setConfirming] = useState(false);
    const big = size === 'lg' ? 'h-14 min-w-32 text-lg' : '';
    return (
        <div className="flex flex-wrap gap-2">
            {operationActions(status).map((a) => (
                <Button key={a} size={size} className={big} variant={a === 'complete' || a === 'start' ? 'default' : 'outline'} disabled={busy}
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
