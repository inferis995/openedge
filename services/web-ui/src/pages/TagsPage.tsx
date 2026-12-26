import { useState, useMemo, useEffect, useDeferredValue } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import {
    ArrowDown, ArrowUp, Download, History, ListTree, Pencil, Plus, Search, Settings2, Tags as TagsIcon, Trash2, Upload, WifiOff, X,
} from '@/components/icons';
import { useTags } from '@/hooks/useTags';
import { tagsApi } from '@/api/tags';
import { alarmsApi } from '@/api/alarms';
import { useGateways } from '@/hooks/useGateways';
import { useRealtime } from '@/hooks/useRealtime';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { useOrgModules } from '@/hooks/useOrgModules';
import { useAuthStore } from '@/stores/useAuthStore';
import { useStaleData, getDataStatus } from '@/hooks/useStaleData';
import { useUrlSearch } from '@/hooks/useUrlSearch';
import { useColumnVisibility, usePagination } from '@/hooks/useDataTable';
import { confirmAction } from '@/lib/confirm';
import { saveBlob } from '@/lib/download';
import { showApiError } from '@/lib/api-error-handler';
import { DRIVERS } from '@/lib/gatewayDrivers';
import { DEFAULT_MAX_INTERVAL_S } from '@/lib/storageSettings';
import i18n from '@/i18n';
import { Alert } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Segmented, SearchInput, Toolbar } from '@/components/ui/filters';
import { MoreActions } from '@/components/ui/more-actions';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Skeleton } from '@/components/ui/skeleton';
import { EmptyState } from '@/components/ui/empty-state';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState } from '@/components/ui/page-state';
import { ColumnVisibilityMenu, DataTablePagination } from '@/components/ui/data-table';
import type { RowAction } from '@/components/table/RowActions';
import { useTagStorage } from '@/components/storage/useStorage';
import TagImportDialog from '@/components/tags/TagImportDialog';
import { GatewayPickDialog } from '@/components/tags/page/GatewayPickDialog';
import { TagFormDialog } from '@/components/tags/page/TagFormDialog';
import { TagList, type TagRowData } from '@/components/tags/page/TagList';
import { OpcUaBrowseDialog } from '@/components/tags/page/OpcUaBrowseDialog';
import { TagWriteDialog, type WriteTarget } from '@/components/tags/page/TagWriteDialog';
import { HistoryChart } from '@/components/trend/HistoryChart';
import {
    filterAndSortTags, type CurrentValue, type TagSortField, type TagState, type TagStatusFilter,
} from '@/components/tags/page/tagRows';
import { cn } from '@/lib/utils';
import type { CreateTagDto, Tag } from '@/types';

type SheetFormat = 'xlsx' | 'csv' | 'txt';
/** What the user asked for before saying on which gateway. */
type Pending = { kind: 'new' } | { kind: 'import' } | { kind: 'export'; format: SheetFormat };

/** The gateway the platform keeps the calculated tags on: not a device, nothing is added to it here. */
const CALCULATED = 'CALCULATED';

