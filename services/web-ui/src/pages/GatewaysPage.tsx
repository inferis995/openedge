import { useDeferredValue, useEffect, useMemo, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
    Cpu as CpuIcon, ListTree, Pencil, Plus, RefreshCw, Rocket, ScanSearch, Tags as TagsIcon, Trash2, Wifi,
} from '@/components/icons';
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
import { StatusBadge } from '@/components/ui/status-badge';
import { RowActions, type RowAction } from '@/components/table/RowActions';
import { GatewayFormDialog } from '@/components/gateways/GatewayFormDialog';
import { GatewayDiscoveryDialog, type DiscoveryTarget } from '@/components/gateways/GatewayDiscoveryDialog';
import {
    DRIVERS, discoveryFor, driverInfo, driverLabel, formatScanRate, gatewayConfigSummary, isPolled,
} from '@/lib/gatewayDrivers';
import type { StatusTone } from '@/lib/status';
import { confirmAction } from '@/lib/confirm';
import type { Gateway } from '@/types';
import i18n from '@/i18n';

type GwStatus = 'online' | 'offline' | 'unknown' | 'disabled';
const gwStatus = (gw: Gateway): GwStatus =>
    !gw.enabled ? 'disabled' : gw.connection_status === 'online' ? 'online' : gw.connection_status === 'offline' ? 'offline' : 'unknown';
