import { useTranslation } from 'react-i18next';
import { StatusBadge } from '@/components/ui/status-badge';
import type { TagState } from './tagRows';

/**
 * The state of a tag's value in a word. ISA-101: colour only where something
 * needs attention; normal is a quiet lamp and a word, with no box.
 */
export function TagStateBadge({ state }: { state: TagState }) {
    const { t } = useTranslation();
    switch (state) {
        case 'alarm': return <StatusBadge tone="critical" pulse>{t('tagsPage.state_alarm')}</StatusBadge>;
        case 'offline': return <StatusBadge tone="critical">{t('tagsPage.state_offline')}</StatusBadge>;
        case 'stale': return <StatusBadge tone="warning">{t('tagsPage.state_stale')}</StatusBadge>;
        case 'ok': return <StatusBadge tone="good" className="font-normal text-muted-foreground">{t('tagsPage.state_ok')}</StatusBadge>;
        default: return <StatusBadge tone="neutral" className="font-normal">{t('tagsPage.state_never')}</StatusBadge>;
    }
}
