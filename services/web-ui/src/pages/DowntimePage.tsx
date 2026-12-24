import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import ReactECharts from 'echarts-for-react';
import { ListTree, PauseCircle, Plus, Trash2 } from '@/components/icons';

import { mesApi, type DowntimeEvent, type Reason } from '@/api/mes';
import { useAuthStore } from '@/stores/useAuthStore';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { flattenTree, formatDuration, paretoOption, reasonTree } from '@/lib/mes';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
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
import { Field, Figure, MachineSelect, TagSelect } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';
import ReasonTreeEditor from '@/components/mes/ReasonTreeEditor';
import { fmtTime } from '@/lib/mesFormat';
import { JustifyDialog } from '@/components/mes/JustifyDialog';
import { PageHeader } from '@/components/ui/page-header';
import { useChartTheme } from '@/hooks/useChartTheme';
import { daysAgoIso } from '@/lib/verticals';

/** Stops: where the time went (Pareto, MTBF/MTTR), the stops to justify, the reasons, how stops are detected. */
const DowntimePage = () => {
    const { t } = useTranslation();
    const { isAdmin } = useAuthStore();
    return (
        <div className="space-y-6">
            <PageHeader title={t('mes.downtime.title')} icon={PauseCircle} description={t('vx.downtime.help')} />
            <Tabs defaultValue="pareto">
                <TabsList className="flex-wrap">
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
    const { isAdmin } = useAuthStore();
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
                    <div className="w-64"><MachineSelect value={machine} onChange={setMachine} allowAll /></div>
                    <label className="flex min-h-9 items-center gap-2 text-sm"><Switch checked={onlyOpen} onCheckedChange={setOnlyOpen} /> {t('mes.downtime.only_unjustified')}</label>
                    <CustomFilterMenu list={custom} />
                </>}
                actions={<>
                    <CustomCsvButtons entity="downtime_event" query={custom.query} canImport={isAdmin()} onImported={() => void refetch()} />
                    <ColumnVisibilityMenu {...cols} />
                </>} />
            <ActiveCustomFilters list={custom} />
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('vx.downtime.load_failed')}>
                {filtered.length === 0 ? (
                    <EmptyState icon={PauseCircle} title={onlyOpen ? t('vx.downtime.all_justified') : t('vx.downtime.empty')}
                        description={onlyOpen ? undefined : t('vx.downtime.empty_hint')} />
                ) : (
                    <>
                        <div className="overflow-x-auto rounded-md border">
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        {show('machine') && <TableHead>{t('mes.machine')}</TableHead>}
                                        <TableHead>{t('mes.downtime.start')}</TableHead>
                                        {show('duration') && <TableHead>{t('mes.downtime.duration')}</TableHead>}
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
                                            <TableCell className="whitespace-nowrap">{fmtTime(e.start_at)}</TableCell>
                                            {show('duration') && <TableCell className="whitespace-nowrap tabular-nums">{formatDuration(e.seconds)}{!e.end_at && <StatusBadge tone="critical" pulse className="ml-2">{t('mes.downtime.ongoing')}</StatusBadge>}</TableCell>}
                                            {show('reason') && <TableCell>{e.reason_name ? <>{e.reason_name} <span className="text-xs text-muted-foreground">({t(`mes.category.${e.category}`)})</span></> : <StatusBadge tone="warning">{t('mes.downtime.to_justify')}</StatusBadge>}</TableCell>}
                                            {show('order') && <TableCell>{e.order_code || '—'}</TableCell>}
                                            {show('shift') && <TableCell>{e.shift_name || '—'}</TableCell>}
                                            {customShown.map((d) => <TableCell key={d.key}><CustomFieldValue def={d} value={e.custom?.[d.key]} lang={custom.lang} /></TableCell>)}
                                            <TableCell className="text-right"><Button size="sm" variant={e.reason_name ? 'ghost' : 'outline'} onClick={() => setJustifying(e)}>{e.reason_name ? t('common.edit') : t('mes.downtime.justify')}</Button></TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                        <DataTablePagination {...page} more={list} />
                    </>
                )}
            </QueryState>
            <JustifyDialog event={justifying} onClose={() => setJustifying(null)} />
        </div>
    );
}

