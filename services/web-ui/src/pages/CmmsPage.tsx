import { useMemo, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ClipboardList, Package, Plus, Wrench } from '@/components/icons';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Switch } from '@/components/ui/switch';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { ColumnVisibilityMenu, DataTablePagination, DataTableToolbar } from '@/components/ui/data-table';
import { useColumnVisibility, usePagination } from '@/hooks/useDataTable';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { cmmsApi, type WOPriority } from '@/api/buildings';
import { PriorityBadge, StatusBadge, Tile } from '@/components/buildings/common';
import WorkOrderDetail from '@/components/buildings/WorkOrderDetail';
import { CustomFieldsForm } from '@/components/custom-fields/CustomFieldsForm';
import { CustomFieldValue } from '@/components/custom-fields/CustomFieldValue';
import { ActiveCustomFilters, CustomFilterMenu, CustomSortHead } from '@/components/custom-fields/CustomListTools';
import { CustomCsvButtons } from '@/components/custom-fields/CustomCsvButtons';
import { useCustomForm } from '@/components/custom-fields/useCustomForm';
import { useCustomList } from '@/components/custom-fields/useCustomList';
import { useAuthStore } from '@/stores/useAuthStore';
import { apiError, lastDays, money, num, PRIORITY_ORDER } from '@/lib/buildings';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { PageHeader } from '@/components/ui/page-header';
import { NativeSelect } from '@/components/ui/native-select';

// The work orders: active first by priority, the backlog and the month's
// figures; a new one by hand; one in full in a dialog.

