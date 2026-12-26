import { useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { tagsApi } from '@/api/tags';

/** The name of a tag and a value written the way people read it: "42 °C", "Aperta". */
export function useTagInfo() {
    const { t } = useTranslation();
    const { data: tags = [] } = useQuery({ queryKey: ['tags-with-hierarchy'], queryFn: tagsApi.getAllWithHierarchy, staleTime: 60_000 });
    return useMemo(() => {
        const byId = new Map(tags.map((tg) => [tg.id, tg]));
        const name = (id: number | null | undefined) => {
            const tg = id ? byId.get(id) : undefined;
            return tg ? tg.alias || tg.code : id ? t('auto.tag_n', { id }) : '–';
        };
        const value = (id: number | null | undefined, v: number) => {
            const tg = id ? byId.get(id) : undefined;
            return tg?.value_labels?.[String(v)] ?? (tg?.eu_unit ? `${v} ${tg.eu_unit}` : String(v));
        };
        return { name, value };
    }, [tags, t]);
}
