import { useQuery } from '@tanstack/react-query';

import { tagsApi } from '@/api/tags';

/** The organization's tags with their gateway and type (shared cache with the other pickers). */
export function useOrgTags() {
    return useQuery({ queryKey: ['tags', 'with-hierarchy'], queryFn: tagsApi.getAllWithHierarchy, staleTime: 60_000 });
}
