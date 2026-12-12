import { useTranslation } from 'react-i18next';

import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { useOrgSites } from './useOrgSites';

/** A site picker; with allowAll, 0 is every site. */
export function SiteSelect({ value, onChange, allowAll = false, className = 'w-48' }: {
    value: number; onChange: (id: number) => void; allowAll?: boolean; className?: string;
}) {
    const { t } = useTranslation();
    const { data: sites = [] } = useOrgSites();
    return (
        <Select value={String(value || 0)} onValueChange={(v) => onChange(Number(v))}>
            <SelectTrigger className={className} aria-label={t('tb.site')}><SelectValue placeholder={t('tb.pick_site')} /></SelectTrigger>
            <SelectContent>
                {allowAll && <SelectItem value="0">{t('tb.all_sites')}</SelectItem>}
                {!allowAll && !value && <SelectItem value="0" disabled>{t('tb.pick_site')}</SelectItem>}
                {sites.map((s) => <SelectItem key={s.id} value={String(s.id)}>{s.name}</SelectItem>)}
            </SelectContent>
        </Select>
    );
}
