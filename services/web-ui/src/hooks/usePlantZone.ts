import { useQuery } from '@tanstack/react-query';
import { organizationsApi } from '@/api/organizations';
import { useNavigationStore } from '@/stores/useNavigationStore';

/** The time zone the days and the hours of the selected organization are said in. */
export function usePlantZone(): string {
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const { data } = useQuery({ queryKey: ['organizations'], queryFn: organizationsApi.getAll, staleTime: 5 * 60_000 });
    return data?.find((o) => o.id === orgId)?.timezone || 'UTC';
}
