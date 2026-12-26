import { useDeferredValue, useMemo, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Cpu as CpuIcon, Plus } from '@/components/icons';
import { useGateways } from '@/hooks/useGateways';
import { useAreas } from '@/hooks/useAreas';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { useAuthStore } from '@/stores/useAuthStore';
import { useOrgModules } from '@/hooks/useOrgModules';
import { useUrlSearch } from '@/hooks/useUrlSearch';
import { useColumnVisibility, usePagination } from '@/hooks/useDataTable';
import { areasApi } from '@/api/areas';
import { Button } from '@/components/ui/button';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { ColumnVisibilityMenu, DataTablePagination, DataTableToolbar } from '@/components/ui/data-table';
import { EmptyState } from '@/components/ui/empty-state';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { Segmented } from '@/components/ui/filters';
import { StatusBadge } from '@/components/ui/status-badge';
import { RowActions, type RowAction } from '@/components/table/RowActions';
import { CopyGatewayDialog } from '@/components/gateways/CopyGatewayDialog';
import { GatewayFormDialog } from '@/components/gateways/GatewayFormDialog';
import { GatewayDiscoveryDialog, type DiscoveryTarget } from '@/components/gateways/GatewayDiscoveryDialog';
import {
    DRIVERS, discoveryFor, driverInfo, driverLabel, formatScanRate, gatewayConnection, gatewayName, isCalculated, isPolled,
} from '@/lib/gatewayDrivers';
import { GATEWAY_STATES, GATEWAY_TONE, gatewayState, notGood, type GatewayState } from '@/lib/gatewayStatus';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { connectionTestText, type ConnectionTest } from '@/lib/connectionTest';
import { cn } from '@/lib/utils';
import type { Gateway } from '@/types';
import i18n from '@/i18n';

const shortTime = (at: number | string) => new Date(at).toLocaleString(i18n.language, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });

/** Where a gateway opens: how its device answers, or its tags where there is no device. */
const home = (gw: Gateway) => (isCalculated(gw.driver_type) ? `/tags?gateway_id=${gw.id}` : `/gateways/${gw.id}`);

/** The label of a gateway's scan button. */
const DISCOVERY_LABEL: Record<DiscoveryTarget['kind'], string> = {
    bacnet: 'gatewaysPage.devices',
    lorawan: 'gatewaysPage.devices',
    snmp: 'snmp.panel.button',
    enip: 'enip.panel.button',
    wmbus: 'wmbus.panel.button',
    telecontrol: 'telecontrol.panel.button',
    sunspec: 'sunspec.button',
    mbus: 'mbus.panel.button',
    knx: 'knx.panel.button',
};