function ParetoTab() {
    const { t } = useTranslation();
    const ct = useChartTheme();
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
    const label = (b: { key: string; label: string }) =>
        b.key === 'unjustified' || b.key === 'unjustified_stop' ? t('mes.downtime.to_justify')
            : groupBy === 'category' ? t(`mes.category.${b.key}`) : b.label || t('mes.downtime.no_shift');
    const period = t('mes.last_days', { count: days });
    return (
        <div className="space-y-4 pt-3">
            <div className="grid gap-3 rounded-lg border bg-card p-3 sm:grid-cols-3">
                <Field label={t('mes.downtime.group_by')}>
                    <NativeSelect className="w-full" value={groupBy} onChange={(e) => setGroupBy(e.target.value)}>
                        {['reason', 'machine', 'shift', 'category', 'loss'].map((g) => <option key={g} value={g}>{t(`mes.downtime.by.${g}`)}</option>)}
                    </NativeSelect>
                </Field>
                <Field label={t('mes.machine')}><MachineSelect value={machine} onChange={setMachine} allowAll /></Field>
                <Field label={t('vx.period')}>
                    <NativeSelect className="w-full" value={days} onChange={(e) => setDays(Number(e.target.value))}>
                        {[1, 7, 30, 90].map((d) => <option key={d} value={d}>{t('mes.last_days', { count: d })}</option>)}
                    </NativeSelect>
                </Field>
            </div>
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('vx.downtime.load_failed')} skeleton="cards">
                <div className="grid grid-cols-2 gap-3 md:grid-cols-5">
                    <Figure label={t('mes.downtime.stops')} value={String(data?.stops ?? 0)} period={period} />
                    <Figure label={t('mes.downtime.duration')} value={formatDuration(data?.seconds ?? 0)} period={period} />
                    <Figure label={t('mes.downtime.to_justify')} value={String(data?.unjustified_stops ?? 0)} tone={data?.unjustified_stops ? 'warn' : undefined} period={period}
                        help={t('vx.downtime.kpi.unjustified')} />
                    <Figure label="MTBF" value={rel?.failures ? formatDuration(rel.mtbf_seconds) : '—'} period={period} help={t('vx.downtime.kpi.mtbf')} />
                    <Figure label="MTTR" value={rel?.failures ? formatDuration(rel.mttr_seconds) : '—'} period={period} help={t('vx.downtime.kpi.mttr')} />
                </div>
                {data && data.bars.length > 0 ? (
                    <div className="rounded-lg border bg-card p-3">
                        <h3 className="mb-1 text-sm font-semibold">{t('vx.downtime.pareto_title')}</h3>
                        <p className="mb-2 text-xs text-muted-foreground">{t('vx.downtime.pareto_help')}</p>
                        <ReactECharts style={{ height: 360 }} notMerge option={paretoOption(data.bars, label, { minutes: t('mes.downtime.minutes'), cumulative: t('mes.downtime.cumulative') }, ct)} />
                    </div>
                ) : (
                    <EmptyState icon={PauseCircle} title={t('vx.downtime.no_stops_period')} description={t('vx.downtime.empty_hint')} />
                )}
            </QueryState>
        </div>
    );
}

