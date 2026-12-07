import { useTranslation } from 'react-i18next';
import { StatusBadge } from '@/components/ui/status-badge';
import { severityTone } from '@/lib/status';
import { cn } from '@/lib/utils';

/**
 * An alarm's severity, the same everywhere (alarms, dashboard, trend):
 * ISA-101 priorities — critical solid red, high red, medium amber, low blue,
 * info grey — in the status tokens (--status-*). One word, capitalised, in the user's language.
 */
export function SeverityBadge({ severity, className }: { severity?: string | null; className?: string }) {
    const { t } = useTranslation();
    const s = (severity || '').toLowerCase();
    const label = t(`alarmsPage.severity_${s}`, { defaultValue: severity || '—' });
    const text = label.charAt(0).toUpperCase() + label.slice(1);
    if (s === 'critical') {
        // The one solid badge: a critical alarm reads from across the room.
        return <span className={cn('inline-flex items-center whitespace-nowrap rounded-full border border-transparent bg-status-critical px-2 py-0.5 text-xs font-semibold text-white', className)}>{text}</span>;
    }
    return <StatusBadge tone={severityTone(s)} dot={false} className={className}>{text}</StatusBadge>;
}

/** An alarm event's state: active (needs someone), acknowledged, cleared. */
export function AlarmStatusBadge({ status, className }: { status: string; className?: string }) {
    const { t } = useTranslation();
    if (status === 'ACTIVE') return <StatusBadge tone="critical" pulse className={className}>{t('alarmsPage.status_active')}</StatusBadge>;
    if (status === 'ACKNOWLEDGED') return <StatusBadge tone="warning" className={className}>{t('alarmsPage.status_acknowledged')}</StatusBadge>;
    if (status === 'CLEARED') return <StatusBadge tone="good" className={className}>{t('alarmsPage.status_cleared')}</StatusBadge>;
    return <StatusBadge tone="neutral" className={className}>{status}</StatusBadge>;
}
