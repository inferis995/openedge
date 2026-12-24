import { useMemo, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { cmmsApi } from '@/api/buildings';
import WorkOrderCreateDialog from '@/components/buildings/WorkOrderCreateDialog';
import WorkOrderDetail from '@/components/buildings/WorkOrderDetail';
import { DueDate, WorkOrderPriority, WorkOrderRow, WorkOrderStatus } from '@/components/buildings/WorkOrderParts';
import { byDue, isLate } from '@/components/buildings/workOrderDue';
import { CustomCsvButtons } from '@/components/custom-fields/CustomCsvButtons';
import { CustomFieldValue } from '@/components/custom-fields/CustomFieldValue';
import { ActiveCustomFilters, CustomFilterMenu, CustomSortHead } from '@/components/custom-fields/CustomListTools';
import { useCustomList } from '@/components/custom-fields/useCustomList';
import { ClipboardList, Plus } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { ColumnVisibilityMenu, DataTablePagination, DataTableToolbar } from '@/components/ui/data-table';
import { Dialog, DialogContent } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { FilterChip, Segmented } from '@/components/ui/filters';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { useColumnVisibility, usePagination } from '@/hooks/useDataTable';
import { fieldLabel } from '@/lib/customFields';
import { isActive, lastDays, money, num } from '@/lib/buildings';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

// The work orders: what is to do by due date, the late ones first, with the
// backlog and the month's figures above; a new one by hand; one in full in
// a window.

export default function CmmsPage() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const [params, setParams] = useSearchParams();
    const [creating, setCreating] = useState(false);
    const [onlyActive, setOnlyActive] = useState(true);
    const [onlyLate, setOnlyLate] = useState(false);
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
    const sorted = !!custom.sort;
    const found = useMemo(() => {
        const q = search.trim().toLowerCase();
        const list = (wos.data ?? []).filter((w) => !q || [w.number, w.title, w.asset, w.assignee].some((v) => v?.toLowerCase().includes(q)));
        // A custom column sorts on the server: its order is kept.
        return sorted ? list : list.sort(byDue);
    }, [wos.data, search, sorted]);
    const late = found.filter((w) => isLate(w));
    const rows = onlyLate ? late : found;
    const page = usePagination(rows, 25);
    const cols = useColumnVisibility('cmms-work-orders', [
        { id: 'asset', label: t('bld.cmms.asset') },
        { id: 'due', label: t('vx.cmms.due_field') },
        { id: 'priority', label: t('bld.cmms.priority_field') },
        { id: 'status', label: t('bld.cmms.status_field') },
        { id: 'assignee', label: t('bld.cmms.assignee') },
        { id: 'source', label: t('bld.cmms.source') },
        { id: 'total', label: t('bld.cmms.cost_30') },
        ...custom.columns,
    ]);
    const customShown = custom.defs.filter((d) => cols.isVisible(`cf.${d.key}`));
    const vis = cols.isVisible;
    const month = lastDays(30);
    const kpis = useQuery({ queryKey: ['cmms-kpis', selectedOrgId], queryFn: () => cmmsApi.kpis(month.from, month.to), enabled: !!selectedOrgId });
    if (!selectedOrgId) {
        return (
            <div className="space-y-4">
                <PageHeader title={t('bld.cmms.title')} description={t('vx.cmms.help')} />
                <p className="text-sm text-muted-foreground">{t('bld.pick_org')}</p>
            </div>
        );
    }
    const k = kpis.data;
    const lang = i18n.language;
    const show = (id: number | null) => setParams(id ? { wo: String(id) } : {});
    // The mean over every repair of the month, not of one asset.
    const failures = (k?.reliability ?? []).reduce((s, r) => s + r.failures, 0);
    const mttr = failures > 0 ? (k?.reliability ?? []).reduce((s, r) => s + r.repair_hours, 0) / failures : null;
    const lastMonth = t('bld.last_days', { count: 30 });
    const newOrder = <Button onClick={() => setCreating(true)}><Plus className="size-4" aria-hidden />{t('bld.cmms.new')}</Button>;
    const filtering = !!search || onlyLate || custom.active;
    return (
        <div className="flex flex-col gap-4">
            <PageHeader
                title={t('bld.cmms.title')}
                description={t('vx.cmms.help')}
                secondaryActions={<>
                    <Button asChild variant="outline"><Link to="/cmms/assets">{t('bld.cmms.assets')}</Link></Button>
                    <Button asChild variant="outline"><Link to="/cmms/parts">{t('bld.cmms.parts')}</Link></Button>
                </>}
                actions={newOrder}
            />
            {/* On a phone the orders come first and the month's figures after them. */}
            <KpiGrid className="max-sm:order-last">
                <KpiTile label={t('bld.cmms.backlog')} value={k?.backlog.open ?? '—'} period={t('vx.now')} help={t('vx.cmms.kpi.backlog')} />
                <KpiTile label={t('bld.cmms.overdue')} value={k?.backlog.overdue ?? '—'} tone={k?.backlog.overdue ? 'critical' : undefined} period={t('vx.now')} help={t('vx.cmms.kpi.overdue')} />
                <KpiTile label={t('bld.cmms.completed_30')} value={k?.completed ?? '—'} period={lastMonth} />
                <KpiTile label={t('bld.cmms.preventive_share')} value={num(k?.preventive_share, lang, 1)} unit={k && '%'} period={lastMonth} help={t('vx.cmms.kpi.preventive')} />
                <KpiTile label={t('bld.cmms.mttr')} value={num(mttr, lang, 1)} unit={mttr !== null && 'h'} period={lastMonth} help={t('vx.downtime.kpi.mttr')} />
                <KpiTile label={t('bld.cmms.cost_30')} value={k ? money(k.labor_cost + k.parts_cost, lang) : '—'} period={lastMonth} help={t('vx.cmms.kpi.cost')} />
            </KpiGrid>
            <DataTableToolbar search={search} onSearch={setSearch} searchPlaceholder={t('vx.cmms.search')}
                filters={<>
                    <Segmented label={t('vx.cmms.filter_which')} value={onlyActive ? 'active' : 'all'} onValueChange={(v) => setOnlyActive(v === 'active')}
                        options={[{ value: 'active', label: t('vx.cmms.show_active') }, { value: 'all', label: t('vx.cmms.show_all') }]} />
                    <FilterChip pressed={onlyLate} onPressedChange={setOnlyLate} count={wos.data ? late.length : undefined}>{t('bld.cmms.overdue')}</FilterChip>
                    <CustomFilterMenu list={custom} />
                </>}
                actions={<>
                    <CustomCsvButtons entity="work_order" query={custom.query} canImport={isAdmin} onImported={() => void wos.refetch()} />
                    <div className="max-sm:hidden"><ColumnVisibilityMenu {...cols} /></div>
                </>} />
            <ActiveCustomFilters list={custom} />
            <QueryState isLoading={wos.isLoading} error={wos.data ? null : wos.error} onRetry={() => void wos.refetch()} errorTitle={t('vx.cmms.load_failed')}>
                {rows.length === 0 ? (
                    <div className="rounded-lg border bg-card">
                        <EmptyState icon={ClipboardList}
                            title={search || custom.active ? t('vx.cmms.no_match') : onlyLate ? t('vx.cmms.none_late') : onlyActive ? t('vx.cmms.none_active') : t('vx.cmms.empty')}
                            description={filtering ? undefined : t('vx.cmms.empty_hint')}
                            action={filtering ? undefined : <Button variant="outline" onClick={() => setCreating(true)}>{t('bld.cmms.new')}</Button>} />
                    </div>
                ) : (
                    <>
                        <ul className="divide-y overflow-hidden rounded-lg border bg-card sm:hidden">
                            {page.visible.map((w) => (
                                <li key={w.id}>
                                    <button type="button" className="block w-full active:bg-accent focus-visible:-outline-offset-2" onClick={() => show(w.id)}>
                                        <WorkOrderRow w={w}>
                                            <span className="text-muted-foreground">{w.assignee || (isActive(w.status) && t('vx.cmms.unassigned'))}</span>
                                            {customShown.filter((d) => w.custom?.[d.key] != null).map((d) => (
                                                <span key={d.key} className="text-muted-foreground">{fieldLabel(d, custom.lang)}: <CustomFieldValue def={d} value={w.custom?.[d.key]} lang={custom.lang} /></span>
                                            ))}
                                        </WorkOrderRow>
                                    </button>
                                </li>
                            ))}
                        </ul>
                        <div className="overflow-x-auto rounded-lg border bg-card max-sm:hidden">
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('bld.cmms.work_order')}</TableHead>
                                        {vis('asset') && <TableHead>{t('bld.cmms.asset')}</TableHead>}
                                        {vis('due') && <TableHead>{t('vx.cmms.due_field')}</TableHead>}
                                        {vis('priority') && <TableHead>{t('bld.cmms.priority_field')}</TableHead>}
                                        {vis('status') && <TableHead>{t('bld.cmms.status_field')}</TableHead>}
                                        {vis('assignee') && <TableHead>{t('bld.cmms.assignee')}</TableHead>}
                                        {vis('source') && <TableHead>{t('bld.cmms.source')}</TableHead>}
                                        {vis('total') && <TableHead className="text-right">{t('bld.cmms.cost_30')}</TableHead>}
                                        {customShown.map((d) => <CustomSortHead key={d.key} d={d} list={custom} />)}
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {page.visible.map((w) => (
                                        <TableRow key={w.id} className="cursor-pointer" onClick={() => show(w.id)}>
                                            <TableCell>
                                                {/* No handler of its own: the click reaches the row. */}
                                                <button type="button" className="block text-left font-medium hover:underline">{w.title}</button>
                                                <span className="font-mono text-xs text-muted-foreground">{w.number}</span>
                                            </TableCell>
                                            {vis('asset') && <TableCell>{w.asset || '—'}</TableCell>}
                                            {vis('due') && <TableCell><DueDate w={w} /></TableCell>}
                                            {vis('priority') && <TableCell><WorkOrderPriority w={w} /></TableCell>}
                                            {vis('status') && <TableCell><WorkOrderStatus status={w.status} /></TableCell>}
                                            {vis('assignee') && <TableCell>{w.assignee || <span className="text-muted-foreground">{isActive(w.status) ? t('vx.cmms.unassigned') : '—'}</span>}</TableCell>}
                                            {vis('source') && <TableCell className="whitespace-nowrap text-muted-foreground">{t(`bld.cmms.source_name.${w.source}`)}</TableCell>}
                                            {vis('total') && <TableCell className="text-right">{w.total_cost > 0 ? money(w.total_cost, lang) : <span className="text-muted-foreground">—</span>}</TableCell>}
                                            {customShown.map((d) => <TableCell key={d.key}><CustomFieldValue def={d} value={w.custom?.[d.key]} lang={custom.lang} /></TableCell>)}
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
                <Dialog open onOpenChange={(o) => !o && show(null)}>
                    <DialogContent className="max-w-4xl"><WorkOrderDetail key={open} id={open} /></DialogContent>
                </Dialog>
            )}
            {creating && <WorkOrderCreateDialog onClose={(id) => { setCreating(false); if (id) show(id); }} />}
        </div>
    );
}
