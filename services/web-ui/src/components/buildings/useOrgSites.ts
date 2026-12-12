import { useQuery } from '@tanstack/react-query';

import { sitesApi } from '@/api/sites';
import { useNavigationStore } from '@/stores/useNavigationStore';

/** The organization's sites, for the pages of tenant billing, occupancy and the special systems. */
export function useOrgSites() {
    const { selectedOrgId } = useNavigationStore();
    return useQuery({
        queryKey: ['sites', 'org', selectedOrgId],
        queryFn: () => sitesApi.getByOrg(selectedOrgId as number),
        enabled: !!selectedOrgId,
        staleTime: 60_000,
    });
}
