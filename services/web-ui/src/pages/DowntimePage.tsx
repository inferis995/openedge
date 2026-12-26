import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ListTree, PauseCircle, Plus, Trash2 } from '@/components/icons';

import { mesApi, type DowntimeEvent, type Reason } from '@/api/mes';
import { useAuthStore } from '@/stores/useAuthStore';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { flattenTree, formatDuration, reasonTree } from '@/lib/mes';
import { Button } from '@/components/ui/button';
import { FilterChip, Segmented, Toolbar } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { ColumnVisibilityMenu, DataTablePagination, DataTableToolbar } from '@/components/ui/data-table';
import { useColumnVisibility, usePagination } from '@/hooks/useDataTable';
import { useCursorList } from '@/hooks/useCursorList';
import { CustomFieldValue } from '@/components/custom-fields/CustomFieldValue';
import { ActiveCustomFilters, CustomFilterMenu, CustomSortHead } from '@/components/custom-fields/CustomListTools';
import { CustomCsvButtons } from '@/components/custom-fields/CustomCsvButtons';
import { useCustomList } from '@/components/custom-fields/useCustomList';
import { confirmAction } from '@/lib/confirm';
import { Field, FieldGroup, Figure, MachineSelect, TagSelect } from '@/components/mes/common';
import { Pareto } from '@/components/mes/Pareto';
import { InfoTip, KpiGrid } from '@/components/verticals/kit';
import { tagsApi } from '@/api/tags';
import { NativeSelect } from '@/components/ui/native-select';
import ReasonTreeEditor from '@/components/mes/ReasonTreeEditor';
import { fmtNum, fmtWhen } from '@/lib/mesFormat';
import { ReasonDialog, type ReasonAsk } from '@/components/mes/ReasonDialog';
import { RecordStopDialog, StopEditDialog, type StopEditMode } from '@/components/mes/StopDialogs';
import { RowActions, type RowAction } from '@/components/table/RowActions';
import { useProductionAccess } from '@/hooks/useProductionAccess';
import { JustifyDialog } from '@/components/mes/JustifyDialog';
import { PageHeader } from '@/components/ui/page-header';
import { daysAgoIso } from '@/lib/verticals';

const PANEL = 'overflow-hidden rounded-lg border bg-card max-sm:overflow-visible max-sm:border-0 max-sm:bg-transparent';
const EMPTY = 'rounded-lg border bg-card';
const None = () => <span className="text-muted-foreground">–</span>;

/** Stops: where the time went (Pareto, MTBF/MTTR), the stops to justify, the reasons, how stops are detected. */
const DowntimePage = () => {
    const { t } = useTranslation();
    const { isAdmin } = useAuthStore();
    return (
        <div className="space-y-6">
            <PageHeader title={t('mes.downtime.title')} description={t('vx.downtime.help')} />
            <Tabs defaultValue="pareto">
                <TabsList>
                    <TabsTrigger value="pareto">{t('vx.downtime.tab_analysis')}</TabsTrigger>
                    <TabsTrigger value="events">{t('mes.downtime.tab_events')}</TabsTrigger>
                    <TabsTrigger value="reasons">{t('mes.downtime.tab_reasons')}</TabsTrigger>
                    {isAdmin() && <TabsTrigger value="detectors">{t('mes.downtime.tab_detectors')}</TabsTrigger>}
                </TabsList>
                <TabsContent value="pareto"><ParetoTab /></TabsContent>
                <TabsContent value="events"><EventsTab /></TabsContent>
                <TabsContent value="reasons"><ReasonsTab /></TabsContent>
                {isAdmin() && <TabsContent value="detectors"><DetectorsTab /></TabsContent>}
            </Tabs>
        </div>
    );
};

const EVENT_COLUMNS = ['machine', 'start', 'duration', 'reason', 'order', 'shift'] as const;

