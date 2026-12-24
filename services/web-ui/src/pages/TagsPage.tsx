import { useState, useMemo, useEffect, useDeferredValue } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import {
    ArrowDown, ArrowUp, Bell, Database, Download, FileSpreadsheet, History, Pencil, Plus, Settings2, Tags as TagsIcon,
    Trash2, Upload, WifiOff, X,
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
import { timeAgo } from '@/lib/relativeTime';
import { confirmAction } from '@/lib/confirm';
import { saveBlob } from '@/lib/download';
import { showApiError } from '@/lib/api-error-handler';
import { DRIVERS } from '@/lib/gatewayDrivers';
import i18n from '@/i18n';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { EmptyState } from '@/components/ui/empty-state';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { ColumnVisibilityMenu, DataTablePagination, DataTableToolbar } from '@/components/ui/data-table';
import { RowActions, type RowAction } from '@/components/table/RowActions';
import TagHistoryChart from '@/components/TagHistoryChart';
import TagImportDialog from '@/components/tags/TagImportDialog';
import { TagFormDialog } from '@/components/tags/page/TagFormDialog';
import { OpcUaBrowseDialog } from '@/components/tags/page/OpcUaBrowseDialog';
import { TagWriteDialog, type WriteTarget } from '@/components/tags/page/TagWriteDialog';
import { TagStateBadge } from '@/components/tags/page/TagStateBadge';
import {
    absoluteTime, filterAndSortTags, formatTagValue,
    type CurrentValue, type TagSortField, type TagState, type TagStatusFilter,
} from '@/components/tags/page/tagRows';
import type { CreateTagDto, Tag } from '@/types';

function SortIcon({ field, current, dir }: { field: string; current: string | null; dir: 'asc' | 'desc' }) {
    if (current !== field) return <span className="ml-1 opacity-20">↕</span>;
    return <span className="ml-1">{dir === 'asc' ? '↑' : '↓'}</span>;
}

const TagsPage = () => {
    const { t: tr } = useTranslation();
    const queryClient = useQueryClient();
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
    // Tag export: admins always, regular users with the export flag
    // (the backend enforces it too — this only shows the button).
    const canExport = isAdmin() || user?.permissions?.can_export_config === true;

    // Follow ?gateway_id= when it changes (a link from another page).
    // Adjusted during render rather than in an effect.
    const [seenGatewayParam, setSeenGatewayParam] = useState(gatewayIdParam);
    if (gatewayIdParam !== seenGatewayParam) {
        setSeenGatewayParam(gatewayIdParam);
        if (gatewayIdParam) setSelectedGatewayId(gatewayIdParam);
    }

    const { gateways } = useGateways(); // Get all gateways for filter

    // Gateways by id, for the name under each tag and the device status.
    const gatewayMap = useMemo(() => {
        const map = new Map<number, { name: string }>();
        gateways.forEach(g => map.set(g.id, { name: g.name }));
        return map;
    }, [gateways]);

    const gatewayPicked = !!selectedGatewayId && selectedGatewayId !== 'all';
    const { tags, isLoading, isError, error, refetch, create, remove, update } = useTags(
        gatewayPicked ? parseInt(selectedGatewayId) : undefined,
    );

    // The tag form: new, edited, or prefilled from the OPC UA browser; a fresh dialog each time.
    const [form, setForm] = useState<{ open: boolean; editing: Tag | null; prefill?: Partial<CreateTagDto>; n: number }>({ open: false, editing: null, n: 0 });
    const openForm = (editing: Tag | null, prefill?: Partial<CreateTagDto>) => setForm((f) => ({ open: true, editing, prefill, n: f.n + 1 }));
    const [writeTarget, setWriteTarget] = useState<WriteTarget | null>(null);
    // Tag whose history the operator opened (shared chart).
    const [historyTag, setHistoryTag] = useState<{ id: number; alias: string } | null>(null);
    // ?browse=1 (the gateways page's "Sfoglia server"): the OPC UA browser open on arrival.
    const [isBrowseOpen, setIsBrowseOpen] = useState(() => searchParams.get('browse') === '1');
    const [isImportOpen, setIsImportOpen] = useState(false);

    // Active alarms and alarm definitions per tag.
    const [activeAlarms, setActiveAlarms] = useState<Record<number, boolean>>({});
    const [alarmDefsCount, setAlarmDefsCount] = useState<Record<number, number>>({});
    const [alarmRefreshKey, setAlarmRefreshKey] = useState(0);

    // Batch selection.
    const [selectedTagIds, setSelectedTagIds] = useState<number[]>([]);

    // Export: Excel and CSV carry every column; the declaration text is what
    // TIA Portal and Codesys read back.
    const handleExport = async (format: 'xlsx' | 'csv' | 'txt') => {
        if (!gatewayPicked) return;
        const gatewayId = parseInt(selectedGatewayId);
        try {
            if (format === 'txt') {
                const content = await tagsApi.exportTags(gatewayId);
                saveBlob(new Blob([content], { type: 'text/plain' }), `tags_gateway_${selectedGatewayId}.txt`);
            } else {
                const lang = i18n.language?.startsWith('it') ? 'it' : 'en';
                const { blob, filename } = await tagsApi.downloadSheet(gatewayId, format, lang);
                saveBlob(blob, filename);
            }
        } catch (err) {
            showApiError(err, i18n.t('tags.export_failed'));
        }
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
    const { values: realtimeValues, connected: realtimeConnected } = useRealtime(selectedOrgId || undefined);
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
    const valuesReady = fetchedValues.size > 0 || realtimeValues.size > 0;

    // One state per tag, the most urgent first: in alarm, its device offline,
    // a value that is not current, good, or nothing heard yet.
    const tagState = (t: Tag, cv?: CurrentValue): TagState => {
        if (activeAlarms[t.id]) return 'alarm';
        if (!cv) return 'never';
        const online = isDeviceOnline(gatewayMap.get(t.gateway_id)?.name);
        if (online === false) return 'offline';
        return getDataStatus(cv.quality, online) === 'good' ? 'ok' : 'stale';
    };

    // Value and unit, figures aligned; a skeleton until the first values land.
    const ValueText = ({ tag: t, currentValue: cv, className = '' }: { tag: Tag; currentValue?: CurrentValue; className?: string }) => {
        if (!valuesReady) return <span className="inline-block h-4 w-16 rounded bg-muted animate-pulse align-middle" />;
        const dim = tagState(t, cv) !== 'ok' && tagState(t, cv) !== 'alarm';
        return (
            <span className={`tabular-nums whitespace-nowrap ${dim ? 'text-muted-foreground' : ''} ${className}`}>
                <span className="font-semibold">{formatTagValue(t, cv)}</span>
                {t.eu_unit && cv && <span className="ml-1 text-xs font-normal text-muted-foreground">{t.eu_unit}</span>}
            </span>
        );
    };

    const openWrite = (t: Tag) => {
        const bacnet = gateways.find(g => g.id === t.gateway_id)?.driver_type === 'BACNET_IP';
        setWriteTarget({ id: t.id, alias: t.alias || '', dataType: t.data_type, currentValue: currentValues.get(t.id)?.value, bacnet });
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
        };
        fetchInitialValues();
    }, [tags]);

    // Clear the values read for the previous gateway when it changes.
    const [valuesForGateway, setValuesForGateway] = useState(selectedGatewayId);
    if (valuesForGateway !== selectedGatewayId) {
        setValuesForGateway(selectedGatewayId);
        setFetchedValues(new Map());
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
        { id: 'alarms', label: tr('tagsPage.col_alarms') },
    ]);
    const show = columns.isVisible;

    const rowActions = (tag: Tag): RowAction[] => {
        const name = tag.alias || tag.code || `#${tag.id}`;
        const actions: RowAction[] = [
            { id: 'history', label: tr('tagsPage.view_history'), icon: History, primary: true, onSelect: () => setHistoryTag({ id: tag.id, alias: name }) },
        ];
        if (isAdmin()) {
            actions.push(
                { id: 'write', label: tr('tagsPage.write_value'), icon: Pencil, onSelect: () => openWrite(tag) },
                { id: 'configure', label: tr('tagsPage.configure'), icon: Settings2, onSelect: () => openForm(tag) },
                { id: 'delete', label: tr('common.delete'), icon: Trash2, destructive: true, separatorBefore: true, onSelect: () => void handleDelete(tag.id) },
            );
        }
        return actions;
    };

    if (isLoading) return <PageSkeleton />;
    if (isError) return <ErrorState title={tr('coreTables.tags.load_error')} error={error} onRetry={() => void refetch()} />;

    const pickFirst = !gatewayPicked ? tr('tagsPage.pick_gateway_first') : undefined;
    const filtersActive = !!searchInput || selectedGatewayId !== 'all' || filterDriverType !== 'all' || statusFilter !== 'all';
    const clearFilters = () => { setSearchInput(''); setSelectedGatewayId('all'); setFilterDriverType('all'); setStatusFilter('all'); };

    // Nothing at all: no tag in the organization, or none on this gateway.
    const emptyState = tags.length === 0 && !searchInput && filterDriverType === 'all' && statusFilter === 'all' ? (
        <EmptyState
            icon={TagsIcon}
            title={tr('empty.tags_title')}
            description={gatewayPicked ? tr('empty.tags_desc') : gateways.length === 0 ? tr('coreTables.tags.empty_no_gateway') : tr('empty.tags_pick_gateway')}
            action={isAdmin() ? (
                gatewayPicked ? (
                    <div className="flex flex-wrap justify-center gap-2">
                        <Button className="gap-2" onClick={() => setIsImportOpen(true)}>
                            <FileSpreadsheet size={16} aria-hidden /> {tr('coreTables.tags.import_first')}
                        </Button>
                        <Button variant="outline" className="gap-2" onClick={() => openForm(null)}>
                            <Plus size={16} aria-hidden /> {tr('tagsPage.add')}
                        </Button>
                    </div>
                ) : gateways.length === 0 ? (
                    <Button asChild><Link to="/gateways">{tr('coreTables.tags.go_gateways')}</Link></Button>
                ) : undefined
            ) : undefined}
        />
    ) : (
        <div className="flex flex-col items-center gap-2 py-8 text-sm text-muted-foreground">
            {tr('empty.no_match')}
            {filtersActive && <Button variant="outline" size="sm" onClick={clearFilters}>{tr('tagsPage.clear_filters')}</Button>}
        </div>
    );

    return (
        <div className="space-y-4">
            <PageHeader
                title={tr('tagsPage.title')}
                description={tr('tagsPage.subtitle')}
                secondaryActions={canExport && (
                    <>
                        <Popover>
                            <PopoverTrigger asChild>
                                <Button variant="outline" className="gap-2" disabled={!gatewayPicked} title={pickFirst ?? tr('common.export')} aria-label={tr('common.export')}>
                                    <Download size={16} aria-hidden /> <span className="hidden sm:inline">{tr('common.export')}</span>
                                </Button>
                            </PopoverTrigger>
                            <PopoverContent align="end" className="w-56 p-1">
                                {([
                                    ['xlsx', 'tagsPage.export_xlsx'],
                                    ['csv', 'tagsPage.export_csv'],
                                    ['txt', 'tagsPage.export_txt'],
                                ] as const).map(([format, key]) => (
                                    <button key={format} type="button" onClick={() => void handleExport(format)}
                                        className="w-full rounded px-3 py-2 text-left text-sm hover:bg-muted">
                                        {tr(key)}
                                    </button>
                                ))}
                            </PopoverContent>
                        </Popover>
                        <Button variant="outline" className="gap-2" onClick={() => setIsImportOpen(true)} disabled={!gatewayPicked} title={pickFirst ?? tr('common.import')} aria-label={tr('common.import')}>
                            <Upload size={16} aria-hidden /> <span className="hidden sm:inline">{tr('common.import')}</span>
                        </Button>
                        {selectedGatewayDriverType === 'OPC_UA' && (
                            <Button variant="outline" className="gap-2" onClick={() => setIsBrowseOpen(true)}>
                                <Database size={16} aria-hidden /> {tr('tagsPage.browse_server')}
                            </Button>
                        )}
                    </>
                )}
                actions={canExport && (
                    <Button className="gap-2" onClick={() => openForm(null)} disabled={!gatewayPicked} title={pickFirst}>
                        <Plus size={16} aria-hidden /> {tr('tagsPage.add')}
                    </Button>
                )}
            />

            <DataTableToolbar
                search={searchInput}
                onSearch={setSearchInput}
                searchPlaceholder={tr('tagsPage.search_placeholder')}
                filters={<>
                    <Select value={selectedGatewayId} onValueChange={setSelectedGatewayId}>
                        <SelectTrigger className="h-9 w-[calc(50vw-1.5rem)] sm:w-56" aria-label={tr('tagsPage.filter_gateway')}>
                            <SelectValue placeholder={tr('tagsPage.filter_gateway')} />
                        </SelectTrigger>
                        <SelectContent>
                            <SelectItem value="all">{tr('tagsPage.all_gateways')}</SelectItem>
                            {gateways.map((gw) => <SelectItem key={gw.id} value={gw.id.toString()}>{gw.name}</SelectItem>)}
                        </SelectContent>
                    </Select>
                    <Select value={filterDriverType} onValueChange={setFilterDriverType}>
                        <SelectTrigger className="h-9 w-[calc(50vw-1.5rem)] sm:w-44" aria-label={tr('tagsPage.all_drivers')}>
                            <SelectValue placeholder={tr('tagsPage.all_drivers')} />
                        </SelectTrigger>
                        <SelectContent>
                            <SelectItem value="all">{tr('tagsPage.all_drivers')}</SelectItem>
                            {DRIVERS.map((d) => <SelectItem key={d.type} value={d.type}>{d.label}</SelectItem>)}
                        </SelectContent>
                    </Select>
                </>}
                actions={<ColumnVisibilityMenu {...columns} />}
            />

            {/* Status filters: what the current values say, each a chip with
                its count; the one pressed filters the list. */}
            <div className="-mx-4 flex items-center gap-2 overflow-x-auto px-4 pb-1 sm:mx-0 sm:flex-wrap sm:overflow-visible sm:px-0 sm:pb-0 [scrollbar-width:none]">
                {([
                    ['all', filteredTags.length, ''],
                    ['fresh', statusCounts.fresh, 'bg-status-good'],
                    ['stale', statusCounts.stale, 'bg-status-warning'],
                    ['alarm', statusCounts.alarm, 'bg-status-critical'],
                    ['configured', statusCounts.configured, ''],
                ] as const).map(([key, n, dot]) => {
                    const on = statusFilter === key;
                    return (
                        <button key={key} type="button"
                            onClick={() => setStatusFilter(key === 'all' ? 'all' : (f => (f === key ? 'all' : key)))}
                            title={key === 'all' ? undefined : tr(`tagsPage.stat_${key}_hint`)}
                            aria-pressed={on}
                            className={`inline-flex h-8 shrink-0 items-center gap-2 whitespace-nowrap rounded-full border px-3 text-sm transition-colors ${on
                                ? 'border-foreground/20 bg-foreground text-background'
                                : 'bg-card text-muted-foreground hover:bg-muted hover:text-foreground'}`}>
                            {dot && <span aria-hidden className={`size-2 rounded-full ${dot}`} />}
                            {key === 'all' ? tr('tagsPage.filter_all') : tr(`tagsPage.chip_${key}`)}
                            <span className={`tabular-nums font-semibold ${on ? '' : 'text-foreground'}`}>{n}</span>
                        </button>
                    );
                })}
                {filtersActive && (
                    <Button variant="ghost" size="sm" className="h-8 text-xs" onClick={clearFilters}>
                        <X size={16} aria-hidden /> {tr('tagsPage.clear_filters')}
                    </Button>
                )}
            </div>

            {/* Bulk actions on the selected tags. */}
            {selectedTagIds.length > 0 && (
                <div role="region" aria-label={tr('coreTables.tags.bulk')} className="flex flex-wrap items-center gap-2 rounded-md border bg-muted/60 p-2">
                    <span className="px-2 text-sm font-medium">{tr('tagsPage.selected', { count: selectedTagIds.length })}</span>
                    <Button variant="outline" size="sm" onClick={() => void handleBatchDelete()} className="gap-1 text-destructive hover:text-destructive">
                        <Trash2 size={16} aria-hidden /> {tr('tagsPage.delete_selected')}
                    </Button>
                    <div className="flex-1" />
                    <Button variant="ghost" size="sm" onClick={() => setSelectedTagIds([])} className="gap-1">
                        <X size={16} aria-hidden /> {tr('coreTables.tags.clear_selection')}
                    </Button>
                </div>
            )}

            {!realtimeConnected && (
                // Without this the table kept rendering the last values as good
                // after the socket dropped.
                <div role="status" className="flex items-center gap-2 rounded-lg border border-status-warning/40 bg-status-warning/10 px-3 py-2 text-sm text-status-warning">
                    <WifiOff size={16} className="shrink-0" aria-hidden />
                    {tr('tagsPage.live_disconnected')}
                </div>
            )}

            <div className="hidden overflow-hidden rounded-lg border bg-card md:block">
                <Table className="w-full table-fixed">
                    <TableHeader className="bg-muted/40">
                        <TableRow className="hover:bg-transparent">
                            {isAdmin() && (
                                <TableHead className="w-[64px] pl-4">
                                    <Checkbox checked={selectedTagIds.length === tagsList.length && tagsList.length > 0}
                                        onCheckedChange={handleSelectAll} aria-label={tr('tagsPage.select_all')} />
                                </TableHead>
                            )}
                            <TableHead className="cursor-pointer select-none" onClick={() => handleSort('alias')}>
                                {tr('tagsPage.col_tag')} <SortIcon field="alias" current={sortField} dir={sortDir} />
                            </TableHead>
                            {show('value') && <TableHead className="w-[140px] text-right">{tr('tagsPage.col_value')}</TableHead>}
                            {show('state') && <TableHead className="w-[150px]">{tr('tagsPage.col_state')}</TableHead>}
                            {show('updated') && <TableHead className="hidden w-[110px] lg:table-cell">{tr('tagsPage.col_updated')}</TableHead>}
                            {show('alarms') && <TableHead className="hidden w-[120px] xl:table-cell">{tr('tagsPage.col_alarms')}</TableHead>}
                            <TableHead className="w-[150px] text-right"><span className="sr-only">{tr('common.actions')}</span></TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {tagsList.length === 0 ? (
                            <TableRow className="hover:bg-transparent">
                                <TableCell colSpan={7}>{emptyState}</TableCell>
                            </TableRow>
                        ) : (
                            pager.visible.map((tag) => {
                                const cv = currentValues.get(tag.id);
                                const state = tagState(tag, cv);
                                const selected = selectedTagIds.includes(tag.id);
                                const gwName = gatewayMap.get(tag.gateway_id)?.name;
                                const name = tag.alias || tag.code || '-';
                                return (
                                    <TableRow key={tag.id} className={`group ${selected ? 'bg-muted/60' : ''} ${state === 'alarm' ? 'shadow-[inset_3px_0_0_0_hsl(var(--status-critical))]' : ''}`}>
                                        {isAdmin() && (
                                            <TableCell className="pl-4">
                                                <div className="flex items-center gap-1">
                                                    <Checkbox checked={selected} onCheckedChange={() => toggleSelect(tag.id)}
                                                        aria-label={tr('coreTables.tags.select_one', { name })} />
                                                    {selected && (
                                                        <div className="flex flex-col">
                                                            <Button variant="ghost" size="icon" className="h-4 w-5 p-0" onClick={() => void handleMoveSingle(tag.id, 'up')} aria-label={tr('tagsPage.move_up')} title={tr('tagsPage.move_up')}><ArrowUp size={16} /></Button>
                                                            <Button variant="ghost" size="icon" className="h-4 w-5 p-0" onClick={() => void handleMoveSingle(tag.id, 'down')} aria-label={tr('tagsPage.move_down')} title={tr('tagsPage.move_down')}><ArrowDown size={16} /></Button>
                                                        </div>
                                                    )}
                                                </div>
                                            </TableCell>
                                        )}
                                        <TableCell>
                                            <div className="min-w-0">
                                                <div className="truncate font-medium" title={tag.code}>{name}</div>
                                                <div className="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground">
                                                    {gwName && <span className="truncate">{gwName}</span>}
                                                    {gwName && <span aria-hidden>·</span>}
                                                    <span className="shrink-0 font-mono">{tag.code}</span>
                                                    <span aria-hidden>·</span>
                                                    <span className="shrink-0">{tag.data_type}</span>
                                                    {tag.historize && (
                                                        <span className="inline-flex shrink-0 items-center" title={(tag.historize_deadband ?? tag.deadband_value) != null
                                                            ? tr('tagsPage.history_on', { deadband: tag.historize_deadband ?? tag.deadband_value })
                                                            : tr('tagsPage.history_on_plain')}>
                                                            <Database size={16} className="ml-0.5" aria-label={tr('tagsPage.history_on_plain')} />
                                                        </span>
                                                    )}
                                                </div>
                                            </div>
                                        </TableCell>
                                        {show('value') && <TableCell className="text-right text-[15px]"><ValueText tag={tag} currentValue={cv} /></TableCell>}
                                        {show('state') && <TableCell>{valuesReady || state === 'alarm' ? <TagStateBadge state={state} /> : null}</TableCell>}
                                        {show('updated') && (
                                            <TableCell className="hidden text-sm text-muted-foreground lg:table-cell">
                                                {cv?.timestamp ? <span title={absoluteTime(cv.timestamp)} className={state === 'offline' || state === 'stale' ? 'text-status-warning' : ''}>{timeAgo(cv.timestamp, i18n.language)}</span> : '—'}
                                            </TableCell>
                                        )}
                                        {show('alarms') && (
                                            <TableCell className="hidden text-sm xl:table-cell">
                                                {alarmDefsCount[tag.id]
                                                    ? <span className="inline-flex items-center gap-1 text-muted-foreground"><Bell size={16} aria-hidden />{tr('tagsPage.alarm_rules', { count: alarmDefsCount[tag.id] })}</span>
                                                    : <span className="text-muted-foreground/60">—</span>}
                                            </TableCell>
                                        )}
                                        <TableCell className="pr-3">
                                            <RowActions label={name} actions={rowActions(tag)} />
                                        </TableCell>
                                    </TableRow>
                                );
                            })
                        )}
                    </TableBody>
                </Table>
            </div>

            {/* Phone: one compact card per tag — name and state, the value
                large, when it came, and the actions within reach. */}
            <div className="flex flex-col gap-2 md:hidden">
                {tagsList.length === 0 ? (
                    <div className="rounded-lg border bg-card p-4">{emptyState}</div>
                ) : (
                    pager.visible.map((tag) => {
                        const cv = currentValues.get(tag.id);
                        const state = tagState(tag, cv);
                        const selected = selectedTagIds.includes(tag.id);
                        const gwName = gatewayMap.get(tag.gateway_id)?.name;
                        const name = tag.alias || tag.code || '-';
                        return (
                            <div key={tag.id}
                                className={`rounded-lg border bg-card p-3 ${selected ? 'ring-2 ring-foreground/20' : ''} ${state === 'alarm' ? 'border-l-4 border-l-status-critical' : ''}`}>
                                <div className="flex items-start gap-2">
                                    {isAdmin() && (
                                        <Checkbox className="mt-1 size-5" checked={selected} onCheckedChange={() => toggleSelect(tag.id)}
                                            aria-label={tr('coreTables.tags.select_one', { name })} />
                                    )}
                                    <div className="min-w-0 flex-1">
                                        <div className="truncate font-medium leading-snug" title={tag.code}>{name}</div>
                                        <div className="truncate text-xs text-muted-foreground">{gwName ?? tag.data_type}</div>
                                    </div>
                                    {(valuesReady || state === 'alarm') && <TagStateBadge state={state} />}
                                </div>
                                <div className="mt-2 flex items-end justify-between gap-2">
                                    <div className="min-w-0">
                                        <ValueText tag={tag} currentValue={cv} className="text-xl" />
                                        <div className="text-xs text-muted-foreground">
                                            {cv?.timestamp ? <span title={absoluteTime(cv.timestamp)}>{timeAgo(cv.timestamp, i18n.language)}</span> : tr('tagsPage.state_never')}
                                            {alarmDefsCount[tag.id] ? <> · <Bell size={16} className="inline -mt-0.5" aria-hidden /> {alarmDefsCount[tag.id]}</> : null}
                                        </div>
                                    </div>
                                    <RowActions label={name} actions={rowActions(tag)} />
                                </div>
                            </div>
                        );
                    })
                )}
            </div>
            <DataTablePagination {...pager} />

            {gatewayPicked && (
                <TagImportDialog
                    open={isImportOpen}
                    onOpenChange={setIsImportOpen}
                    gatewayId={parseInt(selectedGatewayId)}
                    driverType={selectedGatewayDriverType ?? undefined}
                />
            )}
            {form.open && (
                <TagFormDialog
                    key={form.n}
                    open={form.open}
                    onOpenChange={(open) => setForm((f) => ({ ...f, open }))}
                    editing={form.editing}
                    prefill={form.prefill}
                    selectedGatewayId={selectedGatewayId}
                    selectedGatewayDriverType={selectedGatewayDriverType}
                    tags={tags}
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
                    onPick={(prefill) => { setIsBrowseOpen(false); openForm(null, prefill); }}
                />
            )}
            {writeTarget && <TagWriteDialog key={writeTarget.id} target={writeTarget} onClose={() => setWriteTarget(null)} />}
            {/* Shared history chart: same view as I3X and the map. */}
            <Dialog open={historyTag !== null} onOpenChange={(open) => { if (!open) setHistoryTag(null); }}>
                <DialogContent className="max-w-2xl w-[calc(100vw-2rem)]">
                    <DialogHeader>
                        <DialogTitle>{historyTag?.alias}</DialogTitle>
                    </DialogHeader>
                    {historyTag && <TagHistoryChart tagId={historyTag.id} tagName={historyTag.alias} height={220} />}
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default TagsPage;
