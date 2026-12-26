import { useDeferredValue, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ClipboardX, Plus } from '@/components/icons';
import { qualityApi, ALL_SOURCES, SEVERITIES } from '@/api/qualityNc';
import { Button } from '@/components/ui/button';
import { FilterChip, Segmented } from '@/components/ui/filters';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { PageHeader } from '@/components/ui/page-header';
import { Dialog, DialogContent } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { ColumnVisibilityMenu, DataTablePagination, DataTableToolbar } from '@/components/ui/data-table';
import { useColumnVisibility, usePagination } from '@/hooks/useDataTable';
import { useCursorList } from '@/hooks/useCursorList';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { CustomFieldValue } from '@/components/custom-fields/CustomFieldValue';
import { ActiveCustomFilters, CustomFilterMenu, CustomSortHead } from '@/components/custom-fields/CustomListTools';
import { useCustomList } from '@/components/custom-fields/useCustomList';
import { NcForm } from '@/components/quality/NcForm';
import NcDetail from '@/components/quality/NcDetail';
import { DueDate, NcStatusBadge, SeverityBadge } from '@/components/quality/common';
import { money } from '@/lib/qualityNc';
import { isEmpty } from '@/lib/customFields';
import { fmtNum } from '@/lib/mesFormat';
import { daysAgoIso } from '@/lib/verticals';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { NativeSelect } from '@/components/ui/native-select';

const ACTIVE = 'open,investigating,disposition,approved';

/** Non-conformities: the open ones first, the figures that matter, a new
 * one in two taps, one in full in a dialog (?nc=id, a link to share). */
