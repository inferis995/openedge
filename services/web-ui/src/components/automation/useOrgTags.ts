import { useQuery } from '@tanstack/react-query';

import { tagsApi } from '@/api/tags';
import { useNavigationStore } from '@/stores/useNavigationStore';

/** The organization's tags with their gateway and type (shared cache among the pickers that use this). */
export function useOrgTags() {
    const { selectedOrgId } = useNavigationStore();
    return useQuery({ queryKey: ['tags', 'with-hierarchy', selectedOrgId], queryFn: tagsApi.getAllWithHierarchy, staleTime: 60_000 });
}
