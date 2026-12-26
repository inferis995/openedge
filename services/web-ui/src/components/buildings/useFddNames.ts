import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { fddApi } from '@/api/buildings';

/** The names of the templates and of their points, as people say them: the API answers with ids ("ahu", "supply_fan"). */
export function useFddNames() {
    const { i18n } = useTranslation();
    const en = i18n.language.startsWith('en');
    const { data: templates = [] } = useQuery({ queryKey: ['fdd-templates'], queryFn: fddApi.templates, staleTime: 300_000 });
    const name = (x?: { it: string; en: string }) => (en ? x?.en : x?.it);
    return {
        templates,
        templateName: (id: string) => name(templates.find((x) => x.id === id)) ?? id,
        roleName: (template: string, role: string) => name(templates.find((x) => x.id === template)?.roles.find((r) => r.id === role)) ?? role,
    };
}