const GatewaysPage = () => {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const { selectedAreaId, selectedSiteId, selectedOrgId, setSelectedAreaId } = useNavigationStore();
    const { gateways, isLoading, isError, error, refetch, remove, testConnection, update, isUpdating } = useGateways(selectedAreaId);
    // The areas of the selected site, or all of the organization's.
    const { areas: siteAreas } = useAreas(selectedSiteId);
    const { data: allAreas = [] } = useQuery({
        queryKey: ['areas', 'all', selectedOrgId],
        queryFn: () => areasApi.getAll(),
        enabled: !selectedSiteId,
    });
    const areas = selectedSiteId ? siteAreas : allAreas;
    const { isAdmin } = useAuthStore();
    const renewablesOn = useOrgModules(selectedOrgId)?.has('renewables') ?? true;

    // The form of a gateway, 'new' or the one edited, and the one being copied.
    const [form, setForm] = useState<Gateway | 'new' | null>(null);
    const [copying, setCopying] = useState<Gateway | null>(null);
    const [discovery, setDiscovery] = useState<DiscoveryTarget | null>(null);
    const [testResult, setTestResult] = useState<ConnectionTest & { id: number } | null>(null);
    const [testing, setTesting] = useState<number | null>(null);
    const [togglingId, setTogglingId] = useState<number | null>(null);

    // ?q= comes from the command palette (Ctrl+K), and follows it while on the page.
    const [searchInput, setSearchInput] = useUrlSearch();
    const searchQuery = useDeferredValue(searchInput);
    const [driverFilter, setDriverFilter] = useState('all');
    const [statusFilter, setStatusFilter] = useState<'all' | GatewayState>('all');

    const filtered = useMemo(() => {
        const q = searchQuery.trim().toLowerCase();
        return gateways.filter((gw) =>
            (driverFilter === 'all' || gw.driver_type === driverFilter)
            && (statusFilter === 'all' || gatewayState(gw) === statusFilter)
            && (!q || gatewayName(gw).toLowerCase().includes(q) || gw.name.toLowerCase().includes(q)
                || `${gw.driver_type} ${driverLabel(gw.driver_type)}`.toLowerCase().includes(q)
                || !!gatewayConnection(gw).address?.toLowerCase().includes(q)));
    }, [gateways, searchQuery, driverFilter, statusFilter]);
    const pager = usePagination(filtered, 25);
    const counts = useMemo(() => {
        const c: Partial<Record<GatewayState, number>> = {};
        for (const gw of gateways) c[gatewayState(gw)] = (c[gatewayState(gw)] ?? 0) + 1;
        return c;
    }, [gateways]);
    const presentDrivers = useMemo(() => DRIVERS.filter((d) => gateways.some((g) => g.driver_type === d.type)), [gateways]);

    const columns = useColumnVisibility('gateways', [
        { id: 'name', label: t('common.name'), locked: true },
        { id: 'area', label: t('common.area') },
        { id: 'driver', label: t('gatewaysPage.col_type') },
        { id: 'config', label: t('gatewaysPage.col_config') },
        { id: 'status', label: t('gatewaysPage.col_status') },
        { id: 'tags', label: t('gatewaysPage.col_tags') },
        { id: 'enabled', label: t('gatewaysPage.enabled') },
        { id: 'id', label: 'ID' },
    ], ['id']);
    const show = columns.isVisible;

    const handleDelete = async (gw: Gateway) => {
        if (await confirmAction({ title: i18n.t('ask.delete_gateway', { name: gatewayName(gw) }), description: i18n.t('ask.delete_gateway_desc'), destructive: true })) {
            await remove(gw.id);
        }
    };

    const handleTest = async (id: number) => {
        setTesting(id);
        try {
            const result = await testConnection(id);
            setTestResult({ id, ...result });
        } catch {
            setTestResult({ id, success: false, message: t('gatewaysPage.test_failed') });
        } finally {
            setTesting(null);
        }
        setTimeout(() => setTestResult((r) => (r?.id === id ? null : r)), 6000);
    };

    const handleToggleEnabled = async (gw: Gateway) => {
        setTogglingId(gw.id);
        try {
            await update({ id: gw.id, data: { enabled: !gw.enabled } });
        } catch (e) {
            showApiError(e, t('feedback.update_gateway_failed'));
        } finally {
            setTogglingId(null);
        }
    };

    const rowActions = (gw: Gateway): RowAction[] => {
        const scan = discoveryFor(gw.driver_type, { renewables: renewablesOn });
        const canTest = driverInfo(gw.driver_type)?.test ?? false;
        const actions: RowAction[] = [
            { id: 'tags', label: t('coreTables.gw.open_tags'), onSelect: () => navigate(`/tags?gateway_id=${gw.id}`) },
        ];
        if (!isCalculated(gw.driver_type)) actions.push({ id: 'diagnostics', label: t('gatewaysPage.diagnostics'), onSelect: () => navigate(home(gw)) });
        if (isAdmin()) {
            if (scan) {
                actions.push({ id: 'scan', label: t(DISCOVERY_LABEL[scan]), primary: true,
                    onSelect: () => setDiscovery({ kind: scan, id: gw.id, name: gw.name }) });
            }
            if (gw.driver_type === 'OPC_UA') {
                actions.push({ id: 'browse', label: t('tagsPage.browse_server'), primary: true,
                    onSelect: () => navigate(`/tags?gateway_id=${gw.id}&browse=1`) });
            }
            // The platform's own gateway of the calculated tags has no device to
            // test and no driver the API lets one save.
            if (!isCalculated(gw.driver_type)) {
                actions.push(
                    { id: 'test', label: t('gatewaysPage.test'), primary: canTest, disabled: testing === gw.id, onSelect: () => void handleTest(gw.id) },
                    { id: 'edit', label: t('common.edit'), primary: !canTest && !scan, onSelect: () => setForm(gw) },
                    { id: 'copy', label: t('gatewaysPage.copy'), onSelect: () => setCopying(gw) },
                );
            }
            actions.push({ id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => void handleDelete(gw) });
        }
        return actions;
    };

    if (isLoading) return <PageSkeleton />;
    if (isError) return <ErrorState title={t('coreTables.gw.load_error')} error={error} onRetry={() => void refetch()} />;

    const filtersActive = !!searchInput || driverFilter !== 'all' || statusFilter !== 'all';
    const visibleCols = 1 + ['area', 'driver', 'config', 'status', 'tags', 'enabled', 'id'].filter(show).length + 1;
    const areaName = (id: number) => areas.find((a) => a.id === id)?.name;
    // Only the states there are: a plant that works has two choices, not five.
    const states = GATEWAY_STATES.filter((s) => counts[s] || statusFilter === s);

    const connection = (gw: Gateway) => {
        if (isCalculated(gw.driver_type)) return <span className="text-muted-foreground">–</span>;
        const { address, detail } = gatewayConnection(gw);
        const more = [detail, isPolled(gw.driver_type) && t('gatewaysPage.cfg_scan', { time: formatScanRate(gw.scan_rate_ms) })].filter(Boolean).join(', ');
        return (
            <div className="min-w-0 sm:min-w-36">
                {address
                    ? <span className="break-all font-mono text-xs">{address}</span>
                    : t(gw.driver_type === 'MQTT' ? 'gatewaysPage.cfg_internal_broker' : 'gatewaysPage.cfg_no_endpoint')}
                {more && <span className="block text-xs text-muted-foreground">{more}</span>}
            </div>
        );
    };

    return (
        <div className="space-y-4">
            <PageHeader
                title={t('nav.gateways')}
                description={t('gatewaysPage.subtitle')}
                secondaryActions={isAdmin() && (gateways.length > 0 || !!selectedAreaId) && (
                    <Button variant="outline" asChild>
                        <Link to="/setup">{t('plantWizard.cta')}</Link>
                    </Button>
                )}
                actions={isAdmin() && (gateways.length > 0 || areas.length === 0) && (
                    <Button onClick={() => setForm('new')}>
                        <Plus size={16} aria-hidden /> {t('gatewaysPage.add')}
                    </Button>
                )}
            />

            {(gateways.length > 0 || selectedAreaId) && (
                <DataTableToolbar
                    search={searchInput}
                    onSearch={setSearchInput}
                    searchPlaceholder={t('gatewaysPage.search_placeholder')}
                    filters={<>
                        {/* The area picked on the areas page narrows this list: said here, and undone here. */}
                        {(areas.length > 1 || selectedAreaId) && (
                            <Select value={selectedAreaId ? String(selectedAreaId) : 'all'} onValueChange={(v) => setSelectedAreaId(v === 'all' ? null : Number(v))}>
                                <SelectTrigger className="max-sm:flex-1 sm:w-44" aria-label={t('gatewaysPage.filter_area')}><SelectValue /></SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="all">{t('gatewaysPage.all_areas')}</SelectItem>
                                    {areas.map((a) => <SelectItem key={a.id} value={String(a.id)}>{a.name}</SelectItem>)}
                                </SelectContent>
                            </Select>
                        )}
                        {(presentDrivers.length > 1 || driverFilter !== 'all') && (
                            <Select value={driverFilter} onValueChange={setDriverFilter}>
                                <SelectTrigger className="max-sm:flex-1 sm:w-44" aria-label={t('coreTables.gw.filter_driver')}>
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="all">{t('coreTables.gw.all_drivers')}</SelectItem>
                                    {presentDrivers.map((d) => <SelectItem key={d.type} value={d.type}>{d.label}</SelectItem>)}
                                </SelectContent>
                            </Select>
                        )}
                        {states.length > 0 && (
                            <Segmented value={statusFilter} onValueChange={setStatusFilter} label={t('coreTables.gw.filter_status')} options={[
                                { value: 'all', label: <>{t('coreTables.gw.status_all')} <span className="opacity-70">{gateways.length}</span></> },
                                ...states.map((s) => ({ value: s, label: <>{t(`coreTables.gw.status_${s}`)} <span className="opacity-70">{counts[s]}</span></> })),
                            ]} />
                        )}
                        {filtersActive && (
                            <Button variant="ghost" onClick={() => { setSearchInput(''); setDriverFilter('all'); setStatusFilter('all'); }}>
                                {t('tagsPage.clear_filters')}
                            </Button>
                        )}
                    </>}
                    actions={<div className="max-sm:hidden"><ColumnVisibilityMenu {...columns} /></div>}
                />
            )}

            {gateways.length === 0 ? (
                <div className="rounded-lg border bg-card">
                    {selectedAreaId ? (
                        <EmptyState
                            icon={CpuIcon}
                            title={t('empty.gateways_title')}
                            description={t('gatewaysPage.empty_area')}
                            action={
                                <div className="flex flex-wrap justify-center gap-2">
                                    {isAdmin() && <Button onClick={() => setForm('new')}>{t('coreTables.gw.add_first')}</Button>}
                                    <Button variant="outline" onClick={() => setSelectedAreaId(null)}>{t('gatewaysPage.all_areas')}</Button>
                                </div>
                            }
                        />
                    ) : (
                        <EmptyState
                            icon={CpuIcon}
                            title={t('empty.gateways_title')}
                            description={t('coreTables.gw.empty_desc')}
                            action={isAdmin() ? (
                                <div className="flex flex-wrap justify-center gap-2">
                                    {areas.length > 0 ? (
                                        <Button onClick={() => setForm('new')}>{t('coreTables.gw.add_first')}</Button>
                                    ) : (
                                        <Button variant="outline" onClick={() => navigate('/areas')}>{t('empty.go_areas')}</Button>
                                    )}
                                    <Button variant={areas.length > 0 ? 'outline' : 'default'} asChild>
                                        <Link to="/setup">{t('plantWizard.cta')}</Link>
                                    </Button>
                                </div>
                            ) : undefined}
                        />
                    )}
                </div>
            ) : (
                <div className="overflow-x-auto rounded-lg border bg-card">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('common.name')}</TableHead>
                                {show('area') && <TableHead>{t('common.area')}</TableHead>}
                                {show('driver') && <TableHead>{t('gatewaysPage.col_type')}</TableHead>}
                                {show('config') && <TableHead>{t('gatewaysPage.col_config')}</TableHead>}
                                {show('status') && <TableHead>{t('gatewaysPage.col_status')}</TableHead>}
                                {show('tags') && <TableHead>{t('gatewaysPage.col_tags')}</TableHead>}
                                {show('enabled') && <TableHead>{t('gatewaysPage.enabled')}</TableHead>}
                                {show('id') && <TableHead className="text-right">ID</TableHead>}
                                <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {filtered.length === 0 ? (
                                <TableRow className="hover:bg-transparent">
                                    <TableCell colSpan={visibleCols} className="h-20 text-center text-muted-foreground">{t('empty.no_match')}</TableCell>
                                </TableRow>
                            ) : pager.visible.map((gw) => {
                                const st = gatewayState(gw);
                                const about = st === 'offline'
                                    ? !!gw.last_seen && t('gatewaysPage.last_seen', { time: shortTime(gw.last_seen) })
                                    : !!gw.state_since && st !== 'unknown' && st !== 'disabled' && t('gatewaysPage.since', { time: shortTime(gw.state_since) });
                                return (
                                    <TableRow key={gw.id} className="cursor-pointer" onClick={() => navigate(home(gw))}>
                                        <TableCell>
                                            <div>
                                                <Link to={home(gw)} onClick={(e) => e.stopPropagation()}
                                                    className={cn('font-medium hover:underline', !gw.enabled && 'text-muted-foreground')}>
                                                    <span>{gatewayName(gw)}</span>
                                                </Link>
                                                {/* A card on a phone: protocol and area in one line instead of two rows. */}
                                                <span className="block text-xs text-muted-foreground sm:hidden">
                                                    {[driverLabel(gw.driver_type), areaName(gw.area_id)].filter(Boolean).join(', ')}
                                                </span>
                                            </div>
                                        </TableCell>
                                        {show('area') && <TableCell className="whitespace-nowrap text-muted-foreground max-sm:hidden!">{areaName(gw.area_id) ?? '–'}</TableCell>}
                                        {show('driver') && <TableCell className="max-sm:hidden!">{driverLabel(gw.driver_type)}</TableCell>}
                                        {show('config') && <TableCell>{connection(gw)}</TableCell>}
                                        {show('status') && (
                                            <TableCell>
                                                <div>
                                                    <span className="flex flex-wrap gap-1.5 max-sm:justify-end">
                                                        <StatusBadge tone={GATEWAY_TONE[st]}>{t(`coreTables.gw.status_${st}`)}</StatusBadge>
                                                        {gw.device === 'backup' && <StatusBadge tone="warning">{t('gatewaysPage.on_backup')}</StatusBadge>}
                                                    </span>
                                                    {testResult?.id !== gw.id && testing !== gw.id && (
                                                        <>
                                                            {st === 'error' && gw.state_error && <p className="mt-0.5 line-clamp-2 max-w-72 break-words text-xs" title={gw.state_error}>{gw.state_error}</p>}
                                                            {about && <p className="mt-0.5 text-xs text-muted-foreground">{about}</p>}
                                                        </>
                                                    )}
                                                    {testing === gw.id && <p role="status" className="mt-0.5 text-xs text-muted-foreground">{t('gatewaysPage.testing')}</p>}
                                                    {testing !== gw.id && testResult?.id === gw.id && (
                                                        <p role="status" className={cn('mt-0.5 max-w-64 text-xs', testResult.success ? 'text-foreground' : testResult.code === 'blocked' ? 'text-muted-foreground' : 'text-status-critical')}>
                                                            {connectionTestText(testResult, t)}
                                                        </p>
                                                    )}
                                                </div>
                                            </TableCell>
                                        )}
                                        {show('tags') && (
                                            <TableCell className="whitespace-nowrap">
                                                {!gw.tag_counts ? <span className="text-muted-foreground">–</span> : st === 'disabled' || gw.tag_counts.total === 0 ? (
                                                    <span className="text-muted-foreground">{t('gatewaysPage.tags_all', { count: gw.tag_counts.total })}</span>
                                                ) : (
                                                    <div>
                                                        <span>{t('gatewaysPage.tags_good', { count: gw.tag_counts.good })}</span>
                                                        {notGood(gw.tag_counts) > 0 && (
                                                            <span className="block text-xs font-medium text-status-critical">{t('gatewaysPage.tags_not_good', { count: notGood(gw.tag_counts) })}</span>
                                                        )}
                                                        {gw.tag_counts.waiting > 0 && (
                                                            <span className="block text-xs text-muted-foreground">{t('gatewaysPage.tags_waiting', { count: gw.tag_counts.waiting })}</span>
                                                        )}
                                                    </div>
                                                )}
                                            </TableCell>
                                        )}
                                        {show('enabled') && (
                                            <TableCell>
                                                <div className="flex items-center gap-2" onClick={(e) => e.stopPropagation()}>
                                                    <Switch
                                                        checked={gw.enabled}
                                                        onCheckedChange={() => void handleToggleEnabled(gw)}
                                                        disabled={!isAdmin() || togglingId === gw.id || isUpdating}
                                                        aria-label={t('coreTables.gw.toggle_enabled', { name: gatewayName(gw) })}
                                                    />
                                                </div>
                                            </TableCell>
                                        )}
                                        {show('id') && <TableCell className="text-right text-muted-foreground">{gw.id}</TableCell>}
                                        <TableCell className="text-right">
                                            <RowActions label={gatewayName(gw)} actions={rowActions(gw)} />
                                        </TableCell>
                                    </TableRow>
                                );
                            })}
                        </TableBody>
                    </Table>
                </div>
            )}
            <DataTablePagination {...pager} />

            {form && <GatewayFormDialog editing={form === 'new' ? null : form} defaultAreaId={selectedAreaId} onClose={() => setForm(null)} />}
            {copying && <CopyGatewayDialog gateway={copying} onClose={() => setCopying(null)} />}
            <GatewayDiscoveryDialog target={discovery} onClose={() => setDiscovery(null)} />
        </div>
    );
};

export default GatewaysPage;
