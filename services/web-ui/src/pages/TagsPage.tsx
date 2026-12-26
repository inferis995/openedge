import { useMemo, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
    ArrowDown, ArrowUp, Download, Hand, History, ListTree, Pencil, Plus, Power, PowerOff, Search, Settings2, Tags as TagsIcon, Trash2, Upload, WifiOff, X,
} from '@/components/icons';
import { MAX_BULK_TAGS, tagsApi, type TagQuery } from '@/api/tags';
import { useCan } from '@/components/batch/useCan';
import type { RowAction } from '@/components/table/RowActions';
import { isReadOnlyAddress } from '@/components/tags/addresses';
import { useTagStorage } from '@/components/storage/useStorage';
import { deleteTag, deleteTags } from '@/components/tags/page/deleteTags';
import { GatewayPickDialog } from '@/components/tags/page/GatewayPickDialog';
import { OpcUaBrowseDialog } from '@/components/tags/page/OpcUaBrowseDialog';
import { TagBulkDialog } from '@/components/tags/page/TagBulkDialog';
import { TagForceDialog } from '@/components/tags/page/TagForceDialog';
import { TagFormDialog } from '@/components/tags/page/TagFormDialog';
import { TagList, type TagRowData, type TagSort } from '@/components/tags/page/TagList';
import { TagWriteDialog } from '@/components/tags/page/TagWriteDialog';
import { forcedText } from '@/components/tags/page/tagValue';
import { TAGS_KEY, useTagList } from '@/components/tags/page/useTagList';
import { useTagSelection } from '@/components/tags/page/useTagSelection';
import { forcedNow } from '@/components/tags/tagFields';
import TagImportDialog from '@/components/tags/TagImportDialog';
import { HistoryChart } from '@/components/trend/HistoryChart';
import { Alert } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { ColumnVisibilityMenu, DataTablePagination } from '@/components/ui/data-table';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Segmented, SearchInput, Toolbar } from '@/components/ui/filters';
import { MoreActions } from '@/components/ui/more-actions';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState } from '@/components/ui/page-state';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Skeleton } from '@/components/ui/skeleton';
import { useColumnVisibility } from '@/hooks/useDataTable';
import { useNotLive } from '@/hooks/useNotLive';
import { useGateways } from '@/hooks/useGateways';
import { useOrgModules } from '@/hooks/useOrgModules';
import { useUrlSearch } from '@/hooks/useUrlSearch';
import i18n from '@/i18n';
import { showApiError } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import { DRIVERS, driverLabel, gatewayName, isCalculated } from '@/lib/gatewayDrivers';
import { DEFAULT_MAX_INTERVAL_S } from '@/lib/storageSettings';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { TAG_DATA_TYPES, type Tag, type TagFields } from '@/types';

type SheetFormat = 'xlsx' | 'csv' | 'txt';
/** What the user asked for before saying on which gateway. */
type Pending = { kind: 'new' } | { kind: 'import' } | { kind: 'export'; format: SheetFormat };
/** The dialog open on a tag. */
type OnTag = { kind: 'write' | 'force' | 'history'; tag: Tag } | null;

/** One look at the list, and what the server is asked for it. */
const VIEWS = {
    all: {}, alarm: { in_alarm: true }, forced: { forced: true }, off: { enabled: false }, historized: { historize: true }, configured: { alarms: true },
} satisfies Record<string, TagQuery>;
type View = keyof typeof VIEWS;

