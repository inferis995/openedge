import { useQuery } from '@tanstack/react-query';
import { modulesApi } from '@/api/modules';
import { isPathEnabled } from '@/lib/modules';

export const orgModulesKey = (orgId: number | null | undefined) => ['org-modules', orgId ?? 0] as const;
export const moduleCatalogKey = ['module-catalog'] as const;

/** The server's module catalog: the core and the vertical packs. */
export function useModuleCatalog() {
    return useQuery({
        queryKey: moduleCatalogKey,
        queryFn: modulesApi.catalog,
        staleTime: 60 * 60 * 1000,
        retry: false,
    });
}

/**
 * The set of module keys the organization may use (core modules included).
 * Null while loading or for global admins (who see everything): callers
 * treat null as "all on".
 */
export function useOrgModules(orgId: number | null | undefined): Set<string> | null {
    const { data } = useQuery({
        queryKey: orgModulesKey(orgId),
        queryFn: () => modulesApi.forOrg(orgId as number),
        enabled: !!orgId,
        staleTime: 10 * 60 * 1000,
        retry: false,
    });
    if (!orgId || !data) return null;
    return new Set(data.filter((m) => m.enabled).map((m) => m.key));
}

/**
 * Which pages the organization's users may open, from the catalog and the
 * organization's modules. Null when everything is allowed (loading, or a
 * global admin).
 */
export function usePageGate(orgId: number | null | undefined): ((path: string) => boolean) | null {
    const { data: catalog } = useModuleCatalog();
    const enabled = useOrgModules(orgId);
    if (!catalog || !enabled) return null;
    return (path: string) => isPathEnabled(catalog, enabled, path);
}
