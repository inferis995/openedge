import { useTranslation } from 'react-i18next';
import { PriorityLabel } from '@/components/ui/priority-mark';
import { StatusBadge } from '@/components/ui/status-badge';
import { severityPriority, type StatusTone } from '@/lib/status';
import type { AlarmState } from '@/api/alarmWorkflow';

/**
 * An alarm's severity, the same everywhere (alarms, dashboard, trend): the
 * priority mark and its word, in the user's language. `active={false}` for an
 * alarm that is over: the mark stays, its colour goes.
 */
export function SeverityBadge({ severity, active = true, className }: { severity?: string | null; active?: boolean; className?: string }) {
    const { t } = useTranslation();
    const s = (severity || '').toLowerCase();
    const label = t(`alarmsPage.severity_${s}`, { defaultValue: severity || '–' });
    const text = label.charAt(0).toUpperCase() + label.slice(1);
    return <PriorityLabel level={severityPriority(s)} active={active} className={className}>{text}</PriorityLabel>;
}

/** ISA-18.2 state, with the colours of ISA-101: what needs the operator is red. */
export function AlarmStateBadge({ state, className }: { state: AlarmState; className?: string }) {
    const { t } = useTranslation();
    const tone: StatusTone = state === 'UNACK' ? 'critical' : state === 'RTNUN' ? 'warning' : state === 'ACKED' ? 'info'
        : state === 'NORM' ? 'good' : 'neutral';
    return (
        <span title={t(`alarmwf.state_help.${state}`)}>
            <StatusBadge tone={tone} pulse={state === 'UNACK'} className={className}>{t(`alarmwf.state.${state}`)}</StatusBadge>
        </span>
    );
}

/**
 * An alarm event's status, where the workflow state is not known (history,
 * namespace): the same words and colours as the console for the same thing.
 */
export function AlarmStatusBadge({ status, className }: { status: string; className?: string }) {
    const { t } = useTranslation();
    if (status === 'ACTIVE') return <StatusBadge tone="critical" pulse className={className}>{t('alarmwf.state.UNACK')}</StatusBadge>;
    if (status === 'ACKNOWLEDGED') return <StatusBadge tone="info" className={className}>{t('alarmwf.state.ACKED')}</StatusBadge>;
    if (status === 'CLEARED') return <StatusBadge tone="good" className={className}>{t('alarmsPage.status_cleared')}</StatusBadge>;
    return <StatusBadge tone="neutral" className={className}>{status}</StatusBadge>;
}
