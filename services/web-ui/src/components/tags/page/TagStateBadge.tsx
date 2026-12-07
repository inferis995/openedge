import { useTranslation } from 'react-i18next';
import { StatusBadge } from '@/components/ui/status-badge';
import type { TagState } from './tagRows';

/**
 * The state of a tag's value in a word. ISA-101: colour only where something
 * needs attention — normal is a quiet dot and a word, with no box.
 */
export function TagStateBadge({ state }: { state: TagState }) {
    const { t } = useTranslation();
    switch (state) {
        case 'alarm': return <StatusBadge tone="critical" pulse>{t('tagsPage.state_alarm')}</StatusBadge>;
        case 'offline': return <StatusBadge tone="critical">{t('tagsPage.state_offline')}</StatusBadge>;
        case 'stale': return <StatusBadge tone="warning">{t('tagsPage.state_stale')}</StatusBadge>;
        case 'ok':
            return (
                <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
                    <span aria-hidden className="size-2 rounded-full bg-status-good" />{t('tagsPage.state_ok')}
                </span>
            );
        default: return <StatusBadge tone="neutral" dot={false}>{t('tagsPage.state_never')}</StatusBadge>;
    }
}
