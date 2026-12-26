import { Fragment, useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';

import { infrastructureApi, type GatewayInfraEntry, type InfrastructureResponse } from '@/api/infrastructure';
import { RefreshCw, Server } from '@/components/icons';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { Button } from '@/components/ui/button';
import { DataTablePagination } from '@/components/ui/data-table';
import { EmptyState } from '@/components/ui/empty-state';
import { SearchInput, Segmented, Toolbar } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { NativeSelect } from '@/components/ui/native-select';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { usePagination } from '@/hooks/useDataTable';
import { when } from '@/lib/backup';
import { driverLabel, gatewayName, type DriverType } from '@/lib/gatewayDrivers';
import { startLoad } from '@/lib/startLoad';

type ViewMode = 'table' | 'tree';
type FilterStatus = 'all' | 'online' | 'offline';

const COLUMNS = 7;
const Missing = () => <span className="text-muted-foreground">–</span>;

const InfrastructurePage = () => {
    const { t } = useTranslation();
    const [data, setData] = useState<InfrastructureResponse | null>(null);
    const [error, setError] = useState<unknown>(null);
    // True from the start: the effect reads the list straight away.
    const [loading, setLoading] = useState(true);
    const [search, setSearch] = useState('');
    const [driverFilter, setDriverFilter] = useState('');
    const [statusFilter, setStatusFilter] = useState<FilterStatus>('all');
    const [viewMode, setViewMode] = useState<ViewMode>('table');

    const fetchData = useCallback(async () => {
        try {
            setData(await infrastructureApi.list());
            setError(null);
        } catch (e) {
            console.error('Failed to load infrastructure data', e);
            setError(e);
        } finally {
            setLoading(false);
        }
    }, []);
    const load = () => {
        setLoading(true);
        void fetchData();
    };
    useEffect(() => { startLoad(fetchData); }, [fetchData]);

    const driverTypes = useMemo(() => [...new Set((data?.gateways ?? []).map((g) => g.driver_type))].sort(), [data]);

    const rows = useMemo(() => {
        const q = search.trim().toLowerCase();
        const found = (data?.gateways ?? []).filter((g) =>
            (!q || [g.name, g.org_name, g.host].some((s) => s.toLowerCase().includes(q)))
            && (!driverFilter || g.driver_type === driverFilter)
            && (statusFilter === 'all' || (statusFilter === 'online') === g.online));
        return viewMode === 'tree' ? [...found].sort((a, b) => a.org_name.localeCompare(b.org_name)) : found;
    }, [data, search, driverFilter, statusFilter, viewMode]);
    const { visible, ...pagination } = usePagination(rows, 50);

    const perOrg = useMemo(() => {
        const counts = new Map<string, number>();
        for (const g of rows) counts.set(g.org_name, (counts.get(g.org_name) ?? 0) + 1);
        return counts;
    }, [rows]);

    const row = (g: GatewayInfraEntry) => (
        <TableRow key={g.id}>
            <TableCell>
                <div>
                    <div className="font-medium">{gatewayName({ name: g.name, driver_type: g.driver_type as DriverType })}</div>
                    {viewMode === 'table' && <div className="text-xs text-muted-foreground">{g.org_name}</div>}
                </div>
            </TableCell>
            <TableCell>
                <div>
                    <div>{driverLabel(g.driver_type)}</div>
                    {g.host && <div className="break-all font-mono text-xs text-muted-foreground">{g.host}{g.port ? `:${g.port}` : ''}</div>}
                </div>
            </TableCell>
            <TableCell>
                <div>
                    {g.online
                        ? <StatusBadge tone="good">{t('infrastructurePage.online')}</StatusBadge>
                        : <StatusBadge tone={g.enabled ? 'critical' : 'neutral'}>{t(g.enabled ? 'infrastructurePage.offline' : 'coreTables.gw.status_disabled')}</StatusBadge>}
                    {g.last_seen_at && <div className="whitespace-nowrap text-xs text-muted-foreground">{when(g.last_seen_at)}</div>}
                </div>
            </TableCell>
            <TableCell>{t(g.tls_enabled ? 'common.yes' : 'common.no')}</TableCell>
            <TableCell>{t(g.mqtt_auth ? 'common.yes' : 'common.no')}</TableCell>
            <TableCell>{g.agent_version ?? <Missing />}</TableCell>
            <TableCell className="text-right">{g.tag_count}</TableCell>
        </TableRow>
    );

    const filtering = !!search.trim() || !!driverFilter || statusFilter !== 'all';
    const clear = () => { setSearch(''); setDriverFilter(''); setStatusFilter('all'); };

    return (
        <div className="space-y-6">
            <SettingsPageHeader
                icon={Server}
                title={t('nav.infrastructure')}
                description={t('infrastructurePage.subtitle')}
                actions={<IconButton icon={RefreshCw} label={t('common.refresh')} variant="outline" onClick={load} disabled={loading} spin={loading} />}
            />

            {!data && loading && <PageSkeleton rows={8} />}
            {!data && !loading && <ErrorState title={t('infrastructurePage.load_failed')} error={error} onRetry={load} />}

            {data && (
                <>
                    {!!error && <ErrorState title={t('infrastructurePage.load_failed')} error={error} onRetry={load} className="py-4" />}
                    <KpiGrid className="md:grid-cols-4 xl:grid-cols-4">
                        <KpiTile label={t('infrastructurePage.stat_total')} value={data.summary.total} />
                        <KpiTile label={t('infrastructurePage.online')} value={data.summary.online} />
                        <KpiTile label={t('infrastructurePage.offline')} value={data.summary.offline} tone={data.summary.offline > 0 ? 'critical' : undefined} />
                        <KpiTile label={t('infrastructurePage.stat_tls_missing')} value={data.summary.tls_missing} tone={data.summary.tls_missing > 0 ? 'warning' : undefined} />
                    </KpiGrid>

                    {data.gateways.length === 0 ? (
                        <EmptyState icon={Server} className="rounded-lg border bg-card" title={t('infrastructurePage.none')} description={t('infrastructurePage.none_desc')} />
                    ) : (
                        <section className="space-y-3">
                            <Toolbar>
                                <SearchInput value={search} onValueChange={setSearch} placeholder={t('infrastructurePage.search_placeholder')} className="sm:w-72" />
                                <NativeSelect value={driverFilter} onChange={(e) => setDriverFilter(e.target.value)} aria-label={t('coreTables.gw.filter_driver')} className="max-sm:flex-1 sm:w-44">
                                    <option value="">{t('infrastructurePage.all_drivers')}</option>
                                    {driverTypes.map((d) => <option key={d} value={d}>{driverLabel(d)}</option>)}
                                </NativeSelect>
                                <NativeSelect value={statusFilter} onChange={(e) => setStatusFilter(e.target.value as FilterStatus)} aria-label={t('infrastructurePage.col_status')} className="max-sm:flex-1 sm:w-40">
                                    <option value="all">{t('infrastructurePage.all_status')}</option>
                                    <option value="online">{t('infrastructurePage.online')}</option>
                                    <option value="offline">{t('infrastructurePage.offline')}</option>
                                </NativeSelect>
                                <Segmented value={viewMode} onValueChange={setViewMode} label={t('infrastructurePage.view')} className="sm:ml-auto" options={[
                                    { value: 'table', label: t('infrastructurePage.view_table') },
                                    { value: 'tree', label: t('infrastructurePage.view_tree') },
                                ]} />
                            </Toolbar>

                            {rows.length === 0 ? (
                                <EmptyState icon={Server} className="rounded-lg border bg-card" title={t('infrastructurePage.none_found')}
                                    action={filtering ? <Button variant="outline" size="sm" onClick={clear}>{t('infrastructurePage.clear')}</Button> : undefined} />
                            ) : (
                                <div className="overflow-hidden rounded-lg border bg-card">
                                    <Table>
                                        <TableHeader>
                                            <TableRow>
                                                <TableHead>{t('infrastructurePage.col_gateway')}</TableHead>
                                                <TableHead>{t('infrastructurePage.col_address')}</TableHead>
                                                <TableHead>{t('infrastructurePage.col_state_seen')}</TableHead>
                                                <TableHead>TLS</TableHead>
                                                <TableHead>{t('infrastructurePage.col_auth')}</TableHead>
                                                <TableHead>{t('infrastructurePage.col_version')}</TableHead>
                                                <TableHead className="text-right">{t('infrastructurePage.col_tags')}</TableHead>
                                            </TableRow>
                                        </TableHeader>
                                        <TableBody>
                                            {visible.map((g, i) => (
                                                <Fragment key={g.id}>
                                                    {viewMode === 'tree' && visible[i - 1]?.org_name !== g.org_name && (
                                                        <TableRow className="bg-muted/40 hover:bg-muted/40">
                                                            <TableCell colSpan={COLUMNS}>
                                                                <span className="font-semibold">{g.org_name}</span>
                                                                <span className="ml-2 text-muted-foreground">{t('infrastructurePage.gateway_count', { count: perOrg.get(g.org_name) ?? 0 })}</span>
                                                            </TableCell>
                                                        </TableRow>
                                                    )}
                                                    {row(g)}
                                                </Fragment>
                                            ))}
                                        </TableBody>
                                    </Table>
                                </div>
                            )}
                            <DataTablePagination {...pagination} />
                        </section>
                    )}
                </>
            )}
        </div>
    );
};

export default InfrastructurePage;
