import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Trend } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { around, trendUrl } from '@/lib/trendView';

/** To the readings before, during and after an alarm, with the tag's thresholds. iconOnly: in a row of a table. */
export function AlarmTrendLink({ tagId, from, to, iconOnly = false }: { tagId: number; from: string; to?: string | null; iconOnly?: boolean }) {
    const { t } = useTranslation();
    const label = t('trendPage.open_in_trend');
    const url = trendUrl({ pens: [tagId], period: around(Date.parse(from), to ? Date.parse(to) : null), limits: true });
    return iconOnly ? (
        <Button asChild variant="ghost" size="icon" className="size-8"><Link to={url} title={label} aria-label={label}><Trend size={16} /></Link></Button>
    ) : (
        <Button asChild variant="outline"><Link to={url}><Trend size={16} />{label}</Link></Button>
    );
}
