import { useTranslation } from 'react-i18next';
import { PriorityLabel } from '@/components/ui/priority-mark';
import { StatusBadge } from '@/components/ui/status-badge';
import { severityPriority } from '@/lib/status';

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

/** An alarm event's state: active (needs someone), acknowledged, cleared. */
export function AlarmStatusBadge({ status, className }: { status: string; className?: string }) {
    const { t } = useTranslation();
    if (status === 'ACTIVE') return <StatusBadge tone="critical" pulse className={className}>{t('alarmsPage.status_active')}</StatusBadge>;
    if (status === 'ACKNOWLEDGED') return <StatusBadge tone="warning" className={className}>{t('alarmsPage.status_acknowledged')}</StatusBadge>;
    if (status === 'CLEARED') return <StatusBadge tone="good" className={className}>{t('alarmsPage.status_cleared')}</StatusBadge>;
    return <StatusBadge tone="neutral" className={className}>{status}</StatusBadge>;
}