function NewWorkOrder({ onClose }: { onClose: (id?: number) => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const assets = useQuery({ queryKey: ['cmms-assets'], queryFn: () => cmmsApi.assets() });
    const [title, setTitle] = useState('');
    const [description, setDescription] = useState('');
    const [asset, setAsset] = useState('');
    const [priority, setPriority] = useState<WOPriority>('medium');
    const [assignee, setAssignee] = useState('');
    const [steps, setSteps] = useState('');
    const cf = useCustomForm('work_order', { state: 'open' });
    const save = useMutation({
        mutationFn: () => cmmsApi.create({ title, description, asset_id: asset ? Number(asset) : null, priority, assignee,
            checklist: steps.split('\n').map(s => s.trim()).filter(Boolean), custom: cf.payload() }),
        onSuccess: w => {
            qc.invalidateQueries({ queryKey: ['cmms-wos'] });
            onClose(w.id);
        },
        onError: e => { if (!cf.serverErrors(e)) toast.error(apiError(e)); },
    });
    return (
        <Dialog open onOpenChange={o => !o && onClose()}>
            <DialogContent className="max-h-[92vh] max-w-xl overflow-y-auto">
                <DialogHeader><DialogTitle>{t('bld.cmms.new')}</DialogTitle></DialogHeader>
                <div className="grid grid-cols-2 gap-3 text-sm">
                    <div className="col-span-2"><Label>{t('bld.cmms.title_field')}</Label><Input value={title} onChange={e => setTitle(e.target.value)} /></div>
                    <div className="col-span-2"><Label>{t('bld.cmms.description')}</Label><Textarea rows={3} value={description} onChange={e => setDescription(e.target.value)} /></div>
                    <div>
                        <Label>{t('bld.cmms.asset')}</Label>
                        <NativeSelect className="w-full" value={asset} onChange={e => setAsset(e.target.value)}>
                            <option value="">—</option>
                            {(assets.data ?? []).map(a => <option key={a.id} value={a.id}>{a.code} · {a.name}</option>)}
                        </NativeSelect>
                    </div>
                    <div>
                        <Label>{t('bld.cmms.priority_field')}</Label>
                        <NativeSelect className="w-full" value={priority} onChange={e => setPriority(e.target.value as WOPriority)}>
                            {PRIORITY_ORDER.map(p => <option key={p} value={p}>{t(`bld.cmms.priority.${p}`)}</option>)}
                        </NativeSelect>
                    </div>
                    <div className="col-span-2"><Label>{t('bld.cmms.assignee')}</Label><Input value={assignee} onChange={e => setAssignee(e.target.value)} /></div>
                    <div className="col-span-2"><Label>{t('bld.cmms.checklist_lines')}</Label><Textarea rows={3} value={steps} placeholder={t('vx.cmms.steps_placeholder')} onChange={e => setSteps(e.target.value)} /></div>
                </div>
                {cf.has && <div className="border-t pt-4"><CustomFieldsForm {...cf.formProps} idPrefix="wo-cf" /></div>}
                <DialogFooter>
                    <Button variant="outline" onClick={() => onClose()}>{t('common.cancel')}</Button>
                    <Button onClick={() => { if (cf.validate()) save.mutate(); }} disabled={!title || save.isPending}>{t('bld.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

export default function CmmsPage() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const [params, setParams] = useSearchParams();
    const [creating, setCreating] = useState(false);
    const [onlyActive, setOnlyActive] = useState(true);
    const open = Number(params.get('wo')) || null;
    const isAdmin = useAuthStore().isAdmin();
    // The work orders' own fields: columns, filters and sort on the server.
    const custom = useCustomList('work_order', !!selectedOrgId);
    const wos = useQuery({
        queryKey: ['cmms-wos', selectedOrgId, onlyActive, custom.query],
        queryFn: () => cmmsApi.workOrders(onlyActive ? { status: 'open,assigned,in_progress,on_hold' } : {}, custom.query),
        enabled: !!selectedOrgId,
        refetchInterval: 30_000,
    });
    const [search, setSearch] = useState('');
    const rows = useMemo(() => {
        const q = search.trim().toLowerCase();
        return (wos.data ?? []).filter(w => !q || [w.number, w.title, w.asset, w.assignee].some(v => v?.toLowerCase().includes(q)));
    }, [wos.data, search]);
    const page = usePagination(rows, 25);
    const cols = useColumnVisibility('cmms-work-orders', [...['asset', 'priority', 'status', 'assignee', 'source', 'total'].map(id => ({
        id, label: t(id === 'asset' ? 'bld.cmms.asset' : id === 'priority' ? 'bld.cmms.priority_field' : id === 'status' ? 'bld.cmms.status_field' : `bld.cmms.${id}`),
    })), ...custom.columns]);
    const customShown = custom.defs.filter(d => cols.isVisible(`cf.${d.key}`));
    const vis = cols.isVisible;
    const month = lastDays(30);
    const kpis = useQuery({ queryKey: ['cmms-kpis', selectedOrgId], queryFn: () => cmmsApi.kpis(month.from, month.to), enabled: !!selectedOrgId });
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('bld.pick_org')}</p>;
    const k = kpis.data;
    const lang = i18n.language;
    const show = (id: number | null) => setParams(id ? { wo: String(id) } : {});
    return (
        <div className="space-y-4">
            <PageHeader
                title={t('bld.cmms.title')}
                icon={ClipboardList}
                description={t('vx.cmms.help')}
                secondaryActions={<>
                    <Button asChild size="sm" variant="outline" className="gap-1"><Link to="/cmms/assets"><Wrench className="size-4" />{t('bld.cmms.assets')}</Link></Button>
                    <Button asChild size="sm" variant="outline" className="gap-1"><Link to="/cmms/parts"><Package className="size-4" />{t('bld.cmms.parts')}</Link></Button>
                </>}
                actions={<Button size="sm" onClick={() => setCreating(true)}><Plus className="mr-1 size-4" />{t('bld.cmms.new')}</Button>}
            />
            <div className="grid grid-cols-2 md:grid-cols-6 gap-3">
                <Tile label={t('bld.cmms.backlog')} value={String(k?.backlog.open ?? '—')} period={t('vx.now')} help={t('vx.cmms.kpi.backlog')} />
                <Tile label={t('bld.cmms.overdue')} value={String(k?.backlog.overdue ?? '—')} tone={k?.backlog.overdue ? 'bad' : undefined} period={t('vx.now')} help={t('vx.cmms.kpi.overdue')} />
                <Tile label={t('bld.cmms.completed_30')} value={String(k?.completed ?? '—')} period={t('bld.last_days', { count: 30 })} />
                <Tile label={t('bld.cmms.preventive_share')} value={num(k?.preventive_share, lang, 1)} unit="%" period={t('bld.last_days', { count: 30 })} help={t('vx.cmms.kpi.preventive')} />
                <Tile label={t('bld.cmms.cost_30')} value={money((k?.labor_cost ?? 0) + (k?.parts_cost ?? 0), lang)} period={t('bld.last_days', { count: 30 })} help={t('vx.cmms.kpi.cost')} />
                <Tile label={t('bld.cmms.mttr')} value={num(k?.reliability[0]?.mttr_hours, lang, 1)} unit="h" period={t('bld.last_days', { count: 30 })} help={t('vx.downtime.kpi.mttr')} />
            </div>
            <DataTableToolbar search={search} onSearch={setSearch} searchPlaceholder={t('vx.cmms.search')}
                filters={<>
                    <label className="flex min-h-9 items-center gap-2 text-sm"><Switch checked={onlyActive} onCheckedChange={setOnlyActive} />{t('bld.cmms.only_active')}</label>
                    <CustomFilterMenu list={custom} />
                </>}
                actions={<>
                    <CustomCsvButtons entity="work_order" query={custom.query} canImport={isAdmin} onImported={() => void wos.refetch()} />
                    <ColumnVisibilityMenu {...cols} />
                </>} />
            <ActiveCustomFilters list={custom} />
            <QueryState isLoading={wos.isLoading} error={wos.error} onRetry={() => void wos.refetch()} errorTitle={t('vx.cmms.load_failed')}>
                {rows.length === 0 ? (
                    <EmptyState icon={ClipboardList} title={search ? t('vx.cmms.no_match') : onlyActive ? t('vx.cmms.none_active') : t('vx.cmms.empty')}
                        description={search ? undefined : t('vx.cmms.empty_hint')}
                        action={!search ? <Button size="sm" onClick={() => setCreating(true)}><Plus className="mr-1 size-4" />{t('bld.cmms.new')}</Button> : undefined} />
                ) : (
                    <>
                        <div className="overflow-x-auto rounded-md border">
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('bld.cmms.number')}</TableHead>
                                        <TableHead>{t('bld.cmms.title_field')}</TableHead>
                                        {vis('asset') && <TableHead>{t('bld.cmms.asset')}</TableHead>}
                                        {vis('priority') && <TableHead>{t('bld.cmms.priority_field')}</TableHead>}
                                        {vis('status') && <TableHead>{t('bld.cmms.status_field')}</TableHead>}
                                        {vis('assignee') && <TableHead>{t('bld.cmms.assignee')}</TableHead>}
                                        {vis('source') && <TableHead>{t('bld.cmms.source')}</TableHead>}
                                        {vis('total') && <TableHead className="text-right">{t('bld.cmms.total')}</TableHead>}
                                        {customShown.map(d => <CustomSortHead key={d.key} d={d} list={custom} />)}
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {page.visible.map(w => (
                                        <TableRow key={w.id} className="cursor-pointer" onClick={() => show(w.id)}>
                                            <TableCell className="font-mono text-xs">{w.number}</TableCell>
                                            <TableCell className="font-medium">{w.title}</TableCell>
                                            {vis('asset') && <TableCell>{w.asset || '—'}</TableCell>}
                                            {vis('priority') && <TableCell><PriorityBadge priority={w.priority} /></TableCell>}
                                            {vis('status') && <TableCell><StatusBadge status={w.status} /></TableCell>}
                                            {vis('assignee') && <TableCell>{w.assignee || '—'}</TableCell>}
                                            {vis('source') && <TableCell>{t(`bld.cmms.source_name.${w.source}`)}</TableCell>}
                                            {vis('total') && <TableCell className="text-right tabular-nums">{money(w.total_cost, lang)}</TableCell>}
                                            {customShown.map(d => <TableCell key={d.key}><CustomFieldValue def={d} value={w.custom?.[d.key]} lang={custom.lang} /></TableCell>)}
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                        <DataTablePagination {...page} />
                    </>
                )}
            </QueryState>
            {open && (
                <Dialog open onOpenChange={o => !o && show(null)}>
                    <DialogContent className="max-w-3xl max-h-[90vh] overflow-y-auto">
                        <DialogHeader><DialogTitle>{t('bld.cmms.work_order')}</DialogTitle></DialogHeader>
                        <WorkOrderDetail id={open} />
                    </DialogContent>
                </Dialog>
            )}
            {creating && <NewWorkOrder onClose={id => { setCreating(false); if (id) show(id); }} />}
        </div>
    );
}
