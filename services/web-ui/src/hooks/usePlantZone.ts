import { useQuery } from '@tanstack/react-query';
import { organizationsApi } from '@/api/organizations';
import { useNavigationStore } from '@/stores/useNavigationStore';

/** The same, undefined until it is known: for what would be asked for twice, or with the wrong day. */
export function useKnownPlantZone(): string | undefined {
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const { data, isPending } = useQuery({ queryKey: ['organizations'], queryFn: organizationsApi.getAll, staleTime: 5 * 60_000 });
    return isPending ? undefined : data?.find((o) => o.id === orgId)?.timezone || 'UTC';
}

/** The time zone the days and the hours of the selected organization are said in. */
export const usePlantZone = (): string => useKnownPlantZone() ?? 'UTC';