function EventsTab() {
    const { t } = useTranslation();
    const [machine, setMachine] = useState<number | ''>('');
    const [onlyOpen, setOnlyOpen] = useState(false);
    const [search, setSearch] = useState('');
    const [justifying, setJustifying] = useState<DowntimeEvent | null>(null);
    const [recording, setRecording] = useState(false);
    const [editing, setEditing] = useState<{ stop: DowntimeEvent; mode: StopEditMode } | null>(null);
    const [ask, setAsk] = useState<ReasonAsk | null>(null);
    const { isAdmin } = useAuthStore();
    const { manage, operate } = useProductionAccess('downtime');
    const qc = useQueryClient();
    const takeAway = useMutation({
        mutationFn: ({ id, reason }: { id: number; reason: string }) => mesApi.voidDowntime(id, reason),
        onSuccess: () => { ['mes-downtime', 'mes-pareto', 'mes-reliability', 'mes-stop-changes'].forEach((k) => void qc.invalidateQueries({ queryKey: [k] })); showApiSuccess(t('prod.stop.voided')); },
        onError: (e) => showApiError(e, t('prod.stop.void_failed')),
    });
    const rowActions = (e: DowntimeEvent): RowAction[] => [
        ...(operate ? [{ id: 'justify', label: t(e.reason_name ? 'prod.stop.change_reason' : 'mes.downtime.justify'), primary: !e.reason_name, onSelect: () => setJustifying(e) }] : []),
        ...(manage ? [
            { id: 'correct', label: t('prod.stop.correct'), onSelect: () => setEditing({ stop: e, mode: 'correct' as const }) },
            { id: 'split', label: t('prod.stop.split'), onSelect: () => setEditing({ stop: e, mode: 'split' as const }) },
        ] : []),
        { id: 'history', label: t('prod.stop.history'), onSelect: () => setEditing({ stop: e, mode: 'history' as const }) },
        ...(manage && e.end_at ? [{ id: 'void', label: t('prod.stop.void'), destructive: true, separatorBefore: true, onSelect: () => setAsk({
            title: t('prod.stop.void_title'), description: t('prod.stop.void_hint'), confirm: t('prod.stop.void'), required: true, destructive: true,
            onConfirm: (reason) => takeAway.mutate({ id: e.id, reason }),
        }) }] : []),
    ];
    // The stops' own fields: columns, filters and sort on the server.
    const custom = useCustomList('downtime_event');
    const list = useCursorList(['mes-downtime', machine, onlyOpen, custom.query],
        (cursor) => mesApi.downtimePage({ asset_id: machine || undefined, unjustified: onlyOpen }, custom.query, cursor),
        { refetchInterval: 10_000 });
    const { rows: events, isLoading, error, refetch } = list;
    const cols = useColumnVisibility('downtime-events', [...EVENT_COLUMNS.map((id) => ({
        id, label: t(id === 'machine' ? 'mes.machine' : `mes.downtime.${id}`), locked: id === 'start',
    })), ...custom.columns]);
    const customShown = custom.defs.filter((d) => cols.isVisible(`cf.${d.key}`));
    const filtered = useMemo(() => {
        const q = search.trim().toLowerCase();
        if (!q) return events;
        return events.filter((e) => [e.asset_name, e.reason_name, e.order_code, e.shift_name, e.comment].some((v) => v?.toLowerCase().includes(q)));
    }, [events, search]);
    const page = usePagination(filtered, 25);
    const show = cols.isVisible;
    return (
        <div className="space-y-3 pt-3">
            <DataTableToolbar search={search} onSearch={setSearch} searchPlaceholder={t('vx.downtime.search')}
                filters={<>
                    <MachineSelect className="w-56" value={machine} onChange={setMachine} allowAll label={t('mes.machine')} />
                    <FilterChip pressed={onlyOpen} onPressedChange={setOnlyOpen}>{t('mes.downtime.only_unjustified')}</FilterChip>
                    <CustomFilterMenu list={custom} />
                </>}
                actions={<>
                    <CustomCsvButtons entity="downtime_event" query={custom.query} canImport={isAdmin()} onImported={() => void refetch()} />
                    <ColumnVisibilityMenu {...cols} />
                    {operate && <Button onClick={() => setRecording(true)}><Plus size={16} /> {t('prod.stop.record')}</Button>}
                </>} />
            <ActiveCustomFilters list={custom} />
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('vx.downtime.load_failed')}>
                {filtered.length === 0 ? (
                    <EmptyState className={EMPTY} icon={PauseCircle} title={onlyOpen && !search ? t('vx.downtime.all_justified') : events.length ? t('vx.downtime.no_match') : t('vx.downtime.empty')}
                        description={onlyOpen || events.length ? undefined : t('vx.downtime.empty_hint')} />
                ) : (
                    <div>
                        <div className={PANEL}>
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        {show('machine') && <TableHead>{t('mes.machine')}</TableHead>}
                                        <TableHead>{t('mes.downtime.start')}</TableHead>
                                        {show('duration') && <TableHead className="text-right">{t('mes.downtime.duration')}</TableHead>}
                                        {show('reason') && <TableHead>{t('mes.downtime.reason')}</TableHead>}
                                        {show('order') && <TableHead>{t('mes.downtime.order')}</TableHead>}
                                        {show('shift') && <TableHead>{t('mes.downtime.shift')}</TableHead>}
                                        {customShown.map((d) => <CustomSortHead key={d.key} d={d} list={custom} />)}
                                        <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {page.visible.map((e) => (
                                        <TableRow key={e.id}>
                                            {show('machine') && <TableCell className="font-medium">{e.asset_name}</TableCell>}
                                            <TableCell className="whitespace-nowrap">{fmtWhen(e.start_at)}</TableCell>
                                            {show('duration') && <TableCell className="whitespace-nowrap text-right">{!e.end_at && <StatusBadge tone="critical" className="mr-2">{t('mes.downtime.ongoing')}</StatusBadge>}<span>{formatDuration(e.seconds)}</span></TableCell>}
                                            {show('reason') && <TableCell>{e.reason_name ? <span>{e.reason_name}{e.category === 'planned' && <span className="text-muted-foreground"> ({t('mes.category.planned').toLowerCase()})</span>}</span> : <StatusBadge tone="warning">{t('mes.downtime.to_justify')}</StatusBadge>}</TableCell>}
                                            {show('order') && <TableCell>{e.order_code || <None />}</TableCell>}
                                            {show('shift') && <TableCell>{e.shift_name || <None />}</TableCell>}
                                            {customShown.map((d) => <TableCell key={d.key}><CustomFieldValue def={d} value={e.custom?.[d.key]} lang={custom.lang} /></TableCell>)}
                                            <TableCell><RowActions label={`${e.asset_name}, ${fmtWhen(e.start_at)}`} actions={rowActions(e)} /></TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                        <DataTablePagination {...page} more={list} />
                    </div>
                )}
            </QueryState>
            <RecordStopDialog open={recording} machine={machine} onClose={() => setRecording(false)} />
            <StopEditDialog edit={editing} onClose={() => setEditing(null)} />
            <ReasonDialog ask={ask} onClose={() => setAsk(null)} />
            <JustifyDialog event={justifying} onClose={() => setJustifying(null)} />
        </div>
    );
}

function ParetoTab() {
    const { t } = useTranslation();
    const [groupBy, setGroupBy] = useState('reason');
    const [machine, setMachine] = useState<number | ''>('');
    const [days, setDays] = useState(7);
    const from = useMemo(() => daysAgoIso(days), [days]);
    const { data, isLoading, error, refetch } = useQuery({
        queryKey: ['mes-pareto', groupBy, machine, days],
        queryFn: () => mesApi.pareto({ group_by: groupBy, asset_id: machine || undefined, from }),
    });
    const { data: rel } = useQuery({
        queryKey: ['mes-reliability', machine, days],
        queryFn: () => mesApi.reliability({ asset_id: machine || undefined, from }),
    });
    const { data: micro = [] } = useQuery({
        queryKey: ['mes-micro-stops', machine, days],
        queryFn: () => mesApi.microStops({ asset_id: machine || undefined, from }),
    });
    const label = (b: { key: string; label: string }) =>
        b.key === 'unjustified' || b.key === 'unjustified_stop' ? t('mes.downtime.to_justify')
            : groupBy === 'category' ? t(`mes.category.${b.key}`) : groupBy === 'loss' ? (b.key ? t(`mes.loss.${b.key}`, b.label) : t('vx.reasons.no_loss')) : b.label || t('mes.downtime.no_shift');
    return (
        <div className="space-y-6 pt-3">
            <Toolbar>
                <Segmented className="[&>button]:shrink-0 [&>button]:basis-auto" label={t('vx.period')} value={days} onValueChange={setDays}
                    options={[1, 7, 30, 90].map((d) => ({ value: d, label: t('vx.downtime.days', { count: d }), title: t('mes.last_days', { count: d }) }))} />
                <MachineSelect className="sm:w-56" value={machine} onChange={setMachine} allowAll label={t('mes.machine')} />
            </Toolbar>
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('vx.downtime.load_failed')} skeleton="cards">
                <KpiGrid className="md:grid-cols-5 xl:grid-cols-5">
                    <Figure label={t('mes.downtime.duration')} value={formatDuration(data?.seconds ?? 0)} />
                    <Figure label={t('mes.downtime.stops')} value={fmtNum(data?.stops ?? 0)} />
                    <Figure label={t('mes.downtime.to_justify')} value={fmtNum(data?.unjustified_stops ?? 0)} tone={data?.unjustified_stops ? 'warn' : undefined} help={t('vx.downtime.kpi.unjustified')} />
                    <Figure label="MTBF" value={rel?.failures ? formatDuration(rel.mtbf_seconds) : '–'} help={t('vx.downtime.kpi.mtbf')} />
                    <Figure className="max-md:col-span-2" label="MTTR" value={rel?.failures ? formatDuration(rel.mttr_seconds) : '–'} help={t('vx.downtime.kpi.mttr')} />
                </KpiGrid>
                <section className="mt-6 space-y-3">
                    <div className="flex flex-wrap items-center justify-between gap-3">
                        <h2 className="flex items-center text-base font-semibold">{t('vx.downtime.pareto_title')}<InfoTip className="-my-1">{t('vx.downtime.pareto_help')}</InfoTip></h2>
                        <div className="flex items-center gap-2">
                            <Label htmlFor="pareto-by" className="font-normal text-muted-foreground">{t('mes.downtime.group_by')}</Label>
                            <NativeSelect id="pareto-by" className="w-40" value={groupBy} onChange={(e) => setGroupBy(e.target.value)}>
                                {['reason', 'machine', 'shift', 'category', 'loss'].map((g) => <option key={g} value={g}>{t(`mes.downtime.by.${g}`)}</option>)}
                            </NativeSelect>
                        </div>
                    </div>
                    {data && data.bars.length > 0 ? <div className={PANEL}><Pareto bars={data.bars} label={label} by={t(`mes.downtime.by.${groupBy}`)} /></div>
                        : <EmptyState className={EMPTY} icon={PauseCircle} title={t('vx.downtime.no_stops_period')} description={t('vx.downtime.empty_hint')} />}
                </section>
                {micro.length > 0 && (
                    <section className="mt-6 space-y-3">
                        <h2 className="flex items-center text-base font-semibold">{t('prod.micro.title')}<InfoTip className="-my-1">{t('prod.micro.help')}</InfoTip></h2>
                        <div className={PANEL}>
                            <Table>
                                <TableHeader><TableRow><TableHead>{t('mes.machine')}</TableHead><TableHead className="text-right">{t('mes.downtime.stops')}</TableHead><TableHead className="text-right">{t('mes.downtime.duration')}</TableHead></TableRow></TableHeader>
                                <TableBody>{micro.map((m) => (
                                    <TableRow key={m.asset_id}><TableCell className="font-medium">{m.asset_name}</TableCell><TableCell className="text-right">{fmtNum(m.stops)}</TableCell><TableCell className="text-right">{formatDuration(m.seconds)}</TableCell></TableRow>
                                ))}</TableBody>
                            </Table>
                        </div>
                    </section>
                )}
            </QueryState>
        </div>
    );
}

function ReasonsTab() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { manageAll: edits } = useProductionAccess('downtime');
    const { data, isLoading, error, refetch } = useQuery({ queryKey: ['mes-reasons'], queryFn: mesApi.reasons });
    const reasons = useMemo(() => data?.reasons ?? [], [data]);
    const rows = useMemo(() => flattenTree(reasonTree(reasons)), [reasons]);
    const [edit, setEdit] = useState<Partial<Reason> | null>(null);
    const refresh = () => qc.invalidateQueries({ queryKey: ['mes-reasons'] });
    const save = useMutation({
        mutationFn: (r: Partial<Reason>) => mesApi.saveReason(r),
        onSuccess: () => { refresh(); setEdit(null); },
        onError: (e) => showApiError(e, t('mes.downtime.reason_failed')),
    });
    const move = useMutation({
        // One reason at a time: the server checks each new parent against the tree as it is.
        mutationFn: async (changes: Reason[]) => {
            for (const c of changes) await mesApi.saveReason(c);
        },
        onMutate: (changes) => {
            qc.setQueryData(['mes-reasons'], (old: typeof data) => old && ({
                ...old, reasons: old.reasons.map((r) => changes.find((c) => c.id === r.id) ?? r),
            }));
        },
        onSuccess: () => showApiSuccess(t('vx.reasons.moved')),
        onError: (e) => showApiError(e, t('mes.downtime.reason_failed')),
        onSettled: refresh,
    });
    const seed = useMutation({ mutationFn: mesApi.seedReasons, onSuccess: refresh, onError: (e) => showApiError(e) });
    const del = useMutation({ mutationFn: (id: number) => mesApi.deleteReason(id), onSuccess: refresh, onError: (e) => showApiError(e) });
    const nextSort = (parent?: number) => (reasons.filter((r) => (r.parent_id || undefined) === parent).reduce((m, r) => Math.max(m, r.sort_order), 0) + 10);
    return (
        <div className="space-y-3 pt-3">
            <div className="flex flex-wrap items-center justify-between gap-3">
                <p className="flex items-center text-sm text-muted-foreground">{t('vx.reasons.help')}{edits && rows.length > 0 && <InfoTip className="-my-1">{t('vx.reasons.help_move')}</InfoTip>}</p>
                {edits && rows.length > 0 && <Button onClick={() => setEdit({ category: 'unplanned', active: true, sort_order: nextSort() })}><Plus size={16} /> {t('mes.downtime.new_reason')}</Button>}
            </div>
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('vx.reasons.load_failed')}>
                {rows.length === 0 ? (
                    <EmptyState className={EMPTY} icon={ListTree} title={t('vx.reasons.empty')} description={t('vx.reasons.empty_hint')}
                        action={edits ? <div className="flex flex-wrap justify-center gap-2">
                            <Button onClick={() => seed.mutate()} disabled={seed.isPending}>{t('mes.downtime.seed')}</Button>
                            <Button variant="outline" onClick={() => setEdit({ category: 'unplanned', active: true, sort_order: nextSort() })}><Plus size={16} /> {t('mes.downtime.new_reason')}</Button>
                        </div> : undefined} />
                ) : (
                    <ReasonTreeEditor reasons={reasons} canEdit={edits} busy={move.isPending}
                        onMove={(c) => move.mutate(c)}
                        onEdit={(r) => setEdit(r)}
                        onAddChild={(p) => setEdit({ parent_id: p.id, category: p.category, oee_loss: p.oee_loss, active: true, sort_order: nextSort(p.id), code: `${p.code}.` })}
                        onDelete={async (r) => {
                            if (await confirmAction({ title: t('mes.downtime.delete_reason', { name: r.name }), destructive: true })) del.mutate(r.id);
                        }} />
                )}
            </QueryState>
            <Dialog open={!!edit} onOpenChange={(o) => !o && setEdit(null)}>
                <DialogContent className="max-w-xl">
                    <DialogHeader><DialogTitle>{edit?.id ? t('mes.downtime.edit_reason') : t('mes.downtime.new_reason')}</DialogTitle></DialogHeader>
                    {edit && (
                        <div className="space-y-5">
                            <FieldGroup title={t('vx.reasons.group_operator')}>
                                <Field label={t('mes.downtime.name')}><Input value={edit.name ?? ''} onChange={(e) => setEdit({ ...edit, name: e.target.value })} placeholder={t('vx.reasons.name_placeholder')} /></Field>
                                <Field label={t('mes.downtime.code')}><Input value={edit.code ?? ''} onChange={(e) => setEdit({ ...edit, code: e.target.value })} placeholder="BRK.MEC" /></Field>
                                <Field label={t('mes.downtime.parent')}>
                                    <NativeSelect value={edit.parent_id ?? ''} onChange={(e) => setEdit({ ...edit, parent_id: e.target.value ? Number(e.target.value) : undefined })}>
                                        <option value="">{t('vx.reasons.root')}</option>
                                        {rows.filter((r) => r.id !== edit.id).map((r) => <option key={r.id} value={r.id}>{'  '.repeat(r.depth)}{r.name} ({r.code})</option>)}
                                    </NativeSelect>
                                </Field>
                                <Field label={t('vx.reasons.color')}>
                                    {/* design-ok: the starting value of a colour the person picks */}
                                    <input type="color" className="h-9 w-20 cursor-pointer rounded-md border bg-background p-1" value={edit.color || '#94a3b8'} onChange={(e) => setEdit({ ...edit, color: e.target.value })} />
                                </Field>
                                <div className="flex items-center gap-3 sm:col-span-2">
                                    <Switch id="reason-active" checked={edit.active !== false} onCheckedChange={(v) => setEdit({ ...edit, active: v })} />
                                    <Label htmlFor="reason-active" className="font-normal">{t('vx.reasons.active_hint')}</Label>
                                </div>
                            </FieldGroup>
                            <FieldGroup title={t('vx.reasons.group_oee')} hint={t('vx.reasons.category_hint')}>
                                <Field label={t('mes.downtime.category')}>
                                    <NativeSelect value={edit.category} onChange={(e) => setEdit({ ...edit, category: e.target.value as Reason['category'] })}>
                                        <option value="unplanned">{t('mes.category.unplanned')}</option>
                                        <option value="planned">{t('mes.category.planned')}</option>
                                    </NativeSelect>
                                </Field>
                                <Field label={t('mes.downtime.oee_loss')}>
                                    <NativeSelect value={edit.oee_loss ?? ''} onChange={(e) => setEdit({ ...edit, oee_loss: e.target.value })}>
                                        <option value="">{t('vx.reasons.no_loss')}</option>
                                        {(data?.oee_losses ?? []).map((l) => <option key={l} value={l}>{t(`mes.loss.${l}`)}</option>)}
                                    </NativeSelect>
                                </Field>
                            </FieldGroup>
                        </div>
                    )}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setEdit(null)}>{t('common.cancel')}</Button>
                        <Button disabled={save.isPending || !edit?.name || !edit?.code} onClick={() => { if (edit) save.mutate(edit); }}>{edit?.id ? t('common.save') : t('vx.reasons.create')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}

