import { useTranslation } from 'react-i18next';
import { useOrgTags } from '@/components/automation/useOrgTags';

/** Tags by their names, the first few; all of them on hover. */
export default function TagNames({ ids, max = 4 }: { ids: number[]; max?: number }) {
    const { t } = useTranslation();
    const { data: tags = [] } = useOrgTags();
    const names = ids.map((id) => { const tg = tags.find((x) => x.id === id); return tg?.alias || tg?.code || t('auto.tag_n', { id }); });
    const more = names.length - max;
    return <span title={more > 0 ? names.join(', ') : undefined}>{names.slice(0, max).join(', ')}{more > 0 && ` ${t('compliance.groups.more', { count: more })}`}</span>;
}
