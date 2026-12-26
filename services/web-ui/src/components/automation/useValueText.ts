import { useTranslation } from 'react-i18next';

import type { Program, ProgramValue } from '@/api/automation';
import { formatValue } from '@/lib/automation';
import { useOrgTags } from './useOrgTags';

/** How a program's values are read: on/off, an enum's label, a figure with the unit its tags share. */
export function useValueText(p?: Pick<Program, 'value_type' | 'options'>, tagIds: number[] = []): (v: ProgramValue | null | undefined) => string {
    const { t, i18n } = useTranslation();
    const { data: tags = [] } = useOrgTags();
    const units = new Set(tagIds.map((id) => tags.find((x) => x.id === id)?.eu_unit ?? ''));
    const unit = units.size === 1 ? [...units][0] : '';
    return (v) => {
        if (typeof v === 'number' && (!p || p.value_type === 'number')) {
            const n = v.toLocaleString(i18n.language, { maximumFractionDigits: 6 });
            return unit ? `${n} ${unit}` : n;
        }
        return formatValue(v, p ?? { value_type: 'text' }, t('auto.on'), t('auto.off'));
    };
}