function DetectorsTab() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: list = [], isLoading, error, refetch } = useQuery({ queryKey: ['mes-detectors'], queryFn: mesApi.detectors });
    const { data: tags = [] } = useQuery({ queryKey: ['tags-with-hierarchy'], queryFn: tagsApi.getAllWithHierarchy, staleTime: 60_000, enabled: list.some((d) => d.run_tag_id) });
    const tagName = (id?: number) => { const tg = tags.find((x) => x.id === id); return tg?.alias ?? tg?.code ?? `#${id}`; };
    const [asset, setAsset] = useState<number | ''>('');
    const [source, setSource] = useState<'state' | 'run_tag'>('state');
    const [runTag, setRunTag] = useState<number | ''>('');
    const [minSeconds, setMinSeconds] = useState(60);
    const refresh = () => qc.invalidateQueries({ queryKey: ['mes-detectors'] });
    const save = useMutation({
        mutationFn: () => mesApi.saveDetector({ asset_id: Number(asset), source, run_tag_id: runTag || undefined, min_seconds: minSeconds, enabled: true }),
        onSuccess: () => { refresh(); showApiSuccess(t('mes.downtime.detector_saved')); },
        onError: (e) => showApiError(e, t('mes.downtime.detector_failed')),
    });
    const del = useMutation({ mutationFn: (id: number) => mesApi.deleteDetector(id), onSuccess: refresh, onError: (e) => showApiError(e) });
    return (
        <div className="space-y-4 pt-3">
            <section className="space-y-4 rounded-lg border bg-card p-4" aria-labelledby="new-detector">
                <h2 id="new-detector" className="flex items-center text-base font-semibold">{t('vx.downtime.watch_title')}<InfoTip className="-my-1">{t('mes.downtime.detectors_hint')}</InfoTip></h2>
                <div className="grid items-end gap-4 sm:grid-cols-2 lg:flex lg:flex-wrap">
                    <Field label={t('mes.machine')} className="lg:w-60"><MachineSelect value={asset} onChange={setAsset} /></Field>
                    <Field label={t('mes.downtime.source')} className="lg:w-52">
                        <NativeSelect value={source} onChange={(e) => setSource(e.target.value as 'state' | 'run_tag')}>
                            <option value="state">{t('mes.downtime.source_state')}</option>
                            <option value="run_tag">{t('mes.downtime.source_run_tag')}</option>
                        </NativeSelect>
                    </Field>
                    {source === 'run_tag' && <Field label={t('mes.downtime.run_tag')} className="lg:w-60"><TagSelect value={runTag} onChange={setRunTag} /></Field>}
                    <Field label={t('mes.downtime.min_seconds')} className="lg:w-40"><Input type="number" min={0} value={minSeconds} onChange={(e) => setMinSeconds(Number(e.target.value))} /></Field>
                    <Button disabled={!asset || save.isPending} onClick={() => save.mutate()}>{t('vx.downtime.watch')}</Button>
                </div>
            </section>
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()}>
                {list.length === 0 ? <EmptyState className={EMPTY} icon={PauseCircle} title={t('vx.downtime.no_detectors')} description={t('vx.downtime.no_detectors_hint')} /> : (
                    <div className={PANEL}>
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('mes.machine')}</TableHead>
                                    <TableHead>{t('mes.downtime.source')}</TableHead>
                                    <TableHead className="text-right">{t('mes.downtime.min_seconds')}</TableHead>
                                    <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {list.map((d) => (
                                    <TableRow key={d.id}>
                                        <TableCell className="font-medium">{d.asset_name}</TableCell>
                                        <TableCell>{d.source === 'state' ? t('mes.downtime.source_state') : <span>{t('mes.downtime.source_run_tag')} <span className="text-muted-foreground">({tagName(d.run_tag_id)})</span></span>}</TableCell>
                                        <TableCell className="text-right">{fmtNum(d.min_seconds)}</TableCell>
                                        <TableCell className="text-right"><IconButton size="sm" icon={Trash2} label={t('common.delete')} onClick={() => del.mutate(d.id)} /></TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                )}
            </QueryState>
        </div>
    );
}

export default DowntimePage;