function ReasonsTab() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { isAdmin } = useAuthStore();
    const { data, isLoading, error, refetch } = useQuery({ queryKey: ['mes-reasons'], queryFn: mesApi.reasons });
    const reasons = useMemo(() => data?.reasons ?? [], [data]);
    const rows = useMemo(() => flattenTree(reasonTree(reasons)), [reasons]);
    const [edit, setEdit] = useState<Partial<Reason> | null>(null);
    const refresh = () => qc.invalidateQueries({ queryKey: ['mes-reasons'] });
    const save = useMutation({
        mutationFn: () => mesApi.saveReason(edit!),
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
            <div className="flex flex-wrap items-center justify-between gap-2">
                <p className="max-w-3xl text-sm text-muted-foreground">{t('vx.reasons.help')}</p>
                {isAdmin() && (
                    <div className="flex gap-2">
                        {rows.length === 0 && <Button variant="outline" onClick={() => seed.mutate()} disabled={seed.isPending}>{t('mes.downtime.seed')}</Button>}
                        <Button className="gap-2" onClick={() => setEdit({ category: 'unplanned', active: true, sort_order: nextSort() })}><Plus size={16} /> {t('mes.downtime.new_reason')}</Button>
                    </div>
                )}
            </div>
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('vx.reasons.load_failed')}>
                {rows.length === 0 ? (
                    <EmptyState icon={ListTree} title={t('vx.reasons.empty')} description={t('vx.reasons.empty_hint')}
                        action={isAdmin() ? <Button variant="outline" onClick={() => seed.mutate()} disabled={seed.isPending}>{t('mes.downtime.seed')}</Button> : undefined} />
                ) : (
                    <ReasonTreeEditor reasons={reasons} canEdit={isAdmin()} busy={move.isPending}
                        onMove={(c) => move.mutate(c)}
                        onEdit={(r) => setEdit(r)}
                        onAddChild={(p) => setEdit({ parent_id: p.id, category: p.category, oee_loss: p.oee_loss, active: true, sort_order: nextSort(p.id), code: `${p.code}.` })}
                        onDelete={async (r) => {
                            if (await confirmAction({ title: t('mes.downtime.delete_reason', { name: r.name }), destructive: true })) del.mutate(r.id);
                        }} />
                )}
            </QueryState>
            <Dialog open={!!edit} onOpenChange={(o) => !o && setEdit(null)}>
                <DialogContent>
                    <DialogHeader><DialogTitle>{edit?.id ? t('mes.downtime.edit_reason') : t('mes.downtime.new_reason')}</DialogTitle></DialogHeader>
                    {edit && (
                        <div className="grid gap-3 sm:grid-cols-2">
                            <Field label={t('mes.downtime.name')}><Input value={edit.name ?? ''} onChange={(e) => setEdit({ ...edit, name: e.target.value })} placeholder={t('vx.reasons.name_placeholder')} /></Field>
                            <Field label={t('mes.downtime.code')}><Input value={edit.code ?? ''} onChange={(e) => setEdit({ ...edit, code: e.target.value })} placeholder="BRK.MEC" /></Field>
                            <Field label={t('mes.downtime.parent')}>
                                <NativeSelect className="w-full" value={edit.parent_id ?? ''} onChange={(e) => setEdit({ ...edit, parent_id: e.target.value ? Number(e.target.value) : undefined })}>
                                    <option value="">{t('vx.reasons.root')}</option>
                                    {rows.filter((r) => r.id !== edit.id).map((r) => <option key={r.id} value={r.id}>{'  '.repeat(r.depth)}{r.name} ({r.code})</option>)}
                                </NativeSelect>
                            </Field>
                            <Field label={t('mes.downtime.category')}>
                                <NativeSelect className="w-full" value={edit.category} onChange={(e) => setEdit({ ...edit, category: e.target.value as Reason['category'] })}>
                                    <option value="unplanned">{t('mes.category.unplanned')}</option>
                                    <option value="planned">{t('mes.category.planned')}</option>
                                </NativeSelect>
                            </Field>
                            <Field label={t('mes.downtime.oee_loss')}>
                                <NativeSelect className="w-full" value={edit.oee_loss ?? ''} onChange={(e) => setEdit({ ...edit, oee_loss: e.target.value })}>
                                    <option value="">—</option>
                                    {(data?.oee_losses ?? []).map((l) => <option key={l} value={l}>{t(`mes.loss.${l}`)}</option>)}
                                </NativeSelect>
                            </Field>
                            <Field label={t('vx.reasons.color')}>
                                <input type="color" className="h-9 w-full cursor-pointer rounded-md border bg-background p-1" value={edit.color || '#94a3b8'} onChange={(e) => setEdit({ ...edit, color: e.target.value })} />
                            </Field>
                            <label className="flex items-center gap-2 text-sm sm:col-span-2"><Switch checked={edit.active !== false} onCheckedChange={(v) => setEdit({ ...edit, active: v })} /> {t('vx.reasons.active_hint')}</label>
                            <p className="text-xs text-muted-foreground sm:col-span-2">{t('vx.reasons.category_hint')}</p>
                        </div>
                    )}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setEdit(null)}>{t('common.cancel')}</Button>
                        <Button disabled={save.isPending || !edit?.name || !edit?.code} onClick={() => save.mutate()}>{t('common.save')}</Button>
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
            <p className="max-w-3xl text-sm text-muted-foreground">{t('mes.downtime.detectors_hint')}</p>
            <div className="grid items-end gap-3 rounded-lg border bg-card p-3 sm:grid-cols-5">
                <Field label={t('mes.machine')}><MachineSelect value={asset} onChange={setAsset} /></Field>
                <Field label={t('mes.downtime.source')}>
                    <NativeSelect className="w-full" value={source} onChange={(e) => setSource(e.target.value as 'state' | 'run_tag')}>
                        <option value="state">{t('mes.downtime.source_state')}</option>
                        <option value="run_tag">{t('mes.downtime.source_run_tag')}</option>
                    </NativeSelect>
                </Field>
                {source === 'run_tag' ? <Field label={t('mes.downtime.run_tag')}><TagSelect value={runTag} onChange={setRunTag} /></Field> : <div />}
                <Field label={t('mes.downtime.min_seconds')}><Input type="number" min={0} value={minSeconds} onChange={(e) => setMinSeconds(Number(e.target.value))} /></Field>
                <Button disabled={!asset || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
            </div>
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()}>
                {list.length === 0 ? <EmptyState icon={PauseCircle} title={t('vx.downtime.no_detectors')} description={t('vx.downtime.no_detectors_hint')} /> : (
                    <div className="overflow-x-auto rounded-md border">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('mes.machine')}</TableHead>
                                    <TableHead>{t('mes.downtime.source')}</TableHead>
                                    <TableHead className="text-right">{t('mes.downtime.min_seconds')}</TableHead>
                                    <TableHead />
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {list.map((d) => (
                                    <TableRow key={d.id}>
                                        <TableCell className="font-medium">{d.asset_name}</TableCell>
                                        <TableCell>{d.source === 'state' ? t('mes.downtime.source_state') : `${t('mes.downtime.source_run_tag')} #${d.run_tag_id}`}</TableCell>
                                        <TableCell className="text-right tabular-nums">{d.min_seconds}</TableCell>
                                        <TableCell className="text-right"><Button size="icon" variant="ghost" onClick={() => del.mutate(d.id)} aria-label={t('common.delete')}><Trash2 size={16} /></Button></TableCell>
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
