import { useDeferredValue, useEffect, useMemo, useState } from 'react';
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
import { edgeAgentsApi, EdgeAgent } from '@/api/edgeAgents';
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
import { GatewayFormDialog } from '@/components/gateways/GatewayFormDialog';
import { GatewayDiscoveryDialog, type DiscoveryTarget } from '@/components/gateways/GatewayDiscoveryDialog';
import {
    DRIVERS, discoveryFor, driverInfo, driverLabel, formatScanRate, gatewayConnection, gatewayName, isCalculated, isPolled,
} from '@/lib/gatewayDrivers';
import type { StatusTone } from '@/lib/status';
import { confirmAction } from '@/lib/confirm';
import { cn } from '@/lib/utils';
import type { Gateway } from '@/types';
import i18n from '@/i18n';

type GwStatus = 'online' | 'offline' | 'unknown' | 'disabled';
const gwStatus = (gw: Gateway): GwStatus =>
    !gw.enabled ? 'disabled' : gw.connection_status === 'online' ? 'online' : gw.connection_status === 'offline' ? 'offline' : 'unknown';
const STATUS_TONE: Record<GwStatus, StatusTone> = { online: 'good', offline: 'critical', unknown: 'neutral', disabled: 'neutral' };

const lastSeen = (ms: number) => new Date(ms).toLocaleString(i18n.language, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });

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
    const { gateways, isLoading, isError, error, refetch, create, remove, testConnection, update, isUpdating } = useGateways(selectedAreaId);
    // The areas a new gateway can go in: the selected site's, or, with no
    // site selected, all of the organization's, so the dialog is never
    // left with an empty list.
    const { areas: siteAreas } = useAreas(selectedSiteId);
    const { data: allAreas = [] } = useQuery({
        queryKey: ['areas', 'all', selectedOrgId],
        queryFn: () => areasApi.getAll(),
        enabled: !selectedSiteId,
    });
    const areas = selectedSiteId ? siteAreas : allAreas;
    const { isAdmin, user } = useAuthStore();
    const renewablesOn = useOrgModules(selectedOrgId)?.has('renewables') ?? true;

    // The edge boxes of this organization, for the form's "who polls it".
    // Without boxes every gateway is the server's, and the field is not shown.
    const [edgeAgents, setEdgeAgents] = useState<EdgeAgent[]>([]);
    useEffect(() => {
        const orgId = user?.org_id;
        if (!orgId) return;
        edgeAgentsApi.list(orgId)
            .then((r) => setEdgeAgents(r.agents ?? []))
            .catch(() => setEdgeAgents([]));
    }, [user?.org_id]);

    // The form: new (editing null) or a gateway; a fresh dialog each time it opens.
    const [form, setForm] = useState<{ open: boolean; editing: Gateway | null; n: number }>({ open: false, editing: null, n: 0 });
    const openForm = (editing: Gateway | null) => setForm((f) => ({ open: true, editing, n: f.n + 1 }));
    const [discovery, setDiscovery] = useState<DiscoveryTarget | null>(null);
    const [testResult, setTestResult] = useState<{ id: number; success: boolean; message: string } | null>(null);
    const [testing, setTesting] = useState<number | null>(null);
    const [togglingId, setTogglingId] = useState<number | null>(null);

    // ?q= comes from the command palette (Ctrl+K), and follows it while on the page.
    const [searchInput, setSearchInput] = useUrlSearch();
    const searchQuery = useDeferredValue(searchInput);
    const [driverFilter, setDriverFilter] = useState('all');
    const [statusFilter, setStatusFilter] = useState<'all' | GwStatus>('all');

    const filtered = useMemo(() => {
        const q = searchQuery.trim().toLowerCase();
        return gateways.filter((gw) =>
            (driverFilter === 'all' || gw.driver_type === driverFilter)
            && (statusFilter === 'all' || gwStatus(gw) === statusFilter)
            && (!q || gatewayName(gw).toLowerCase().includes(q) || gw.name.toLowerCase().includes(q)
                || `${gw.driver_type} ${driverLabel(gw.driver_type)}`.toLowerCase().includes(q)
                || String(gw.connection_config?.ip_address ?? '').toLowerCase().includes(q)
                || String(gw.connection_config?.endpoint ?? '').toLowerCase().includes(q)
                || String(gw.connection_config?.host ?? '').toLowerCase().includes(q)));
    }, [gateways, searchQuery, driverFilter, statusFilter]);
    const pager = usePagination(filtered, 25);
    const counts = useMemo(() => {
        const c = { online: 0, offline: 0, unknown: 0, disabled: 0 };
        for (const gw of gateways) c[gwStatus(gw)]++;
        return c;
    }, [gateways]);
    const presentDrivers = useMemo(() => DRIVERS.filter((d) => gateways.some((g) => g.driver_type === d.type)), [gateways]);

    const columns = useColumnVisibility('gateways', [
        { id: 'name', label: t('common.name'), locked: true },
        { id: 'area', label: t('common.area') },
        { id: 'driver', label: t('gatewaysPage.col_type') },
        { id: 'config', label: t('gatewaysPage.col_config') },
        { id: 'status', label: t('gatewaysPage.col_status') },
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
            console.error('Failed to toggle gateway enabled state', e);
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
                    { id: 'edit', label: t('common.edit'), primary: !canTest && !scan, onSelect: () => openForm(gw) },
                );
            }
            actions.push({ id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => void handleDelete(gw) });
        }
        return actions;
    };

    if (isLoading) return <PageSkeleton />;
    if (isError) return <ErrorState title={t('coreTables.gw.load_error')} error={error} onRetry={() => void refetch()} />;

    const filtersActive = !!searchInput || driverFilter !== 'all' || statusFilter !== 'all';
    const visibleCols = 1 + ['area', 'driver', 'config', 'status', 'enabled', 'id'].filter(show).length + 1;
    const areaName = (id: number) => areas.find((a) => a.id === id)?.name;
    // Only the states there are: a plant that works has two choices, not five.
    const states = (['online', 'offline', 'unknown', 'disabled'] as const).filter((s) => counts[s] > 0 || statusFilter === s);

    const connection = (gw: Gateway) => {
        if (isCalculated(gw.driver_type)) return <span className="text-muted-foreground">–</span>;
        const { address, detail } = gatewayConnection(gw);
        const more = [detail, isPolled(gw.driver_type) && t('gatewaysPage.cfg_scan', { time: formatScanRate(gw.scan_rate_ms) })].filter(Boolean).join(', ');
        return (
            <div className="min-w-0">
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
                    <Button onClick={() => openForm(null)}>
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
                            <Segmented value={statusFilter} onValueChange={setStatusFilter} label={t('coreTables.gw.filter_status')} className="[&>button]:flex-auto" options={[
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
                                    {isAdmin() && <Button onClick={() => openForm(null)}>{t('coreTables.gw.add_first')}</Button>}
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
                                        <Button onClick={() => openForm(null)}>{t('coreTables.gw.add_first')}</Button>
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
                                const st = gwStatus(gw);
                                return (
                                    <TableRow key={gw.id} className="cursor-pointer" onClick={() => navigate(`/tags?gateway_id=${gw.id}`)}>
                                        <TableCell>
                                            <div>
                                                <Link to={`/tags?gateway_id=${gw.id}`} onClick={(e) => e.stopPropagation()}
                                                    className={cn('font-medium hover:underline', !gw.enabled && 'text-muted-foreground')}>
                                                    <span>{gatewayName(gw)}</span>
                                                </Link>
                                                {/* A card on a phone: protocol and area in one line instead of two rows. */}
                                                <span className="block text-xs text-muted-foreground sm:hidden">
                                                    {[driverLabel(gw.driver_type), areaName(gw.area_id)].filter(Boolean).join(', ')}
                                                </span>
                                            </div>
                                        </TableCell>
                                        {show('area') && <TableCell className="text-muted-foreground max-sm:hidden!">{areaName(gw.area_id) ?? '–'}</TableCell>}
                                        {show('driver') && <TableCell className="max-sm:hidden!">{driverLabel(gw.driver_type)}</TableCell>}
                                        {show('config') && <TableCell>{connection(gw)}</TableCell>}
                                        {show('status') && (
                                            <TableCell>
                                                <div>
                                                    <StatusBadge tone={STATUS_TONE[st]}>{t(`coreTables.gw.status_${st}`)}</StatusBadge>
                                                    {st === 'offline' && !!gw.last_seen && testResult?.id !== gw.id && testing !== gw.id && (
                                                        <p className="mt-0.5 text-xs text-muted-foreground">{t('gatewaysPage.last_seen', { time: lastSeen(gw.last_seen) })}</p>
                                                    )}
                                                    {testing === gw.id && <p role="status" className="mt-0.5 text-xs text-muted-foreground">{t('gatewaysPage.testing')}</p>}
                                                    {testing !== gw.id && testResult?.id === gw.id && (
                                                        <p role="status" className={cn('mt-0.5 max-w-64 text-xs', testResult.success ? 'text-foreground' : 'text-status-critical')}>
                                                            {testResult.message}
                                                        </p>
                                                    )}
                                                </div>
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

            {form.open && (
                <GatewayFormDialog
                    key={form.n}
                    open={form.open}
                    onOpenChange={(open) => setForm((f) => ({ ...f, open }))}
                    editing={form.editing}
                    areas={areas}
                    defaultAreaId={selectedAreaId}
                    edgeAgents={edgeAgents}
                    create={create}
                    update={update}
                />
            )}
            <GatewayDiscoveryDialog target={discovery} onClose={() => setDiscovery(null)} />
        </div>
    );
};

export default GatewaysPage;
