import { useTranslation } from 'react-i18next';
import { StatusBadge } from '@/components/ui/status-badge';
import type { LiveValue } from '@/hooks/useRealtime';
import { cn } from '@/lib/utils';
import { qualityHint, qualityLabel, qualityTone } from '@/lib/quality';

/**
 * The state of a tag's value in a word, with what it means on hover. ISA-101:
 * colour only where something needs attention; normal is a quiet lamp and a
 * word, with no box. An alarm comes before the quality.
 */
export function TagStateBadge({ live, inAlarm = false }: { live?: LiveValue; inAlarm?: boolean }) {
    const { t } = useTranslation();
    if (inAlarm) return <StatusBadge tone="critical" pulse>{t('tagsPage.state_alarm')}</StatusBadge>;
    const { quality, reason } = live ?? {};
    const tone = qualityTone(quality, reason);
    return (
        <span title={qualityHint(t, quality, reason)} className="inline-flex">
            <StatusBadge tone={tone} className={cn('whitespace-normal leading-tight', (tone === 'good' || tone === 'neutral') && 'font-normal text-muted-foreground')}>
                {qualityLabel(t, quality, reason)}
            </StatusBadge>
        </span>
    );
}
