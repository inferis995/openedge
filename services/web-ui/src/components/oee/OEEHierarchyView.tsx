import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { oeeApi, type OEEHierarchyNode } from '@/api/dashboard';
import { Building2 } from '@/components/icons';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { formatNumber } from '@/lib/oee';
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
    const lines: OEELine[] = nodes.map((n) => ({
        key: `${n.node_type}-${n.id}`, level: n.level, o: n.snapshot, strong: n.level === 0,
        // The lines of no area are together under a node without a name.
        name: n.name || t('oee.no_area'),
    }));
    const windows = [...new Set(nodes.filter((n) => n.node_type === 'profile').map((n) => n.snapshot.window_minutes / 60))].sort((a, b) => a - b);
    return (
        <Card>
            <CardHeader><CardTitle>{t('oee.sites_title')}</CardTitle></CardHeader>
            <CardContent>
                {lines.length === 0
                    ? <EmptyState icon={Building2} title={t('oee.sites_empty')} description={t('oee.sites_empty_hint')} />
                    : (
                        <>
                            <OEETable lines={lines} />
                            <p className="mt-3 text-xs text-muted-foreground">
                                {windows.length === 1
                                    ? t('oee.sites_window', { count: windows[0], hours: formatNumber(windows[0], Number.isInteger(windows[0]) ? 0 : 1, i18n.language) })
                                    : t('oee.sites_windows')}
                            </p>
                        </>
                    )}
            </CardContent>
        </Card>
    );
}