const STATUS_TONE: Record<GwStatus, StatusTone> = { online: 'good', offline: 'critical', unknown: 'neutral', disabled: 'neutral' };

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
    const { selectedAreaId, selectedSiteId, selectedOrgId } = useNavigationStore();
    const { gateways, isLoading, isError, error, refetch, create, remove, testConnection, update, isUpdating } = useGateways(selectedAreaId);
    // The areas a new gateway can go in: the selected site's, or — with no
    // site selected — all of the organization's, so the dialog is never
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

    // Le scatole installate per questa organizzazione, per il selettore "Chi lo
    // interroga". Senza scatole ogni gateway è del server e il selettore non
    // compare.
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
            && (!q || gw.name.toLowerCase().includes(q)
                || gw.driver_type.toLowerCase().includes(q)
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
        { id: 'driver', label: t('gatewaysPage.col_type') },
        { id: 'config', label: t('gatewaysPage.col_config') },
        { id: 'status', label: t('gatewaysPage.col_status') },
        { id: 'enabled', label: t('gatewaysPage.enabled') },
        { id: 'id', label: 'ID' },
    ], ['id']);
    const show = columns.isVisible;

    const handleDelete = async (gw: Gateway) => {
        if (await confirmAction({ title: i18n.t('ask.delete_gateway'), description: i18n.t('ask.delete_gateway_desc'), destructive: true })) {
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
            { id: 'tags', label: t('coreTables.gw.open_tags'), icon: TagsIcon, onSelect: () => navigate(`/tags?gateway_id=${gw.id}`) },
        ];
        if (isAdmin()) {
            if (scan) {
                actions.push({ id: 'scan', label: t(DISCOVERY_LABEL[scan]), icon: ScanSearch, primary: true,
                    onSelect: () => setDiscovery({ kind: scan, id: gw.id, name: gw.name }) });
            }
            if (gw.driver_type === 'OPC_UA') {
                actions.push({ id: 'browse', label: t('tagsPage.browse_server'), icon: ListTree, primary: true,
                    onSelect: () => navigate(`/tags?gateway_id=${gw.id}&browse=1`) });
            }
            actions.push(
                { id: 'test', label: t('gatewaysPage.test'), icon: Wifi, primary: canTest, disabled: testing === gw.id, onSelect: () => void handleTest(gw.id) },
                { id: 'edit', label: t('common.edit'), icon: Pencil, primary: !canTest && !scan, onSelect: () => openForm(gw) },
                { id: 'delete', label: t('common.delete'), icon: Trash2, destructive: true, separatorBefore: true, onSelect: () => void handleDelete(gw) },
            );
        }
        return actions;
    };

    if (isLoading) return <PageSkeleton />;
    if (isError) return <ErrorState title={t('coreTables.gw.load_error')} error={error} onRetry={() => void refetch()} />;

    const filtersActive = !!searchInput || driverFilter !== 'all' || statusFilter !== 'all';
    const visibleCols = 1 + ['driver', 'config', 'status', 'enabled', 'id'].filter(show).length + 1;

    return (
        <div className="space-y-4">
            <PageHeader
                title={t('nav.gateways')}
                description={t('gatewaysPage.subtitle')}
                secondaryActions={isAdmin() && (
                    <Button variant="outline" asChild className="gap-2">
                        <Link to="/setup"><Rocket size={16} aria-hidden /> {t('plantWizard.cta')}</Link>
                    </Button>
                )}
                actions={isAdmin() && (
                    <Button className="gap-2" onClick={() => openForm(null)}>
                        <Plus size={16} aria-hidden /> {t('gatewaysPage.add')}
                    </Button>
                )}
            />

            {gateways.length > 0 && (
                <DataTableToolbar
                    search={searchInput}
                    onSearch={setSearchInput}
                    searchPlaceholder={t('gatewaysPage.search_placeholder')}
                    filters={<>
                        <Select value={driverFilter} onValueChange={setDriverFilter}>
                            <SelectTrigger className="h-9 w-[180px]" aria-label={t('coreTables.gw.filter_driver')}>
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                                <SelectItem value="all">{t('coreTables.gw.all_drivers')}</SelectItem>
                                {presentDrivers.map((d) => <SelectItem key={d.type} value={d.type}>{d.label}</SelectItem>)}
                            </SelectContent>
                        </Select>
                        <Select value={statusFilter} onValueChange={(v) => setStatusFilter(v as 'all' | GwStatus)}>
                            <SelectTrigger className="h-9 w-[170px]" aria-label={t('coreTables.gw.filter_status')}>
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                                <SelectItem value="all">{t('coreTables.gw.all_status', { count: gateways.length })}</SelectItem>
                                {(['online', 'offline', 'unknown', 'disabled'] as const).map((s) => (
                                    <SelectItem key={s} value={s}>{t(`coreTables.gw.status_${s}`)} ({counts[s]})</SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                        {filtersActive && (
                            <Button variant="ghost" size="sm" onClick={() => { setSearchInput(''); setDriverFilter('all'); setStatusFilter('all'); }}>
                                {t('tagsPage.clear_filters')}
                            </Button>
                        )}
                    </>}
                    actions={<ColumnVisibilityMenu {...columns} />}
                />
            )}

            <div className="overflow-x-auto rounded-lg border bg-card">
                <Table>
                    {gateways.length > 0 && (
                        <TableHeader>
                            <TableRow>
                                {show('id') && <TableHead className="w-[60px]">ID</TableHead>}
                                <TableHead>{t('common.name')}</TableHead>
                                {show('driver') && <TableHead>{t('gatewaysPage.col_type')}</TableHead>}
                                {show('config') && <TableHead className="hidden md:table-cell">{t('gatewaysPage.col_config')}</TableHead>}
                                {show('status') && <TableHead>{t('gatewaysPage.col_status')}</TableHead>}
                                {show('enabled') && <TableHead>{t('gatewaysPage.enabled')}</TableHead>}
                                <TableHead className="text-right"><span className="sr-only">{t('common.actions')}</span></TableHead>
                            </TableRow>
                        </TableHeader>
                    )}
                    <TableBody>
                        {filtered.length === 0 ? (
                            <TableRow className="hover:bg-transparent">
                                <TableCell colSpan={visibleCols}>
                                    {gateways.length === 0 ? (
                                        <EmptyState
                                            icon={CpuIcon}
                                            title={t('empty.gateways_title')}
                                            description={t('coreTables.gw.empty_desc')}
                                            action={isAdmin() ? (
                                                <div className="flex flex-wrap justify-center gap-2">
                                                    {areas.length > 0 ? (
                                                        <Button className="gap-2" onClick={() => openForm(null)}>
                                                            <Plus size={16} aria-hidden /> {t('coreTables.gw.add_first')}
                                                        </Button>
                                                    ) : (
                                                        <Button variant="outline" onClick={() => navigate('/areas')}>{t('empty.go_areas')}</Button>
                                                    )}
                                                    <Button variant={areas.length > 0 ? 'outline' : 'default'} asChild className="gap-2">
                                                        <Link to="/setup"><Rocket size={16} aria-hidden /> {t('plantWizard.cta')}</Link>
                                                    </Button>
                                                </div>
                                            ) : undefined}
                                        />
                                    ) : (
                                        <p className="flex h-16 items-center justify-center text-muted-foreground">{t('empty.no_match')}</p>
                                    )}
                                </TableCell>
                            </TableRow>
                        ) : (
                            pager.visible.map((gw) => {
                                const st = gwStatus(gw);
                                return (
                                    <TableRow key={gw.id} className="cursor-pointer hover:bg-muted/50"
                                        onClick={() => navigate(`/tags?gateway_id=${gw.id}`)}>
                                        {show('id') && <TableCell className="tabular-nums text-muted-foreground">{gw.id}</TableCell>}
                                        <TableCell className="font-medium">
                                            <span className={gw.enabled ? '' : 'text-muted-foreground'}>{gw.name}</span>
                                            {/* On a phone the connection column is hidden: its gist under the name. */}
                                            <span className="block text-xs font-normal text-muted-foreground md:hidden">
                                                {driverLabel(gw.driver_type)}
                                            </span>
                                        </TableCell>
                                        {show('driver') && <TableCell className="text-sm">{driverLabel(gw.driver_type)}</TableCell>}
                                        {show('config') && (
                                            <TableCell className="hidden text-xs text-muted-foreground md:table-cell">
                                                <span className="font-mono">{gatewayConfigSummary(gw, {
                                                    noEndpoint: t('gatewaysPage.cfg_no_endpoint'),
                                                    internalBroker: t('gatewaysPage.cfg_internal_broker'),
                                                    modbus: (port, slave) => t('gatewaysPage.cfg_modbus', { port, slave }),
                                                })}</span>
                                                {isPolled(gw.driver_type) && (
                                                    <span className="block">{t('gatewaysPage.cfg_scan')} {formatScanRate(gw.scan_rate_ms)}</span>
                                                )}
                                            </TableCell>
                                        )}
                                        {show('status') && (
                                            <TableCell>
                                                <StatusBadge tone={STATUS_TONE[st]} pulse={st === 'offline'}>{t(`coreTables.gw.status_${st}`)}</StatusBadge>
                                                {testResult?.id === gw.id && (
                                                    <p role="status" className={`mt-1 max-w-56 text-xs ${testResult.success ? 'text-status-good' : 'text-status-critical'}`}>
                                                        {testResult.message}
                                                    </p>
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
                                                        aria-label={t('coreTables.gw.toggle_enabled', { name: gw.name })}
                                                    />
                                                    {togglingId === gw.id && <RefreshCw size={16} className="animate-spin text-muted-foreground" aria-hidden />}
                                                </div>
                                            </TableCell>
                                        )}
                                        <TableCell className="text-right">
                                            <RowActions label={gw.name} actions={rowActions(gw)} />
                                        </TableCell>
                                    </TableRow>
                                );
                            })
                        )}
                    </TableBody>
                </Table>
            </div>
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
