import { useDeferredValue, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ClipboardX, Plus } from '@/components/icons';
import { qualityApi } from '@/api/qualityNc';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Field } from '@/components/ui/field';
import { FilterChip, Segmented } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { PageHeader } from '@/components/ui/page-header';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { DataTablePagination, DataTableToolbar } from '@/components/ui/data-table';
import { usePagination } from '@/hooks/useDataTable';
import { useCursorList } from '@/hooks/useCursorList';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import CapaDetail from '@/components/quality/CapaDetail';
import { CapaStatusBadge, DueDate, PersonSelect } from '@/components/quality/common';
import { useQualityRole } from '@/components/quality/hooks';
import { showApiError } from '@/lib/api-error-handler';
import { fmtNum } from '@/lib/mesFormat';
import { daysAgoIso } from '@/lib/verticals';
import { useNavigationStore } from '@/stores/useNavigationStore';

function NewCapa({ onClose }: { onClose: (id?: number) => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [title, setTitle] = useState('');
    const [kind, setKind] = useState<'corrective' | 'preventive'>('corrective');
    const [owner, setOwner] = useState<number | ''>('');
    const [picked, setPicked] = useState<number[]>([]);
    const ncs = useQuery({ queryKey: ['qnc-list', 'for-capa'], queryFn: () => qualityApi.list({ status: 'open,investigating,disposition,approved,closed' }) });
    const save = useMutation({
        mutationFn: () => qualityApi.createCapa({ title, kind, owner_id: owner || null, nc_ids: picked }),
        onSuccess: (c) => { qc.invalidateQueries({ queryKey: ['qcapa-list'] }); onClose(c.id); },
        onError: (e) => showApiError(e, t('qnc.capa.create_failed')),
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader>
                    <DialogTitle>{t('qnc.capa.new')}</DialogTitle>
                    <DialogDescription>{t('qnc.capa.new_help')}</DialogDescription>
                </DialogHeader>
                <Field label={t('qnc.title_field')} htmlFor="capa-title"><Input id="capa-title" value={title} onChange={(e) => setTitle(e.target.value)} /></Field>
                <div className="grid gap-4 sm:grid-cols-2">
                    <Field label={t('qnc.capa.kind_field')}>
                        <Segmented className="w-full" label={t('qnc.capa.kind_field')} value={kind} onValueChange={setKind}
                            options={(['corrective', 'preventive'] as const).map((k) => ({ value: k, label: t(`qnc.capa.kind.${k}`) }))} />
                    </Field>
                    <Field label={t('qnc.owner')} htmlFor="capa-o"><PersonSelect id="capa-o" value={owner} onChange={setOwner} /></Field>
                </div>
                <fieldset>
                    <legend className="mb-2 text-sm font-medium">{t('qnc.capa.from_ncs')} <span className="font-normal text-muted-foreground">({t('common.optional')})</span></legend>
                    <QueryState isLoading={ncs.isLoading} error={ncs.error} onRetry={() => void ncs.refetch()} errorTitle={t('qnc.load_failed')}
                       >
                        {(ncs.data ?? []).length === 0 ? <p className="text-sm text-muted-foreground">{t('qnc.empty')}</p> : (
                            <div className="max-h-60 divide-y overflow-y-auto rounded-md border">
                                {(ncs.data ?? []).map((n) => (
                                    <label key={n.id} className="flex min-h-10 cursor-pointer items-center gap-3 px-3 py-2 text-sm hover:bg-muted max-sm:min-h-12">
                                        <Checkbox checked={picked.includes(n.id)} onCheckedChange={(on) => setPicked((p) => (on ? [...p, n.id] : p.filter((x) => x !== n.id)))} />
                                        <span className="min-w-0"><span className="block font-medium">{n.title}</span><span className="text-muted-foreground">{n.number}</span></span>
                                    </label>
                                ))}
                            </div>
                        )}
                    </QueryState>
                </fieldset>
                <DialogFooter>
                    <Button variant="outline" onClick={() => onClose()}>{t('common.cancel')}</Button>
                    <Button disabled={!title.trim() || save.isPending} onClick={() => save.mutate()}>{t('qnc.capa.create')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** CAPA: open first, the on-time figures, one as an 8D in a dialog. */
export default function CapaPage() {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const [params, setParams] = useSearchParams();
    const open = Number(params.get('capa')) || null;
    const [creating, setCreating] = useState(false);
    const [onlyActive, setOnlyActive] = useState(true);
    const [mine, setMine] = useState(false);
    const [search, setSearch] = useState('');
    const role = useQualityRole();
    const q = useDeferredValue(search.trim());
    const list = useCursorList(['qcapa-list', selectedOrgId, onlyActive, mine, q],
        (cursor) => qualityApi.capasPage({ status: onlyActive ? 'open,analysis,actions,verification' : undefined, mine, q: q || undefined }, cursor),
        { enabled: !!selectedOrgId, refetchInterval: 60_000 });
    const kpis = useQuery({ queryKey: ['qnc-kpis', selectedOrgId, 365], queryFn: () => qualityApi.kpis(daysAgoIso(365)), enabled: !!selectedOrgId });
    const rows = list.rows;
    const page = usePagination(rows, 25);
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('qnc.pick_org')}</p>;
    const k = kpis.data;
    const show = (id: number | null) => setParams(id ? { capa: String(id) } : {});
    const rate = (r: number | null | undefined) => (r == null ? '–' : fmtNum(r, 0));
    const narrowed = !!search || mine;
    return (
        <div className="space-y-6">
            <PageHeader title={t('qnc.capa.title')} description={t('qnc.capa.help')}
                secondaryActions={<Button asChild variant="outline"><Link to="/quality/nc">{t('qnc.nav.nc')}</Link></Button>}
                actions={role.manager ? <Button onClick={() => setCreating(true)}><Plus className="size-4" aria-hidden />{t('qnc.capa.new')}</Button> : undefined} />
            <KpiGrid>
                <KpiTile label={t('qnc.kpi.capa_open')} value={String(k?.capa_open_now ?? '–')} period={t('qnc.now')} />
                <KpiTile label={t('qnc.kpi.capa_overdue')} value={String(k?.capa_overdue_now ?? '–')} tone={k?.capa_overdue_now ? 'critical' : undefined} period={t('qnc.now')} />
                <KpiTile label={t('qnc.kpi.capa_on_time')} value={rate(k?.capa_on_time_rate)} unit={k?.capa_on_time_rate == null ? undefined : '%'} period={t('qnc.last_days', { count: 365 })} help={t('qnc.kpi.capa_on_time_help')} />
                <KpiTile label={t('qnc.kpi.actions_on_time')} value={rate(k?.actions_on_time_rate)} unit={k?.actions_on_time_rate == null ? undefined : '%'} period={t('qnc.last_days', { count: 365 })} />
                <KpiTile label={t('qnc.kpi.effective')} value={rate(k?.effectiveness_rate)} unit={k?.effectiveness_rate == null ? undefined : '%'} period={t('qnc.last_days', { count: 365 })} help={t('qnc.kpi.effective_help')} />
                <KpiTile label={t('qnc.kpi.capa_closed')} value={String(k?.capa_closed ?? '–')} period={t('qnc.last_days', { count: 365 })} />
            </KpiGrid>
            <div className="space-y-3">
                <DataTableToolbar search={search} onSearch={setSearch} searchPlaceholder={t('qnc.capa.search')}
                    filters={<>
                        <Segmented label={t('qnc.col.status')} value={onlyActive ? 'active' : 'all'} onValueChange={(v) => setOnlyActive(v === 'active')}
                            options={[{ value: 'active', label: t('qnc.only_active') }, { value: 'all', label: t('common.all_f') }]} />
                        <FilterChip pressed={mine} onPressedChange={setMine}>{t('qnc.capa.mine')}</FilterChip>
                    </>} />
                <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()} errorTitle={t('qnc.capa.load_failed')}>
                    {rows.length === 0 ? (
                        <div className="rounded-lg border bg-card">
                            <EmptyState icon={ClipboardX} title={narrowed ? t('qnc.capa.no_match') : onlyActive ? t('qnc.capa.none_active') : t('qnc.capa.empty')}
                                description={narrowed ? t('qnc.no_match_hint') : t('qnc.capa.empty_hint')} />
                        </div>
                    ) : (
                        <>
                            <div className="overflow-hidden rounded-lg border bg-card">
                                <Table>
                                    <TableHeader><TableRow>
                                        <TableHead>{t('qnc.col.number')}</TableHead><TableHead>{t('qnc.title_field')}</TableHead><TableHead>{t('qnc.col.status')}</TableHead>
                                        <TableHead>{t('qnc.capa.kind_field')}</TableHead><TableHead>{t('qnc.col.owner')}</TableHead><TableHead>{t('qnc.col.due')}</TableHead>
                                        <TableHead className="text-right">{t('qnc.capa.actions_col')}</TableHead><TableHead>{t('qnc.capa.ncs')}</TableHead>
                                    </TableRow></TableHeader>
                                    <TableBody>
                                        {page.visible.map((c) => (
                                            <TableRow key={c.id} className="cursor-pointer" onClick={() => show(c.id)}>
                                                <TableCell className="whitespace-nowrap text-muted-foreground max-sm:hidden!">{c.number}</TableCell>
                                                <TableCell className="min-w-56">
                                                    <Link to={`?capa=${c.id}`} onClick={(e) => e.stopPropagation()} className="font-medium underline-offset-2 hover:underline max-sm:text-base max-sm:font-semibold">{c.title}</Link>
                                                    <span className="block text-muted-foreground sm:hidden">{c.number}</span>
                                                </TableCell>
                                                <TableCell className="whitespace-nowrap"><CapaStatusBadge status={c.status} /></TableCell>
                                                <TableCell>{t(`qnc.capa.kind.${c.kind}`)}</TableCell>
                                                <TableCell>{c.owner || <span className="text-muted-foreground">{t('qnc.nobody')}</span>}</TableCell>
                                                <TableCell className={c.due_at ? 'whitespace-nowrap' : 'max-sm:hidden!'}><DueDate at={c.due_at} overdue={c.overdue} inColumn /></TableCell>
                                                <TableCell className="whitespace-nowrap text-right">{c.actions_done + c.actions_open === 0 ? '–' : t('qnc.capa.n_of', { n: c.actions_done, of: c.actions_done + c.actions_open })}</TableCell>
                                                <TableCell className={c.ncs.length ? undefined : 'max-sm:hidden!'}>{c.ncs.map((n) => n.number).join(', ') || '–'}</TableCell>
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
                    <DialogContent className="max-w-5xl"><CapaDetail key={open} id={open} /></DialogContent>
                </Dialog>
            )}
            {creating && <NewCapa onClose={(id) => { setCreating(false); if (id) show(id); }} />}
        </div>
    );
}
