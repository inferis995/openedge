import { useMemo, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ClipboardX, Plus, Wrench } from 'lucide-react';
import { qualityApi } from '@/api/qualityNc';
import { Button } from '@/components/ui/button';
import { Switch } from '@/components/ui/switch';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { PageHeader } from '@/components/ui/page-header';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { DataTablePagination, DataTableToolbar } from '@/components/ui/data-table';
import { usePagination } from '@/hooks/useDataTable';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import CapaDetail from '@/components/quality/CapaDetail';
import { CapaStatusBadge, PersonSelect } from '@/components/quality/common';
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
            <DialogContent className="max-h-[92vh] max-w-xl overflow-y-auto">
                <DialogHeader><DialogTitle>{t('qnc.capa.new')}</DialogTitle></DialogHeader>
                <div className="grid gap-3">
                    <div className="grid gap-1"><Label htmlFor="capa-title">{t('qnc.title_field')}</Label><Input id="capa-title" value={title} onChange={(e) => setTitle(e.target.value)} /></div>
                    <div className="grid grid-cols-2 gap-2" role="radiogroup" aria-label={t('qnc.capa.kind_field')}>
                        {(['corrective', 'preventive'] as const).map((k) => (
                            <Button key={k} type="button" role="radio" aria-checked={kind === k} variant={kind === k ? 'default' : 'outline'} onClick={() => setKind(k)}>{t(`qnc.capa.kind.${k}`)}</Button>
                        ))}
                    </div>
                    <div className="grid gap-1"><Label htmlFor="capa-o">{t('qnc.owner')}</Label><PersonSelect id="capa-o" value={owner} onChange={setOwner} /></div>
                    <fieldset className="space-y-1">
                        <legend className="text-sm font-medium">{t('qnc.capa.from_ncs')}</legend>
                        <div className="max-h-56 space-y-1 overflow-y-auto rounded-md border p-2">
                            {(ncs.data ?? []).map((n) => (
                                <label key={n.id} className="flex items-center gap-2 text-sm">
                                    <input type="checkbox" checked={picked.includes(n.id)} onChange={(e) => setPicked((p) => (e.target.checked ? [...p, n.id] : p.filter((x) => x !== n.id)))} />
                                    <span className="font-mono text-xs">{n.number}</span><span className="truncate">{n.title}</span>
                                </label>
                            ))}
                            {(ncs.data ?? []).length === 0 && <p className="text-sm text-muted-foreground">{t('qnc.empty')}</p>}
                        </div>
                    </fieldset>
                </div>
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
    const list = useQuery({
        queryKey: ['qcapa-list', selectedOrgId, onlyActive, mine],
        queryFn: () => qualityApi.capas({ status: onlyActive ? 'open,analysis,actions,verification' : undefined, mine }),
        enabled: !!selectedOrgId,
        refetchInterval: 60_000,
    });
    const kpis = useQuery({ queryKey: ['qnc-kpis', selectedOrgId, 365], queryFn: () => qualityApi.kpis(daysAgoIso(365)), enabled: !!selectedOrgId });
    const rows = useMemo(() => {
        const q = search.trim().toLowerCase();
        return (list.data ?? []).filter((c) => !q || [c.number, c.title, c.owner].some((x) => x?.toLowerCase().includes(q)));
    }, [list.data, search]);
    const page = usePagination(rows, 25);
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('qnc.pick_org')}</p>;
    const k = kpis.data;
    const show = (id: number | null) => setParams(id ? { capa: String(id) } : {});
    const rate = (r: number | null | undefined) => (r == null ? '—' : fmtNum(r, 0));
    return (
        <div className="space-y-4">
            <PageHeader title={t('qnc.capa.title')} icon={Wrench} description={t('qnc.capa.help')}
                secondaryActions={<Button asChild size="sm" variant="outline" className="gap-1"><Link to="/quality/nc"><ClipboardX className="h-4 w-4" aria-hidden />{t('qnc.nav.nc')}</Link></Button>}
                actions={role.manager ? <Button size="sm" onClick={() => setCreating(true)}><Plus className="mr-1 h-4 w-4" aria-hidden />{t('qnc.capa.new')}</Button> : undefined} />
            <KpiGrid>
                <KpiTile label={t('qnc.kpi.capa_open')} value={String(k?.capa_open_now ?? '—')} period={t('qnc.now')} />
                <KpiTile label={t('qnc.kpi.capa_overdue')} value={String(k?.capa_overdue_now ?? '—')} tone={k?.capa_overdue_now ? 'critical' : undefined} period={t('qnc.now')} />
                <KpiTile label={t('qnc.kpi.capa_on_time')} value={rate(k?.capa_on_time_rate)} unit="%" period={t('qnc.last_days', { count: 365 })} help={t('qnc.kpi.capa_on_time_help')} />
                <KpiTile label={t('qnc.kpi.actions_on_time')} value={rate(k?.actions_on_time_rate)} unit="%" period={t('qnc.last_days', { count: 365 })} />
                <KpiTile label={t('qnc.kpi.effective')} value={rate(k?.effectiveness_rate)} unit="%" period={t('qnc.last_days', { count: 365 })} help={t('qnc.kpi.effective_help')} />
                <KpiTile label={t('qnc.kpi.capa_closed')} value={String(k?.capa_closed ?? '—')} period={t('qnc.last_days', { count: 365 })} />
            </KpiGrid>
            <DataTableToolbar search={search} onSearch={setSearch} searchPlaceholder={t('qnc.capa.search')}
                filters={<>
                    <label className="flex min-h-9 items-center gap-2 text-sm"><Switch checked={onlyActive} onCheckedChange={setOnlyActive} />{t('qnc.only_active')}</label>
                    <label className="flex min-h-9 items-center gap-2 text-sm"><Switch checked={mine} onCheckedChange={setMine} />{t('qnc.capa.mine')}</label>
                </>} />
            <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()} errorTitle={t('qnc.load_failed')}>
                {rows.length === 0 ? (
                    <EmptyState icon={Wrench} title={t('qnc.capa.empty')} description={t('qnc.capa.empty_hint')} />
                ) : (
                    <>
                        <div className="overflow-x-auto rounded-md border">
                            <Table>
                                <TableHeader><TableRow>
                                    <TableHead>{t('qnc.col.number')}</TableHead><TableHead>{t('qnc.title_field')}</TableHead><TableHead>{t('qnc.col.status')}</TableHead>
                                    <TableHead>{t('qnc.col.owner')}</TableHead><TableHead>{t('qnc.col.due')}</TableHead><TableHead className="text-right">{t('qnc.capa.actions_col')}</TableHead>
                                    <TableHead>{t('qnc.capa.ncs')}</TableHead>
                                </TableRow></TableHeader>
                                <TableBody>
                                    {page.visible.map((c) => (
                                        <TableRow key={c.id} className="cursor-pointer" onClick={() => show(c.id)}>
                                            <TableCell className="font-mono text-xs">{c.number}</TableCell>
                                            <TableCell className="max-w-72 truncate font-medium">{c.title}</TableCell>
                                            <TableCell><CapaStatusBadge status={c.status} /></TableCell>
                                            <TableCell>{c.owner || '—'}</TableCell>
                                            <TableCell className={c.overdue ? 'font-medium text-status-critical' : ''}>{c.due_at ? new Date(c.due_at).toLocaleDateString() : '—'}</TableCell>
                                            <TableCell className="text-right tabular-nums">{c.actions_done}/{c.actions_done + c.actions_open}</TableCell>
                                            <TableCell className="text-xs">{c.ncs.map((n) => n.number).join(', ') || '—'}</TableCell>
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
                    <DialogContent className="max-h-[94vh] max-w-5xl overflow-y-auto">
                        <DialogHeader><DialogTitle>CAPA</DialogTitle></DialogHeader>
                        <CapaDetail key={open} id={open} />
                    </DialogContent>
                </Dialog>
            )}
            {creating && <NewCapa onClose={(id) => { setCreating(false); if (id) show(id); }} />}
        </div>
    );
}