const TagsPage = () => {
    const { t: tr } = useTranslation();
    const queryClient = useQueryClient();
    // How often, at least, the installation stores a tag that has no interval of its own.
    const { data: storage } = useTagStorage(null);
    const [searchParams] = useSearchParams();
    const gatewayIdParam = searchParams.get('gateway_id');
    const [gatewayFilter, setGatewayFilter] = useState<string>(gatewayIdParam || 'all');
    // ?q= comes from the command palette (Ctrl+K), and follows it while on the page.
    const [search, setSearch] = useUrlSearch();
    const [driverFilter, setDriverFilter] = useState('all');
    const [typeFilter, setTypeFilter] = useState('all');
    const [view, setView] = useState<View>('all');
    const [sort, setSort] = useState<TagSort>('');
    const { selectedOrgId } = useNavigationStore();
    // The Forecast tab, unless the organization switched forecasts off.
    const orgModules = useOrgModules(selectedOrgId);
    const forecastAvailable = !orgModules || orgModules.has('forecast');
    // As the server has it: administrators add, import and change tags; a
    // user may be allowed to write values, or to export the settings.
    const admin = useAuthStore((s) => s.isAdmin)();
    const canExport = useCan('can_export_config');
    const canWrite = useCan('can_write_tags');

    // Follow ?gateway_id= when it changes (a link from another page).
    // Adjusted during render rather than in an effect.
    const [seenGatewayParam, setSeenGatewayParam] = useState(gatewayIdParam);
    if (gatewayIdParam !== seenGatewayParam) {
        setSeenGatewayParam(gatewayIdParam);
        if (gatewayIdParam) setGatewayFilter(gatewayIdParam);
    }

    const { gateways } = useGateways();
    const gatewayMap = useMemo(() => new Map(gateways.map((g) => [g.id, g])), [gateways]);
    const devices = useMemo(() => gateways.filter((g) => !isCalculated(g.driver_type)), [gateways]);
    const gatewayPicked = gatewayFilter !== 'all';
    const picked = gatewayPicked ? gatewayMap.get(Number(gatewayFilter)) : undefined;

    const list = useTagList({
        q: search,
        gateway_id: gatewayPicked ? Number(gatewayFilter) : undefined,
        driver_type: driverFilter === 'all' ? undefined : driverFilter,
        data_type: typeFilter === 'all' ? undefined : typeFilter,
        sort: sort || undefined,
        ...VIEWS[view],
    }, selectedOrgId || undefined);
    const { tags, total } = list;
    const refresh = () => void queryClient.invalidateQueries({ queryKey: TAGS_KEY });
    const selection = useTagSelection(tags);
    const chosen = [...selection.chosen.values()];

    // The tag form: new, edited, or prefilled from the OPC UA browser; a fresh dialog each time.
    const [form, setForm] = useState<{ editing: Tag | null; gatewayId: number; prefill?: Partial<TagFields> } | null>(null);
    const formGateway = form ? gatewayMap.get(form.gatewayId) : undefined;
    const [onTag, setOnTag] = useState<OnTag>(null);
    const [bulkOpen, setBulkOpen] = useState(false);
    const [deleting, setDeleting] = useState(false);
    // ?browse=1 (the gateways page's "Sfoglia server"): the OPC UA browser open on arrival.
    const [isBrowseOpen, setIsBrowseOpen] = useState(() => searchParams.get('browse') === '1');
    // The gateway tags are being imported to, and the action waiting for one.
    const [importFor, setImportFor] = useState<number | null>(null);
    const [pending, setPending] = useState<Pending | null>(null);

    // Export: Excel and CSV carry every column; the declaration text is what
    // TIA Portal and Codesys read back.
    const exportTags = async (format: SheetFormat, gatewayId: number) => {
        try {
            if (format === 'txt') {
                saveBlob(new Blob([await tagsApi.exportTags(gatewayId)], { type: 'text/plain' }), `tags_gateway_${gatewayId}.txt`);
            } else {
                const { blob, filename } = await tagsApi.downloadSheet(gatewayId, format, i18n.language?.startsWith('it') ? 'it' : 'en');
                saveBlob(blob, filename);
            }
        } catch (err) {
            showApiError(err, i18n.t('tagsPage.export_failed'));
        }
    };

    const run = (action: Pending, gatewayId: number) => {
        setPending(null);
        // The list was on the calculated tags: follow the gateway chosen instead.
        if (gatewayPicked) setGatewayFilter(String(gatewayId));
        if (action.kind === 'new') setForm({ editing: null, gatewayId });
        else if (action.kind === 'import') setImportFor(gatewayId);
        else void exportTags(action.format, gatewayId);
    };
    /** On the gateway the list is filtered by; with all of them shown, asks which. */
    const start = (action: Pending) => {
        if (picked && (action.kind === 'export' || !isCalculated(picked.driver_type))) run(action, picked.id);
        else setPending(action);
    };

    const notLive = useNotLive(list.connected);

    const remove = async (tag: Tag) => {
        if (!(await deleteTag(tr, tag))) return;
        selection.drop([tag.id]);
        refresh();
    };
    const removeChosen = async () => {
        setDeleting(true);
        selection.drop(await deleteTags(tr, chosen.map((t) => t.id)));
        setDeleting(false);
        refresh();
    };
    const chooseAll = () => selection.chooseAll(list.query, total).catch((err: unknown) => showApiError(err));
    const change = async (action: () => Promise<unknown>) => {
        try {
            await action();
        } catch (err) {
            showApiError(err, i18n.t('feedback.update_tag_failed'));
        }
        refresh();
    };
    const setEnabled = (tag: Tag, enabled: boolean) => change(() => tagsApi.update(tag.id, { enabled, rev: tag.rev }));
    /** One place up or down among all the tags of the gateway, also those of the other pages. */
    const move = (tag: Tag, by: 1 | -1) => change(async () => {
        const ids = (await tagsApi.getAll(tag.gateway_id)).map((t) => t.id);
        const i = ids.indexOf(tag.id), j = i + by;
        if (i < 0 || j < 0 || j >= ids.length) return;
        [ids[i], ids[j]] = [ids[j], ids[i]];
        await tagsApi.reorder(ids);
    });
    // Their order means something only on one gateway, seen whole.
    const canMove = gatewayPicked && !sort && !search && view === 'all' && typeFilter === 'all' && driverFilter === 'all';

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

    const rows: TagRowData[] = tags.map((tag) => {
        const gateway = gatewayMap.get(tag.gateway_id);
        return {
            tag,
            name: tag.alias || tag.code || `#${tag.id}`,
            gateway: gateway && gatewayName(gateway),
            live: list.value(tag),
            ready: list.valueReady(tag),
            inAlarm: list.inAlarm.has(tag.id),
            forced: forcedNow(tag) === null ? undefined : forcedText(tr, tag),
            alarmRules: list.alarmRules(tag.id),
            selected: selection.chosen.has(tag.id),
        };
    });

    const rowActions = ({ tag }: TagRowData): RowAction[] => {
        const place = list.pager.page * list.pager.pageSize + tags.indexOf(tag);
        const driver = gatewayMap.get(tag.gateway_id)?.driver_type ?? '';
        const refused = tag.write_access === 'none' || isReadOnlyAddress(driver, tag.code) ? 'read_only' : tag.write_access === 'admin' && !admin ? 'admin_only' : null;
        return [
            { id: 'history', label: tr('tagsPage.view_history'), icon: History, onSelect: () => setOnTag({ kind: 'history', tag }) },
            ...(canWrite ? [{ id: 'write', label: tr(refused ? `tagsPage.write_value_${refused}` : 'tagsPage.write_value'), icon: Pencil, disabled: !!refused, onSelect: () => setOnTag({ kind: 'write', tag }) }] : []),
            ...(admin ? [
                { id: 'force', label: tr(forcedNow(tag) === null ? 'tagForce.action' : 'tagForce.action_change'), icon: Hand, onSelect: () => setOnTag({ kind: 'force', tag }) },
                { id: 'configure', label: tr('tagsPage.configure'), icon: Settings2, separatorBefore: true, onSelect: () => setForm({ editing: tag, gatewayId: tag.gateway_id }) },
                tag.enabled
                    ? { id: 'disable', label: tr('tagsPage.disable'), icon: PowerOff, onSelect: () => void setEnabled(tag, false) }
                    : { id: 'enable', label: tr('tagsPage.enable'), icon: Power, onSelect: () => void setEnabled(tag, true) },
                ...(canMove ? [
                    { id: 'up', label: tr('tagsPage.move_up'), icon: ArrowUp, disabled: place === 0, onSelect: () => void move(tag, -1) },
                    { id: 'down', label: tr('tagsPage.move_down'), icon: ArrowDown, disabled: place === total - 1, onSelect: () => void move(tag, 1) },
                ] : []),
                { id: 'delete', label: tr('common.delete'), icon: Trash2, destructive: true, separatorBefore: true, onSelect: () => void remove(tag) },
            ] : []),
        ];
    };

    const filtersActive = !!search || gatewayPicked || driverFilter !== 'all' || typeFilter !== 'all' || view !== 'all';
    const clearFilters = () => { setSearch(''); setGatewayFilter('all'); setDriverFilter('all'); setTypeFilter('all'); setView('all'); };

    // Only the kinds of gateway there are: the others would leave an empty list.
    const drivers = [...DRIVERS.map((d) => d.type as string), 'CALCULATED'].filter((d) => gateways.some((g) => g.driver_type === d));
    const filters = [
        {
            value: gatewayFilter, set: setGatewayFilter, name: tr('tagsPage.filter_gateway'), all: tr('tagsPage.all_gateways'), width: 'sm:w-52',
            options: gateways.filter((g) => !isCalculated(g.driver_type) || String(g.id) === gatewayFilter).map((g) => [String(g.id), gatewayName(g)]),
        },
        { value: driverFilter, set: setDriverFilter, name: tr('tagsPage.filter_driver'), all: tr('tagsPage.all_drivers'), width: 'sm:w-44', options: drivers.map((d) => [d, driverLabel(d)]) },
        { value: typeFilter, set: setTypeFilter, name: tr('tagsPage.filter_type'), all: tr('tagsPage.all_types'), width: 'sm:w-36', options: TAG_DATA_TYPES.map((d) => [d, d]) },
    ];

    const body = list.isLoading ? (
        <div className="divide-y" aria-busy="true">
            <span className="sr-only">{tr('common.loading')}</span>
            {Array.from({ length: 10 }).map((_, i) => (
                <div key={i} className="flex h-11 items-center gap-6 px-4"><Skeleton className="h-4 w-1/3" /><Skeleton className="ml-auto h-4 w-20" /><Skeleton className="h-4 w-24" /></div>
            ))}
        </div>
    ) : rows.length > 0 ? (
        <TagList
            rows={rows}
            show={columns.isVisible}
            defaultMaxS={storage?.default_max_interval_s ?? DEFAULT_MAX_INTERVAL_S}
            selectable={admin}
            onSelectAll={() => selection.togglePage(tags)}
            onSelect={selection.toggle}
            sort={sort}
            onSort={setSort}
            actions={rowActions}
            onHistory={(row) => setOnTag({ kind: 'history', tag: row.tag })}
        />
    ) : filtersActive ? (
        <EmptyState icon={Search} title={tr('tagsPage.no_match_title')} description={tr('tagsPage.no_match_desc')}
            action={<Button variant="outline" onClick={clearFilters}>{tr('tagsPage.clear_filters')}</Button>} />
    ) : (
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
    );

    return (
        <div className="space-y-4">
            <PageHeader
                title={tr('tagsPage.title')}
                description={tr('tagsPage.subtitle')}
                secondaryActions={<>
                    {admin && picked?.driver_type === 'OPC_UA' && (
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

            {notLive && !list.isLoadingError && (
                // Without this the table kept rendering the last values as good
                // after the socket dropped.
                <Alert variant="warning"><WifiOff aria-hidden /><p>{tr('tagsPage.live_disconnected')}</p></Alert>
            )}

            {/* Read again in vain, the rows it has stay on show. */}
            {list.isLoadingError ? <ErrorState title={tr('coreTables.tags.load_error')} error={list.error} onRetry={() => void list.refetch()} /> : (
                <div className="@container overflow-hidden rounded-lg border bg-card">
                    <div className="space-y-2 border-b px-4 py-3 max-sm:px-3">
                        <Toolbar>
                            <SearchInput value={search} onValueChange={setSearch} placeholder={tr('tagsPage.search_placeholder')} className="sm:w-72" />
                            {filters.map((f) => (
                                <Select key={f.name} value={f.value} onValueChange={f.set}>
                                    <SelectTrigger className={`min-w-0 flex-1 basis-28 sm:flex-none sm:basis-auto ${f.width}`} aria-label={f.name}><SelectValue /></SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value="all">{f.all}</SelectItem>
                                        {f.options.map(([value, label]) => <SelectItem key={value} value={value}>{label}</SelectItem>)}
                                    </SelectContent>
                                </Select>
                            ))}
                            <div className="ml-auto hidden @min-[45rem]:block"><ColumnVisibilityMenu {...columns} /></div>
                        </Toolbar>
                        <Toolbar>
                            <Segmented<View> label={tr('tagsPage.filter_status')} value={view} onValueChange={setView}
                                options={(Object.keys(VIEWS) as View[]).map((value) => ({ value, title: value === 'all' ? undefined : tr(`tagsPage.view_${value}_hint`), label: tr(`tagsPage.view_${value}`) }))}
                                // Each as wide as its words: in equal parts the long ones run over their neighbours.
                                className="[&>button]:flex-none" />
                            {filtersActive && rows.length > 0 && (
                                <Button variant="ghost" onClick={clearFilters}><X size={16} aria-hidden /> {tr('tagsPage.clear_filters')}</Button>
                            )}
                            {!list.isLoading && <span className="ml-auto text-sm text-muted-foreground" role="status">{tr('tagsPage.total', { count: total })}</span>}
                        </Toolbar>
                    </div>

                    {chosen.length > 0 && (
                        <div role="region" aria-label={tr('coreTables.tags.bulk')} className="flex flex-wrap items-center gap-2 border-b bg-primary/8 px-4 py-2">
                            <span className="mr-2 text-sm font-medium">{tr('tagsPage.selected', { count: chosen.length })}</span>
                            {/* The rest of what matches: offered once the whole page is chosen. */}
                            {tags.every((t) => selection.chosen.has(t.id)) && total > chosen.length && (total <= MAX_BULK_TAGS
                                ? <Button variant="link" size="sm" className="px-0" disabled={selection.loading} onClick={() => void chooseAll()}>{tr('tagsPage.select_matching', { count: total })}</Button>
                                : <span className="text-xs text-muted-foreground">{tr('tagsPage.select_too_many', { count: MAX_BULK_TAGS })}</span>)}
                            <div className="flex flex-wrap items-center gap-2 sm:ml-auto">
                                <Button variant="outline" size="sm" disabled={deleting || chosen.length > MAX_BULK_TAGS} onClick={() => setBulkOpen(true)}>
                                    <Pencil size={16} aria-hidden /> {tr('tagsPage.change_selected')}
                                </Button>
                                <Button variant="outline" size="sm" disabled={deleting || chosen.length > MAX_BULK_TAGS} onClick={() => void removeChosen()} className="text-destructive hover:text-destructive">
                                    {tr('tagsPage.delete_selected')}
                                </Button>
                                <Button variant="ghost" size="sm" onClick={selection.clear}>{tr('coreTables.tags.clear_selection')}</Button>
                            </div>
                        </div>
                    )}

                    {body}
                    {total > list.pager.pageSize && <div className="border-t px-3"><DataTablePagination {...list.pager} /></div>}
                </div>
            )}

            {pending && (
                <GatewayPickDialog
                    title={tr(pending.kind === 'new' ? 'tagsPage.create_title' : pending.kind === 'import' ? 'tagImport.title' : 'tagsPage.export_title')}
                    gateways={devices}
                    onPick={(id) => run(pending, Number(id))}
                    onClose={() => setPending(null)}
                />
            )}
            {importFor !== null && (
                <TagImportDialog
                    open
                    onOpenChange={(open) => { if (!open) setImportFor(null); }}
                    gatewayId={importFor}
                    driverType={gatewayMap.get(importFor)?.driver_type}
                />
            )}
            {form && formGateway && (
                <TagFormDialog
                    editing={form.editing}
                    prefill={form.prefill}
                    gateway={formGateway}
                    live={form.editing ? list.value(form.editing) : undefined}
                    forecastAvailable={forecastAvailable}
                    onClose={() => setForm(null)}
                    onChanged={refresh}
                />
            )}
            {bulkOpen && <TagBulkDialog tags={chosen} onGone={(ids) => { selection.drop(ids); refresh(); }} onClose={() => setBulkOpen(false)} onDone={() => { selection.clear(); refresh(); }} />}
            {isBrowseOpen && picked?.driver_type === 'OPC_UA' && (
                <OpcUaBrowseDialog
                    open
                    onOpenChange={setIsBrowseOpen}
                    gatewayId={picked.id}
                    onPick={(prefill) => { setIsBrowseOpen(false); setForm({ editing: null, gatewayId: picked.id, prefill }); }}
                />
            )}
            {onTag?.kind === 'write' && (
                <TagWriteDialog tag={onTag.tag} driver={gatewayMap.get(onTag.tag.gateway_id)?.driver_type} live={list.value(onTag.tag)} onClose={() => setOnTag(null)} />
            )}
            {onTag?.kind === 'force' && <TagForceDialog tag={onTag.tag} live={list.value(onTag.tag)} onClose={() => setOnTag(null)} onChanged={refresh} />}
            {/* Shared history chart: same view as I3X and the map. */}
            <Dialog open={onTag?.kind === 'history'} onOpenChange={(open) => { if (!open) setOnTag(null); }}>
                <DialogContent className="max-w-3xl">
                    <DialogHeader><DialogTitle>{onTag?.tag.alias}</DialogTitle></DialogHeader>
                    {onTag?.kind === 'history' && <HistoryChart tagId={onTag.tag.id} name={onTag.tag.alias} height={280} />}
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default TagsPage;
