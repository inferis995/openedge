import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { customFieldsApi, type CustomEntity, type CustomFieldDef, type CustomRole } from '@/api/customFields';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

export const customFieldsKey = (entity: CustomEntity, orgId?: number | null) => ['custom-fields', entity, orgId ?? 0] as const;
export const customValuesKey = (entity: CustomEntity, id: number) => ['custom-values', entity, id] as const;

/**
 * The custom fields of an entity type the user sees, in their order: what
 * the forms render and the lists offer as columns. Empty while loading and
 * when the organization has none.
 */
export function useCustomFields(entity: CustomEntity, enabled = true): { defs: CustomFieldDef[]; isLoading: boolean; role: CustomRole; lang: string } {
    const { i18n } = useTranslation();
    const { user, isAdmin } = useAuthStore();
    const { selectedOrgId } = useNavigationStore();
    const orgId = user?.org_id ?? selectedOrgId;
    const { data, isLoading } = useQuery({
        queryKey: customFieldsKey(entity, orgId),
        queryFn: () => customFieldsApi.list(entity),
        enabled: enabled && !!orgId,
        staleTime: 60_000,
    });
    return { defs: data?.fields ?? [], isLoading: enabled && !!orgId && isLoading, role: isAdmin() ? 'admin' : 'user', lang: i18n.language || 'it' };
}