export default function NonConformitiesPage() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const [params, setParams] = useSearchParams();
    const open = Number(params.get('nc')) || null;
    const [creating, setCreating] = useState(false);
    const [onlyActive, setOnlyActive] = useState(true);
    const [mine, setMine] = useState(false);
    const [overdue, setOverdue] = useState(false);
    const [source, setSource] = useState('');
    const [severity, setSeverity] = useState('');
    const [search, setSearch] = useState('');
    const custom = useCustomList('nonconformity', !!selectedOrgId);
    // A page at a time from the server; the search runs there too, over
    // every NC, not only those loaded.
    const q = useDeferredValue(search.trim());
    const list = useCursorList(['qnc-list', selectedOrgId, onlyActive, mine, overdue, source, severity, q, custom.query],
        (cursor) => qualityApi.listPage({ status: onlyActive ? ACTIVE : undefined, mine, overdue, source, severity, q: q || undefined }, custom.query, cursor),
        { enabled: !!selectedOrgId, refetchInterval: 30_000 });
    const kpis = useQuery({ queryKey: ['qnc-kpis', selectedOrgId, 90], queryFn: () => qualityApi.kpis(daysAgoIso(90)), enabled: !!selectedOrgId });
    const rows = list.rows;
    const page = usePagination(rows, 25);
    const cols = useColumnVisibility('qnc-list', [
        ...['machine', 'lot', 'qty', 'owner', 'due', 'source', 'cost'].map((id) => ({ id, label: t(`qnc.col.${id}`) })), ...custom.columns],
        ['source', 'cost']);
    const vis = cols.isVisible;
    const customShown = custom.defs.filter((d) => vis(`cf.${d.key}`));
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('qnc.pick_org')}</p>;
    const k = kpis.data;
    const lang = i18n.language;
    const show = (id: number | null) => setParams(id ? { nc: String(id) } : {});
    const narrowed = !!search || mine || overdue || !!source || !!severity || custom.active;
    return (
        <div className="space-y-6">
            <PageHeader title={t('qnc.title')} description={t('qnc.help')}
                secondaryActions={<>
                    <Button asChild variant="outline"><Link to="/quality/capa">{t('qnc.capa.title')}</Link></Button>
                    <Button asChild variant="outline"><Link to="/quality/dashboard">{t('qnc.nav.dashboard')}</Link></Button>
                </>}
                actions={<Button onClick={() => setCreating(true)}><Plus className="size-4" aria-hidden />{t('qnc.new')}</Button>} />
            <KpiGrid>
                <KpiTile label={t('qnc.kpi.open')} value={String(k?.open_now ?? '–')} period={t('qnc.now')} />
                <KpiTile label={t('qnc.kpi.overdue')} value={String(k?.overdue_now ?? '–')} tone={k?.overdue_now ? 'critical' : undefined} period={t('qnc.now')} help={t('qnc.kpi.overdue_help')} />
                <KpiTile label={t('qnc.kpi.opened')} value={String(k?.opened ?? '–')} period={t('qnc.last_days', { count: 90 })} />
                <KpiTile label={t('qnc.kpi.closed')} value={String(k?.closed ?? '–')} period={t('qnc.last_days', { count: 90 })} />
                <KpiTile label={t('qnc.kpi.days_to_close')} value={k?.avg_days_to_close != null ? fmtNum(k.avg_days_to_close, 1) : '–'} unit={k?.avg_days_to_close != null ? t('qnc.days') : undefined} period={t('qnc.last_days', { count: 90 })} />
                <KpiTile label={t('qnc.kpi.copq')} value={money(k?.copq.total, k?.currency, lang)} period={t('qnc.last_days', { count: 90 })} help={t('qnc.kpi.copq_help')} />
            </KpiGrid>
            <div className="space-y-3">
            <DataTableToolbar search={search} onSearch={setSearch} searchPlaceholder={t('qnc.search')}
                filters={<>
                    <Segmented label={t('qnc.col.status')} value={onlyActive ? 'active' : 'all'} onValueChange={(v) => setOnlyActive(v === 'active')}
                        options={[{ value: 'active', label: t('qnc.only_active') }, { value: 'all', label: t('common.all_f') }]} />
                    <FilterChip pressed={mine} onPressedChange={setMine}>{t('qnc.mine')}</FilterChip>
                    <FilterChip pressed={overdue} onPressedChange={setOverdue}>{t('qnc.overdue')}</FilterChip>
                    <NativeSelect aria-label={t('qnc.severity_field')} value={severity} onChange={(e) => setSeverity(e.target.value)}>
                        <option value="">{t('qnc.all_severities')}</option>
                        {SEVERITIES.map((s) => <option key={s} value={s}>{t(`qnc.severity.${s}`)}</option>)}
                    </NativeSelect>
                    <NativeSelect aria-label={t('qnc.source_field')} value={source} onChange={(e) => setSource(e.target.value)}>
                        <option value="">{t('qnc.all_sources')}</option>
                        {ALL_SOURCES.map((s) => <option key={s} value={s}>{t(`qnc.source.${s}`)}</option>)}
                    </NativeSelect>
                    <CustomFilterMenu list={custom} />
                </>}
                actions={<div className="max-sm:hidden"><ColumnVisibilityMenu {...cols} /></div>} />
            <ActiveCustomFilters list={custom} />
            <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()} errorTitle={t('qnc.load_failed')}>
                {rows.length === 0 ? (
                    <div className="rounded-lg border bg-card">
                        <EmptyState icon={ClipboardX} title={narrowed ? t('qnc.no_match') : onlyActive ? t('qnc.none_active') : t('qnc.empty')}
                            description={narrowed ? t('qnc.no_match_hint') : t('qnc.empty_hint')} />
                    </div>
                ) : (
                    <>
                        <div className="overflow-hidden rounded-lg border bg-card">
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('qnc.col.number')}</TableHead>
                                        <TableHead>{t('qnc.title_field')}</TableHead>
                                        <TableHead>{t('qnc.col.status')}</TableHead>
                                        <TableHead>{t('qnc.severity_field')}</TableHead>
                                        {vis('machine') && <TableHead>{t('qnc.col.machine')}</TableHead>}
                                        {vis('lot') && <TableHead>{t('qnc.col.lot')}</TableHead>}
                                        {vis('qty') && <TableHead className="text-right">{t('qnc.col.qty')}</TableHead>}
                                        {vis('owner') && <TableHead>{t('qnc.col.owner')}</TableHead>}
                                        {vis('due') && <TableHead>{t('qnc.col.due')}</TableHead>}
                                        {vis('source') && <TableHead>{t('qnc.col.source')}</TableHead>}
                                        {vis('cost') && <TableHead className="text-right">{t('qnc.col.cost')}</TableHead>}
                                        {customShown.map((d) => <CustomSortHead key={d.key} d={d} list={custom} />)}
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {page.visible.map((n) => (
                                        <TableRow key={n.id} className="cursor-pointer" onClick={() => show(n.id)}>
                                            <TableCell className="whitespace-nowrap text-muted-foreground max-sm:hidden!">{n.number}</TableCell>
                                            <TableCell className="min-w-48">
                                                <Link to={`?nc=${n.id}`} onClick={(e) => e.stopPropagation()} className="font-medium underline-offset-2 hover:underline max-sm:text-base max-sm:font-semibold">{n.title}</Link>
                                                {n.occurrences > 1 && <span className="ml-1.5 text-muted-foreground">{t('qnc.times', { n: n.occurrences })}</span>}
                                                <span className="block text-muted-foreground sm:hidden">{n.number}</span>
                                            </TableCell>
                                            <TableCell className="whitespace-nowrap"><NcStatusBadge status={n.status} /></TableCell>
                                            <TableCell><SeverityBadge severity={n.severity} active={n.status !== 'closed' && n.status !== 'cancelled'} /></TableCell>
                                            {vis('machine') && <TableCell className={n.asset ? undefined : 'max-sm:hidden!'}>{n.asset || '–'}</TableCell>}
                                            {vis('lot') && <TableCell className={n.lot_code ? 'whitespace-nowrap' : 'max-sm:hidden!'}>{n.lot_code || '–'}</TableCell>}
                                            {vis('qty') && <TableCell className="whitespace-nowrap text-right"><span>{fmtNum(n.qty_affected, 2)} <span className="text-muted-foreground">{n.uom}</span></span></TableCell>}
                                            {vis('owner') && <TableCell>{n.owner || <span className="text-muted-foreground">{t('qnc.nobody')}</span>}</TableCell>}
                                            {vis('due') && <TableCell className={n.due_at ? 'whitespace-nowrap' : 'max-sm:hidden!'}><DueDate at={n.due_at} overdue={n.overdue} inColumn /></TableCell>}
                                            {vis('source') && <TableCell>{t(`qnc.source.${n.source}`)}</TableCell>}
                                            {vis('cost') && <TableCell className="whitespace-nowrap text-right">{money(n.cost.total, k?.currency, lang)}</TableCell>}
                                            {customShown.map((d) => <TableCell key={d.key} className={isEmpty(n.custom?.[d.key]) ? 'max-sm:hidden!' : undefined}><CustomFieldValue def={d} value={n.custom?.[d.key]} lang={custom.lang} /></TableCell>)}
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                        <DataTablePagination {...page} more={list} />
                    </>
                )}
            </QueryState>
            </div>
            {open && (
                <Dialog open onOpenChange={(o) => !o && show(null)}>
                    <DialogContent className="max-w-4xl">
                        <NcDetail key={open} id={open} currency={k?.currency} />
                    </DialogContent>
                </Dialog>
            )}
            {creating && <NcForm onClose={(nc) => { setCreating(false); if (nc) show(nc.id); }} />}
        </div>
    );
}
