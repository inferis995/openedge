import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { oeeApi, type OEEHierarchyNode } from '@/api/dashboard';
import { Network } from '@/components/icons';
import { Card } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { windowHours } from '@/lib/oee';
import { OEETable, type OEELine } from './OEETable';

/** The nodes of the tree one under the other, each with how deep it is. */
function flat(nodes: OEEHierarchyNode[], level = 0): (OEEHierarchyNode & { level: number })[] {
    return nodes.flatMap((n) => [{ ...n, level }, ...flat(n.children ?? [], level + 1)]);
}

/** The OEE of the sites, their areas and their lines: what the lines did over their windows, taken together. */
export function OEEHierarchyView() {
    const { t, i18n } = useTranslation();
    const { data, isPending, isError, error, refetch } = useQuery({
        queryKey: ['oee-hierarchy'],
        queryFn: ({ signal }) => oeeApi.hierarchy(signal),
        refetchInterval: 60_000,
        placeholderData: keepPreviousData,
    });
    if (isPending) return <PageSkeleton variant="table" rows={5} />;
    if (isError && !data) return <ErrorState title={t('oee.sites_error')} error={error} onRetry={() => void refetch()} />;
    const nodes = flat([...(data?.sites ?? []), ...(data?.unassigned ? [data.unassigned] : [])]);
    if (nodes.length === 0) {
        return <Card><EmptyState icon={Network} title={t('oee.sites_empty')} description={t('oee.sites_empty_hint')} /></Card>;
    }
    const lines: OEELine[] = nodes.map((n) => ({
        key: `${n.node_type}-${n.id}`, level: n.level, o: n.snapshot, strong: n.level === 0,
        // The lines of no area are together under a node without a name.
        name: n.name || t('oee.no_area'),
    }));
    const windows = [...new Set(nodes.filter((n) => n.node_type === 'profile').map((n) => n.snapshot.window_minutes))];
    return (
        <div className="space-y-3">
            <Card className="overflow-hidden"><OEETable lines={lines} head={t('oee.hierarchy_place')} blocks="px-4 py-3" /></Card>
            <p className="text-xs text-muted-foreground">
                {windows.length === 1
                    ? t('oee.sites_window', windowHours(windows[0], i18n.language))
                    : t('oee.sites_windows')}
            </p>
        </div>
    );
}
