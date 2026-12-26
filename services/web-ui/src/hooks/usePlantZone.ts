import { useQuery } from '@tanstack/react-query';
import { organizationsApi } from '@/api/organizations';
import { sitesApi } from '@/api/sites';
import { useNavigationStore } from '@/stores/useNavigationStore';

/** The zone all the sites that have one agree on. */
export function commonZone(sites: { timezone?: string | null }[] | undefined): string | undefined {
    const zones = new Set((sites ?? []).map((s) => s.timezone).filter(Boolean));
    return zones.size === 1 ? ([...zones][0] as string) : undefined;
}

/**
 * The time zone the days and the hours of the selected organization are said in: its own; that of its sites, for one
 * that has none; UTC, as the server does. Undefined until it is known: for what would be asked for twice, or with the
 * wrong day.
 */
export function useKnownPlantZone(): string | undefined {
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const orgs = useQuery({ queryKey: ['organizations'], queryFn: organizationsApi.getAll, staleTime: 5 * 60_000 });
    const own = orgs.data?.find((o) => o.id === orgId)?.timezone;
    const ask = !!orgId && !orgs.isPending && !own;
    const sites = useQuery({ queryKey: ['sites', 'org', orgId], queryFn: () => sitesApi.getByOrg(orgId as number), enabled: ask, staleTime: 60_000 });
    if (orgs.isPending || (ask && sites.isPending)) return undefined;
    return own || commonZone(sites.data) || 'UTC';
}

export const usePlantZone = (): string => useKnownPlantZone() ?? 'UTC';
