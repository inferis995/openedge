import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { systemApi, type NotificationChannelStatus } from '@/api/system';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { StatusBadge } from '@/components/ui/status-badge';
import { timeAgo } from '@/lib/relativeTime';

const NAMES: Record<string, string> = {
    email: 'Email', telegram: 'Telegram', slack: 'Slack', teams: 'Microsoft Teams', pagerduty: 'PagerDuty', push: 'Push',
};

const at = (iso?: string | null) => (iso ? Date.parse(iso) : null);

/** A channel is failing while its last error is newer than its last delivery
 *  and something is still waiting or was given up. */
const failing = (c: NotificationChannelStatus) =>
    (c.pending > 0 || c.failed_24h > 0) && !!c.last_error_at && (at(c.last_error_at) ?? 0) > (at(c.last_sent_at) ?? 0);

/** What became of the notifications: a channel that does not deliver has to
 *  be seen here, before an alarm nobody was told of. */
export default function NotificationDelivery() {
    const { t, i18n } = useTranslation();
    const { data, isError } = useQuery({
        queryKey: ['notification-status'], queryFn: systemApi.getNotificationStatus, refetchInterval: 15_000,
    });
    const shown = (data ?? []).filter((c) => c.enabled || c.pending > 0 || c.failed_24h > 0);
    if (!isError && shown.length === 0) return null;
    const badge = (c: NotificationChannelStatus) => (
        <StatusBadge tone={failing(c) ? 'critical' : c.pending > 0 ? 'warning' : c.enabled ? 'good' : 'neutral'}>
            {t(failing(c) ? 'notificationsSettings.delivery_failing' : c.pending > 0 ? 'notificationsSettings.delivery_waiting'
                : c.enabled ? 'notificationsSettings.delivery_ok' : 'notificationsSettings.delivery_off')}
        </StatusBadge>
    );
    return (
        <SettingsCard title={t('notificationsSettings.delivery')} description={t('notificationsSettings.delivery_desc')}>
            {isError && <p className="text-sm text-status-critical">{t('notificationsSettings.delivery_unknown')}</p>}
            {shown.length > 0 && (
                <ul className="divide-y">
                    {shown.map((c) => (
                        <li key={c.channel} className="space-y-1 py-3 text-sm first:pt-0 last:pb-0">
                            <div className="grid items-center gap-x-4 gap-y-1 sm:grid-cols-[9rem_9rem_minmax(0,1fr)_auto]">
                                <span className="flex items-center justify-between gap-3 font-medium sm:block">{NAMES[c.channel] ?? c.channel}
                                    <span className="sm:hidden">{badge(c)}</span></span>
                                <span className="max-sm:hidden">{badge(c)}</span>
                                <span className="text-muted-foreground">{t('notificationsSettings.delivery_counts', { sent: c.sent_24h, failed: c.failed_24h })}</span>
                                {c.last_sent_at && (
                                    <span className="text-muted-foreground sm:text-right">
                                        {t('notificationsSettings.delivery_last', { when: timeAgo(at(c.last_sent_at), i18n.language) })}
                                    </span>
                                )}
                            </div>
                            {c.pending > 0 && (
                                <p>{t('notificationsSettings.delivery_pending', { n: c.pending, when: timeAgo(at(c.oldest_pending_at), i18n.language) })}</p>
                            )}
                            {failing(c) && c.last_error && (
                                <p className="break-words text-status-critical">{timeAgo(at(c.last_error_at), i18n.language)}: {c.last_error}</p>
                            )}
                        </li>
                    ))}
                </ul>
            )}
        </SettingsCard>
    );
}