const TagsPage = () => {
    const { t: tr } = useTranslation();
    const queryClient = useQueryClient();
    // How often, at least, the installation stores a tag that has no interval of its own.
    const { data: storage } = useTagStorage(null);
    const [searchParams] = useSearchParams();
    const gatewayIdParam = searchParams.get('gateway_id');
    const [selectedGatewayId, setSelectedGatewayId] = useState<string>(gatewayIdParam || 'all');
    // ?q= comes from the command palette (Ctrl+K), and follows it while on the page.
    const [searchInput, setSearchInput] = useUrlSearch();
    const searchQuery = useDeferredValue(searchInput);
    const [filterDriverType, setFilterDriverType] = useState('all');
    // A status chip narrows the table to those tags.
    const [statusFilter, setStatusFilter] = useState<TagStatusFilter>('all');
    const [sortField, setSortField] = useState<TagSortField | null>(null);
    const [sortDir, setSortDir] = useState<'asc' | 'desc'>('asc');
    const { selectedOrgId } = useNavigationStore();
    // The Forecast tab, unless the organization switched forecasts off.
    const orgModules = useOrgModules(selectedOrgId);
    const forecastAvailable = !orgModules || orgModules.has('forecast');
    const { isAdmin, user } = useAuthStore();
    // As the server has it: administrators add, import and change tags; a
    // user with the export flag also exports them.
    const admin = isAdmin();
    const canExport = admin || user?.permissions?.can_export_config === true;

    // Follow ?gateway_id= when it changes (a link from another page).
    // Adjusted during render rather than in an effect.
    const [seenGatewayParam, setSeenGatewayParam] = useState(gatewayIdParam);
    if (gatewayIdParam !== seenGatewayParam) {
        setSeenGatewayParam(gatewayIdParam);
        if (gatewayIdParam) setSelectedGatewayId(gatewayIdParam);
    }

    const { gateways } = useGateways(); // Get all gateways for filter

    // Gateways by id, for the name next to each tag and the device status.
    const gatewayMap = useMemo(() => new Map(gateways.map((g) => [g.id, g])), [gateways]);
    const devices = useMemo(() => gateways.filter((g) => (g.driver_type as string) !== CALCULATED), [gateways]);
    const gatewayLabel = (g?: { name: string; driver_type: string }) => (g?.driver_type === CALCULATED ? tr('tagsPage.calculated') : g?.name);

    const gatewayPicked = !!selectedGatewayId && selectedGatewayId !== 'all';
    const { tags, isLoading, isError, error, refetch, create, remove, update } = useTags(
        gatewayPicked ? parseInt(selectedGatewayId) : undefined,
    );

    // The tag form: new, edited, or prefilled from the OPC UA browser; a fresh dialog each time.
    const [form, setForm] = useState<{ open: boolean; editing: Tag | null; gatewayId: string; prefill?: Partial<CreateTagDto>; n: number }>({ open: false, editing: null, gatewayId: '', n: 0 });
    const openForm = (editing: Tag | null, gatewayId: string, prefill?: Partial<CreateTagDto>) => setForm((f) => ({ open: true, editing, gatewayId, prefill, n: f.n + 1 }));
    const [writeTarget, setWriteTarget] = useState<WriteTarget | null>(null);
    // Tag whose history the operator opened (shared chart).
    const [historyTag, setHistoryTag] = useState<{ id: number; alias: string } | null>(null);
    // ?browse=1 (the gateways page's "Sfoglia server"): the OPC UA browser open on arrival.
    const [isBrowseOpen, setIsBrowseOpen] = useState(() => searchParams.get('browse') === '1');
    // The gateway tags are being imported to, and the action waiting for one.
    const [importFor, setImportFor] = useState<string | null>(null);
    const [pending, setPending] = useState<Pending | null>(null);

    // Active alarms and alarm definitions per tag.
    const [activeAlarms, setActiveAlarms] = useState<Record<number, boolean>>({});
    const [alarmDefsCount, setAlarmDefsCount] = useState<Record<number, number>>({});
    const [alarmRefreshKey, setAlarmRefreshKey] = useState(0);

    // Batch selection.
    const [selectedTagIds, setSelectedTagIds] = useState<number[]>([]);

    // Export: Excel and CSV carry every column; the declaration text is what
    // TIA Portal and Codesys read back.
    const handleExport = async (format: SheetFormat, gateway: string) => {
        const gatewayId = parseInt(gateway);
        try {
            if (format === 'txt') {
                const content = await tagsApi.exportTags(gatewayId);
                saveBlob(new Blob([content], { type: 'text/plain' }), `tags_gateway_${gateway}.txt`);
            } else {
                const lang = i18n.language?.startsWith('it') ? 'it' : 'en';
                const { blob, filename } = await tagsApi.downloadSheet(gatewayId, format, lang);
                saveBlob(blob, filename);
            }
        } catch (err) {
            showApiError(err, i18n.t('tags.export_failed'));
        }
    };

    const run = (action: Pending, gatewayId: string) => {
        setPending(null);
        // The list was on the calculated tags: follow the gateway chosen instead.
        if (gatewayPicked) setSelectedGatewayId(gatewayId);
        if (action.kind === 'new') openForm(null, gatewayId);
        else if (action.kind === 'import') setImportFor(gatewayId);
        else void handleExport(action.format, gatewayId);
    };
    /** On the gateway the list is filtered by; with all of them shown, asks which. */
    const start = (action: Pending) => {
        const picked = gatewayPicked && (action.kind === 'export' || devices.some((g) => String(g.id) === selectedGatewayId));
        if (picked) run(action, selectedGatewayId);
        else setPending(action);
    };

    // Active alarms + alarm definition counts, every 15 s.
    useEffect(() => {
        const fetchAlarmData = async () => {
            try {
                const activeList = await alarmsApi.getActiveAlarms();
                const activeMap: Record<number, boolean> = {};
                (activeList || []).forEach((a) => { activeMap[a.tag_id] = true; });
                setActiveAlarms(activeMap);
            } catch (err) {
                console.error('Failed to fetch active alarms:', err);
            }
            if (selectedGatewayId && selectedGatewayId !== 'all') {
                try {
                    const counts = await alarmsApi.getGatewayAlarmCounts(Number(selectedGatewayId));
                    setAlarmDefsCount(counts || {});
                } catch (err) {
                    console.error('Failed to fetch alarm counts:', err);
                }
            } else if (selectedGatewayId === 'all') {
                try {
                    const counts = await alarmsApi.getAllAlarmCounts();
                    setAlarmDefsCount(counts || {});
                } catch (err) {
                    console.error('Failed to fetch all alarm counts:', err);
                }
            }
        };

        if (tags.length > 0) {
            fetchAlarmData();
            const interval = setInterval(fetchAlarmData, 15000);
            return () => clearInterval(interval);
        }
    }, [tags, selectedGatewayId, alarmRefreshKey]);

    const refreshAlarmData = () => setAlarmRefreshKey(k => k + 1);

    const selectedGatewayDriverType = useMemo(() => {
        if (!gatewayPicked) return null;
        return gateways.find(g => g.id.toString() === selectedGatewayId)?.driver_type;
    }, [gatewayPicked, selectedGatewayId, gateways]);

    // Values read once per tag list, then overlaid with the live updates.
    const [fetchedValues, setFetchedValues] = useState<Map<number, CurrentValue>>(new Map());
    const [firstRead, setFirstRead] = useState(false);
    const { values: realtimeValues, connected: realtimeConnected } = useRealtime(selectedOrgId || undefined);
    // Said only when it lasts: the socket needs a moment to open at every visit.
    const [notLive, setNotLive] = useState(false);
    useEffect(() => {
        if (realtimeConnected) return;
        const id = setTimeout(() => setNotLive(true), 5000);
        return () => { clearTimeout(id); setNotLive(false); };
    }, [realtimeConnected]);
    // Device status from Sparkplug B BIRTH/DEATH.
    const { isDeviceOnline } = useStaleData();

    const currentValues = useMemo(() => {
        if (realtimeValues.size === 0) return fetchedValues;
        const next = new Map(fetchedValues);
        realtimeValues.forEach((val, id) => next.set(id, val));
        return next;
    }, [fetchedValues, realtimeValues]);
    // First values batch arrived: until then every value cell renders the
    // same skeleton, so rows never visibly jump when data lands.
    const valuesReady = firstRead || fetchedValues.size > 0 || realtimeValues.size > 0;

    // One state per tag, the most urgent first: in alarm, its device offline,
    // a value that is not current, good, or nothing heard yet.
    const tagState = (t: Tag, cv?: CurrentValue): TagState => {
        if (activeAlarms[t.id]) return 'alarm';
        if (!cv) return 'never';
        const online = isDeviceOnline(gatewayMap.get(t.gateway_id)?.name);
        if (online === false) return 'offline';
        return getDataStatus(cv.quality, online) === 'good' ? 'ok' : 'stale';
    };

    const openWrite = (t: Tag) => {
        const bacnet = gateways.find(g => g.id === t.gateway_id)?.driver_type === 'BACNET_IP';
        setWriteTarget({ id: t.id, alias: t.alias || '', dataType: t.data_type, currentValue: currentValues.get(t.id)?.value, tag: t, bacnet });
    };

    const handleDelete = async (id: number) => {
        if (await confirmAction({ title: i18n.t('ask.delete_tag'), description: i18n.t('ask.delete_tag_desc'), destructive: true })) {
            await remove(id);
        }
    };

    const toggleSelect = (id: number) => {
        setSelectedTagIds(prev => prev.includes(id) ? prev.filter(p => p !== id) : [...prev, id]);
    };

    const handleBatchDelete = async () => {
        if (!(await confirmAction({ title: i18n.t('ask.delete_tags', { count: selectedTagIds.length }), description: i18n.t('ask.delete_tag_desc'), destructive: true }))) return;
        // All deletions in parallel for an instant update.
        await Promise.all(selectedTagIds.map(id => remove(id)));
        setSelectedTagIds([]);
    };

    const handleSort = (field: TagSortField) => {
        if (sortField === field) {
            setSortDir(d => d === 'asc' ? 'desc' : 'asc');
        } else {
            setSortField(field);
            setSortDir('asc');
        }
    };

    // Initial values: one batch call for the whole organization, then the
    // WebSocket (useRealtime) keeps them current.
    useEffect(() => {
        const fetchInitialValues = async () => {
            if (!tags || tags.length === 0) return;
            const newValues = new Map<number, CurrentValue>();
            try {
                const shadows = await tagsApi.getShadowBatch();
                shadows.forEach((s) => {
                    // Never read: the server answers with no value and no time.
                    if (s.value == null && !s.ts) return;
                    newValues.set(s.tag_id, { value: s.value, timestamp: s.ts, quality: s.quality });
                });
            } catch {
                // Fall back to per-tag fetch (slow) so old servers still work.
                await Promise.allSettled(
                    tags.map(async (tag) => {
                        try {
                            newValues.set(tag.id, await tagsApi.getCurrentValue(tag.id));
                        } catch {
                            // No value in Redis yet.
                        }
                    }),
                );
            }
            if (newValues.size > 0) {
                setFetchedValues(prev => {
                    const merged = new Map(prev);
                    newValues.forEach((v, k) => merged.set(k, v));
                    return merged;
                });
            }
            setFirstRead(true);
        };
        fetchInitialValues();
    }, [tags]);

    // Clear the values read for the previous gateway when it changes.
    const [valuesForGateway, setValuesForGateway] = useState(selectedGatewayId);
    if (valuesForGateway !== selectedGatewayId) {
        setValuesForGateway(selectedGatewayId);
        setFetchedValues(new Map());
        setFirstRead(false);
    }

    // Without the memo every live value update would re-filter and re-sort
    // the whole tag list.
    const filteredTags = useMemo(
        () => filterAndSortTags(tags, gateways, filterDriverType, searchQuery, sortField, sortDir),
        [tags, searchQuery, filterDriverType, gateways, sortField, sortDir],
    );
    // What each tag's current value says: valid now, not valid, or nothing yet.
    const statusById = useMemo(() => {
        const m = new Map<number, 'fresh' | 'stale' | 'never'>();
        for (const t of filteredTags) {
            const v = currentValues.get(t.id);
            m.set(t.id, !v ? 'stale' : v.quality === 0 ? 'fresh' : 'stale');
        }
        return m;
    }, [filteredTags, currentValues]);
    const statusCounts = useMemo(() => {
        const c = { fresh: 0, stale: 0, never: 0, alarm: 0, configured: 0 };
        for (const t of filteredTags) {
            c[statusById.get(t.id) ?? 'never']++;
            if (activeAlarms[t.id]) c.alarm++;
            if (alarmDefsCount[t.id] > 0) c.configured++;
        }
        return c;
    }, [filteredTags, statusById, activeAlarms, alarmDefsCount]);
    const tagsList = statusFilter === 'all' ? filteredTags : filteredTags.filter(t =>
        statusFilter === 'alarm' ? !!activeAlarms[t.id]
            : statusFilter === 'configured' ? alarmDefsCount[t.id] > 0
                : statusById.get(t.id) === statusFilter);
    const pager = usePagination(tagsList, 50);
    // The form checks a new address against the tags of its own gateway only.
    const formTags = useMemo(() => tags.filter((t) => String(t.gateway_id) === form.gatewayId), [tags, form.gatewayId]);

    const handleSelectAll = () => {
        setSelectedTagIds(selectedTagIds.length === tagsList.length ? [] : tagsList.map(t => t.id));
    };

    const handleMoveSingle = async (id: number, direction: 'up' | 'down') => {
        const index = tagsList.findIndex(t => t.id === id);
        if (index === -1) return;
        const newIndex = direction === 'up' ? index - 1 : index + 1;
        if (newIndex < 0 || newIndex >= tagsList.length) return;
        const newList = [...tagsList];
        const [item] = newList.splice(index, 1);
        newList.splice(newIndex, 0, item);
        try {
            await tagsApi.reorder(newList.map(t => t.id));
            await queryClient.invalidateQueries({ queryKey: ['tags'] });
        } catch (err) {
            console.error('Failed to reorder tag', err);
            toast.error(i18n.t('tags.reorder_failed'));
        }
    };

    const columns = useColumnVisibility('tags', [
        { id: 'tag', label: tr('tagsPage.col_tag'), locked: true },
        { id: 'value', label: tr('tagsPage.col_value') },
        { id: 'state', label: tr('tagsPage.col_state') },
        { id: 'updated', label: tr('tagsPage.col_updated') },
        { id: 'gateway', label: tr('tagsPage.col_gateway') },
        { id: 'address', label: tr('tagsPage.col_address') },
        { id: 'type', label: tr('tagsPage.col_type') },
        { id: 'history', label: tr('tagsPage.col_history') },
        { id: 'alarms', label: tr('tagsPage.col_alarms') },
    ], ['type', 'history']);

    const rows: TagRowData[] = pager.visible.map((tag) => {
        const value = currentValues.get(tag.id);
        return {
            tag,
            name: tag.alias || tag.code || `#${tag.id}`,
            gateway: gatewayLabel(gatewayMap.get(tag.gateway_id)),
            value,
            state: tagState(tag, value),
            alarmRules: alarmDefsCount[tag.id] ?? 0,
            selected: selectedTagIds.includes(tag.id),
        };
    });

    const openHistory = (row: TagRowData) => setHistoryTag({ id: row.tag.id, alias: row.name });
    const rowActions = (row: TagRowData): RowAction[] => {
        const { tag } = row;
        const actions: RowAction[] = [
            { id: 'history', label: tr('tagsPage.view_history'), icon: History, onSelect: () => openHistory(row) },
        ];
        if (admin) {
            actions.push(
                { id: 'write', label: tr('tagsPage.write_value'), icon: Pencil, onSelect: () => openWrite(tag) },
                { id: 'configure', label: tr('tagsPage.configure'), icon: Settings2, onSelect: () => openForm(tag, String(tag.gateway_id)) },
                { id: 'up', label: tr('tagsPage.move_up'), icon: ArrowUp, separatorBefore: true, disabled: tagsList[0]?.id === tag.id, onSelect: () => void handleMoveSingle(tag.id, 'up') },
                { id: 'down', label: tr('tagsPage.move_down'), icon: ArrowDown, disabled: tagsList[tagsList.length - 1]?.id === tag.id, onSelect: () => void handleMoveSingle(tag.id, 'down') },
                { id: 'delete', label: tr('common.delete'), icon: Trash2, destructive: true, separatorBefore: true, onSelect: () => void handleDelete(tag.id) },
            );
        }
        return actions;
    };

    const filtersActive = !!searchInput || selectedGatewayId !== 'all' || filterDriverType !== 'all' || statusFilter !== 'all';
    const clearFilters = () => { setSearchInput(''); setSelectedGatewayId('all'); setFilterDriverType('all'); setStatusFilter('all'); };

    // Only the kinds of gateway there are: the others would leave an empty list.
    const driverOptions = [
        ...DRIVERS.filter((d) => gateways.some((g) => g.driver_type === d.type)).map((d) => ({ value: d.type as string, label: d.label })),
        ...(gateways.length > devices.length ? [{ value: CALCULATED, label: tr('tagsPage.calculated') }] : []),
    ];
    const gatewayOptions = gateways.filter((g) => (g.driver_type as string) !== CALCULATED || String(g.id) === selectedGatewayId);

    const statusOptions = ([
        ['all', filteredTags.length, ''],
        ['alarm', statusCounts.alarm, 'text-status-critical'],
        ['stale', statusCounts.stale, 'text-status-warning'],
        ['fresh', statusCounts.fresh, ''],
        ['configured', statusCounts.configured, ''],
    ] as const).map(([value, n, tone]) => ({
        value,
        title: value === 'all' ? undefined : tr(`tagsPage.stat_${value}_hint`),
        label: (
            <>
                {value === 'all' ? tr('tagsPage.filter_all') : tr(`tagsPage.chip_${value}`)}
                <span className={cn('font-semibold', statusFilter !== value && n > 0 && tone)}>{n}</span>
            </>
        ),
    }));

    const nothingYet = tags.length === 0 && !searchInput && filterDriverType === 'all' && statusFilter === 'all';
    const body = isLoading ? (
        <div className="divide-y" aria-busy="true">
            <span className="sr-only">{tr('common.loading')}</span>
            {Array.from({ length: 10 }).map((_, i) => (
                <div key={i} className="flex h-11 items-center gap-6 px-4"><Skeleton className="h-4 w-1/3" /><Skeleton className="ml-auto h-4 w-20" /><Skeleton className="h-4 w-24" /></div>
            ))}
        </div>
    ) : nothingYet ? (
        <EmptyState
            icon={TagsIcon}
            title={tr('empty.tags_title')}
            description={gateways.length === 0 ? tr('coreTables.tags.empty_no_gateway') : tr('tagsPage.empty_desc')}
            action={!admin ? undefined : devices.length === 0 ? (
                <Button asChild><Link to="/gateways">{tr('coreTables.tags.go_gateways')}</Link></Button>
            ) : (
                <div className="flex flex-wrap justify-center gap-2">
                    <Button onClick={() => start({ kind: 'new' })}><Plus size={16} aria-hidden /> {tr('tagsPage.add')}</Button>
                    <Button variant="outline" onClick={() => start({ kind: 'import' })}>{tr('coreTables.tags.import_first')}</Button>
                </div>
            )}
        />
    ) : tagsList.length === 0 ? (
        <EmptyState icon={Search} title={tr('tagsPage.no_match_title')} description={tr('tagsPage.no_match_desc')}
            action={<Button variant="outline" onClick={clearFilters}>{tr('tagsPage.clear_filters')}</Button>} />
    ) : (
        <TagList
            rows={rows}
            valuesReady={valuesReady}
            show={columns.isVisible}
            defaultMaxS={storage?.default_max_interval_s ?? DEFAULT_MAX_INTERVAL_S}
            selectable={admin}
            allSelected={selectedTagIds.length === tagsList.length}
            onSelectAll={handleSelectAll}
            onSelect={toggleSelect}
            sort={{ field: sortField, dir: sortDir }}
            onSort={handleSort}
            actions={rowActions}
            onHistory={openHistory}
        />
    );

    const formGateway = form.open ? gatewayMap.get(Number(form.gatewayId)) : undefined;

    return (
        <div className="space-y-4">
            <PageHeader
                title={tr('tagsPage.title')}
                description={tr('tagsPage.subtitle')}
                secondaryActions={<>
                    {admin && selectedGatewayDriverType === 'OPC_UA' && (
                        <Button variant="outline" onClick={() => setIsBrowseOpen(true)}>
                            <ListTree size={16} aria-hidden /> {tr('tagsPage.browse_server')}
                        </Button>
                    )}
                    {admin && (
                        <Button variant="outline" onClick={() => start({ kind: 'import' })}>
                            <Upload size={16} aria-hidden /> {tr('common.import')}
                        </Button>
                    )}
                    {canExport && (
                        <MoreActions actions={(['xlsx', 'csv', 'txt'] as const).map((format) => ({
                            id: format, label: tr(`tagsPage.export_${format}`), icon: Download, onSelect: () => start({ kind: 'export', format }),
                        }))} />
                    )}
                </>}
                actions={admin && (
                    <Button onClick={() => start({ kind: 'new' })}>
                        <Plus size={16} aria-hidden /> {tr('tagsPage.add')}
                    </Button>
                )}
            />

            {notLive && !isError && (
                // Without this the table kept rendering the last values as good
                // after the socket dropped.
                <Alert variant="warning"><WifiOff aria-hidden /><p>{tr('tagsPage.live_disconnected')}</p></Alert>
            )}

            {isError ? <ErrorState title={tr('coreTables.tags.load_error')} error={error} onRetry={() => void refetch()} /> : (
                <div className="@container overflow-hidden rounded-lg border bg-card">
                    <div className="space-y-2 border-b px-4 py-3 max-sm:px-3">
                        <Toolbar>
                            <SearchInput value={searchInput} onValueChange={setSearchInput} placeholder={tr('tagsPage.search_placeholder')} className="sm:w-72" />
                            <Select value={selectedGatewayId} onValueChange={setSelectedGatewayId}>
                                <SelectTrigger className="min-w-0 flex-1 basis-32 sm:w-52 sm:flex-none sm:basis-auto" aria-label={tr('tagsPage.filter_gateway')}>
                                    <SelectValue placeholder={tr('tagsPage.filter_gateway')} />
                                </SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="all">{tr('tagsPage.all_gateways')}</SelectItem>
                                    {gatewayOptions.map((gw) => <SelectItem key={gw.id} value={gw.id.toString()}>{gatewayLabel(gw)}</SelectItem>)}
                                </SelectContent>
                            </Select>
                            <Select value={filterDriverType} onValueChange={setFilterDriverType}>
                                <SelectTrigger className="min-w-0 flex-1 basis-32 sm:w-48 sm:flex-none sm:basis-auto" aria-label={tr('tagsPage.all_drivers')}>
                                    <SelectValue placeholder={tr('tagsPage.all_drivers')} />
                                </SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="all">{tr('tagsPage.all_drivers')}</SelectItem>
                                    {driverOptions.map((d) => <SelectItem key={d.value} value={d.value}>{d.label}</SelectItem>)}
                                </SelectContent>
                            </Select>
                            <div className="ml-auto hidden @min-[45rem]:block"><ColumnVisibilityMenu {...columns} /></div>
                        </Toolbar>
                        <Toolbar>
                            <Segmented<TagStatusFilter> label={tr('tagsPage.filter_status')} value={statusFilter} onValueChange={setStatusFilter} options={statusOptions}
                                // Each as wide as its words: in equal parts the long ones run over their neighbours.
                                className="[&>button]:flex-none" />
                            {filtersActive && tagsList.length > 0 && (
                                <Button variant="ghost" onClick={clearFilters}><X size={16} aria-hidden /> {tr('tagsPage.clear_filters')}</Button>
                            )}
                        </Toolbar>
                    </div>

                    {selectedTagIds.length > 0 && (
                        <div role="region" aria-label={tr('coreTables.tags.bulk')} className="flex flex-wrap items-center gap-2 border-b bg-primary/8 px-4 py-2">
                            <span className="text-sm font-medium">{tr('tagsPage.selected', { count: selectedTagIds.length })}</span>
                            <Button variant="outline" size="sm" onClick={() => void handleBatchDelete()} className="ml-2 text-destructive hover:text-destructive">
                                {tr('tagsPage.delete_selected')}
                            </Button>
                            <Button variant="ghost" size="sm" onClick={() => setSelectedTagIds([])}>{tr('coreTables.tags.clear_selection')}</Button>
                        </div>
                    )}

                    {body}
                    {!isLoading && pager.total > pager.pageSize && <div className="border-t px-3"><DataTablePagination {...pager} /></div>}
                </div>
            )}

            {pending && (
                <GatewayPickDialog
                    title={tr(pending.kind === 'new' ? 'tagsPage.create_title' : pending.kind === 'import' ? 'tagImport.title' : 'tagsPage.export_title')}
                    gateways={devices}
                    onPick={(id) => run(pending, id)}
                    onClose={() => setPending(null)}
                />
            )}
            {importFor && (
                <TagImportDialog
                    open
                    onOpenChange={(open) => { if (!open) setImportFor(null); }}
                    gatewayId={parseInt(importFor)}
                    driverType={gatewayMap.get(Number(importFor))?.driver_type}
                />
            )}
            {form.open && (
                <TagFormDialog
                    key={form.n}
                    open={form.open}
                    onOpenChange={(open) => setForm((f) => ({ ...f, open }))}
                    editing={form.editing}
                    prefill={form.prefill}
                    selectedGatewayId={form.gatewayId}
                    selectedGatewayDriverType={formGateway?.driver_type}
                    gatewayName={gatewayLabel(formGateway)}
                    tags={formTags}
                    forecastAvailable={forecastAvailable}
                    create={create}
                    update={update}
                    onAlarmsSaved={refreshAlarmData}
                />
            )}
            {isBrowseOpen && gatewayPicked && selectedGatewayDriverType === 'OPC_UA' && (
                <OpcUaBrowseDialog
                    open
                    onOpenChange={setIsBrowseOpen}
                    gatewayId={parseInt(selectedGatewayId)}
                    onPick={(prefill) => { setIsBrowseOpen(false); openForm(null, selectedGatewayId, prefill); }}
                />
            )}
            {writeTarget && <TagWriteDialog key={writeTarget.id} target={writeTarget} onClose={() => setWriteTarget(null)} />}
            {/* Shared history chart: same view as I3X and the map. */}
            <Dialog open={historyTag !== null} onOpenChange={(open) => { if (!open) setHistoryTag(null); }}>
                <DialogContent className="max-w-3xl">
                    <DialogHeader>
                        <DialogTitle>{historyTag?.alias}</DialogTitle>
                    </DialogHeader>
                    {historyTag && <HistoryChart tagId={historyTag.id} name={historyTag.alias} height={280} />}
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default TagsPage;
