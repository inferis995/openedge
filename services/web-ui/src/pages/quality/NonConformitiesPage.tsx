import { useMemo, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { BarChart3, ClipboardX, Plus, Wrench } from 'lucide-react';
import { qualityApi, ALL_SOURCES, SEVERITIES } from '@/api/qualityNc';
import { Button } from '@/components/ui/button';
import { Switch } from '@/components/ui/switch';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { PageHeader } from '@/components/ui/page-header';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { ColumnVisibilityMenu, DataTablePagination, DataTableToolbar } from '@/components/ui/data-table';
import { useColumnVisibility, usePagination } from '@/hooks/useDataTable';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { CustomFieldValue } from '@/components/custom-fields/CustomFieldValue';
import { ActiveCustomFilters, CustomFilterMenu, CustomSortHead } from '@/components/custom-fields/CustomListTools';
import { useCustomList } from '@/components/custom-fields/useCustomList';
import { NcForm } from '@/components/quality/NcForm';
import NcDetail from '@/components/quality/NcDetail';
import { NcStatusBadge, SeverityBadge } from '@/components/quality/common';
import { money } from '@/lib/qualityNc';
import { fmtNum } from '@/lib/mesFormat';
import { daysAgoIso } from '@/lib/verticals';
import { useNavigationStore } from '@/stores/useNavigationStore';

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
    const list = useQuery({
        queryKey: ['qnc-list', selectedOrgId, onlyActive, mine, overdue, source, severity, custom.query],
        queryFn: () => qualityApi.list({ status: onlyActive ? ACTIVE : undefined, mine, overdue, source, severity }, custom.query),
        enabled: !!selectedOrgId,
        refetchInterval: 30_000,
    });
    const kpis = useQuery({ queryKey: ['qnc-kpis', selectedOrgId, 90], queryFn: () => qualityApi.kpis(daysAgoIso(90)), enabled: !!selectedOrgId });
    const rows = useMemo(() => {
        const q = search.trim().toLowerCase();
        return (list.data ?? []).filter((n) => !q || [n.number, n.title, n.article, n.lot_code, n.asset, n.supplier].some((v) => v?.toLowerCase().includes(q)));
    }, [list.data, search]);
    const page = usePagination(rows, 25);
    const cols = useColumnVisibility('qnc-list', [
        ...['source', 'machine', 'lot', 'qty', 'owner', 'due', 'cost'].map((id) => ({ id, label: t(`qnc.col.${id}`) })), ...custom.columns]);
    const vis = cols.isVisible;
    const customShown = custom.defs.filter((d) => vis(`cf.${d.key}`));
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('qnc.pick_org')}</p>;
    const k = kpis.data;
    const lang = i18n.language;
    const show = (id: number | null) => setParams(id ? { nc: String(id) } : {});
    const sel = 'h-9 rounded-md border border-input bg-background px-2 text-sm';
    return (
        <div className="space-y-4">
            <PageHeader title={t('qnc.title')} icon={ClipboardX} description={t('qnc.help')}
                secondaryActions={<>
                    <Button asChild size="sm" variant="outline" className="gap-1"><Link to="/quality/capa"><Wrench className="h-4 w-4" aria-hidden />CAPA</Link></Button>
                    <Button asChild size="sm" variant="outline" className="gap-1"><Link to="/quality/dashboard"><BarChart3 className="h-4 w-4" aria-hidden />{t('qnc.nav.dashboard')}</Link></Button>
                </>}
                actions={<Button size="sm" onClick={() => setCreating(true)}><Plus className="mr-1 h-4 w-4" aria-hidden />{t('qnc.new')}</Button>} />
            <KpiGrid>
                <KpiTile label={t('qnc.kpi.open')} value={String(k?.open_now ?? '—')} period={t('qnc.now')} />
                <KpiTile label={t('qnc.kpi.overdue')} value={String(k?.overdue_now ?? '—')} tone={k?.overdue_now ? 'critical' : undefined} period={t('qnc.now')} help={t('qnc.kpi.overdue_help')} />
                <KpiTile label={t('qnc.kpi.opened')} value={String(k?.opened ?? '—')} period={t('qnc.last_days', { count: 90 })} />
                <KpiTile label={t('qnc.kpi.closed')} value={String(k?.closed ?? '—')} period={t('qnc.last_days', { count: 90 })} />
                <KpiTile label={t('qnc.kpi.days_to_close')} value={k?.avg_days_to_close != null ? fmtNum(k.avg_days_to_close, 1) : '—'} unit={t('qnc.days')} period={t('qnc.last_days', { count: 90 })} />
                <KpiTile label={t('qnc.kpi.copq')} value={money(k?.copq.total, k?.currency, lang)} period={t('qnc.last_days', { count: 90 })} help={t('qnc.kpi.copq_help')} />
            </KpiGrid>
            <DataTableToolbar search={search} onSearch={setSearch} searchPlaceholder={t('qnc.search')}
                filters={<>
                    <label className="flex min-h-9 items-center gap-2 text-sm"><Switch checked={onlyActive} onCheckedChange={setOnlyActive} />{t('qnc.only_active')}</label>
                    <label className="flex min-h-9 items-center gap-2 text-sm"><Switch checked={mine} onCheckedChange={setMine} />{t('qnc.mine')}</label>
                    <label className="flex min-h-9 items-center gap-2 text-sm"><Switch checked={overdue} onCheckedChange={setOverdue} />{t('qnc.overdue')}</label>
                    <select aria-label={t('qnc.source_field')} className={sel} value={source} onChange={(e) => setSource(e.target.value)}>
                        <option value="">{t('qnc.all_sources')}</option>
                        {ALL_SOURCES.map((s) => <option key={s} value={s}>{t(`qnc.source.${s}`)}</option>)}
                    </select>
                    <select aria-label={t('qnc.severity_field')} className={sel} value={severity} onChange={(e) => setSeverity(e.target.value)}>
                        <option value="">{t('qnc.all_severities')}</option>
                        {SEVERITIES.map((s) => <option key={s} value={s}>{t(`qnc.severity.${s}`)}</option>)}
                    </select>
                    <CustomFilterMenu list={custom} />
                </>}
                actions={<ColumnVisibilityMenu {...cols} />} />
            <ActiveCustomFilters list={custom} />
            <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()} errorTitle={t('qnc.load_failed')}>
                {rows.length === 0 ? (
                    <EmptyState icon={ClipboardX} title={search ? t('qnc.no_match') : onlyActive ? t('qnc.none_active') : t('qnc.empty')}
                        description={search ? undefined : t('qnc.empty_hint')}
                        action={!search ? <Button size="sm" onClick={() => setCreating(true)}><Plus className="mr-1 h-4 w-4" aria-hidden />{t('qnc.new')}</Button> : undefined} />
                ) : (
                    <>
                        <div className="overflow-x-auto rounded-md border">
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('qnc.col.number')}</TableHead>
                                        <TableHead>{t('qnc.title_field')}</TableHead>
                                        <TableHead>{t('qnc.col.status')}</TableHead>
                                        <TableHead>{t('qnc.severity_field')}</TableHead>
                                        {vis('source') && <TableHead>{t('qnc.col.source')}</TableHead>}
                                        {vis('machine') && <TableHead>{t('qnc.col.machine')}</TableHead>}
                                        {vis('lot') && <TableHead>{t('qnc.col.lot')}</TableHead>}
                                        {vis('qty') && <TableHead className="text-right">{t('qnc.col.qty')}</TableHead>}
                                        {vis('owner') && <TableHead>{t('qnc.col.owner')}</TableHead>}
                                        {vis('due') && <TableHead>{t('qnc.col.due')}</TableHead>}
                                        {vis('cost') && <TableHead className="text-right">{t('qnc.col.cost')}</TableHead>}
                                        {customShown.map((d) => <CustomSortHead key={d.key} d={d} list={custom} />)}
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {page.visible.map((n) => (
                                        <TableRow key={n.id} className="cursor-pointer" onClick={() => show(n.id)}>
                                            <TableCell className="whitespace-nowrap font-mono text-xs">{n.number}</TableCell>
                                            <TableCell className="max-w-72 truncate font-medium">{n.title}{n.occurrences > 1 && <span className="ml-1 text-xs text-muted-foreground">×{n.occurrences}</span>}</TableCell>
                                            <TableCell><NcStatusBadge status={n.status} /></TableCell>
                                            <TableCell><SeverityBadge severity={n.severity} /></TableCell>
                                            {vis('source') && <TableCell>{t(`qnc.source.${n.source}`)}</TableCell>}
                                            {vis('machine') && <TableCell>{n.asset || '—'}</TableCell>}
                                            {vis('lot') && <TableCell className="whitespace-nowrap font-mono text-xs">{n.lot_code || '—'}</TableCell>}
                                            {vis('qty') && <TableCell className="text-right tabular-nums">{fmtNum(n.qty_affected, 2)}</TableCell>}
                                            {vis('owner') && <TableCell>{n.owner || '—'}</TableCell>}
                                            {vis('due') && <TableCell className={n.overdue ? 'font-medium text-status-critical' : ''}>{n.due_at ? new Date(n.due_at).toLocaleDateString() : '—'}</TableCell>}
                                            {vis('cost') && <TableCell className="text-right tabular-nums">{money(n.cost.total, k?.currency, lang)}</TableCell>}
                                            {customShown.map((d) => <TableCell key={d.key}><CustomFieldValue def={d} value={n.custom?.[d.key]} lang={custom.lang} /></TableCell>)}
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
                    <DialogContent className="max-h-[92vh] max-w-4xl overflow-y-auto">
                        <DialogHeader><DialogTitle>{t('qnc.one')}</DialogTitle></DialogHeader>
                        <NcDetail key={open} id={open} />
                    </DialogContent>
                </Dialog>
            )}
            {creating && <NcForm onClose={(nc) => { setCreating(false); if (nc) show(nc.id); }} />}
        </div>
    );
}
