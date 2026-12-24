// The orders of a plan with their scheduling terms (priority, due and
// release dates, materials), and two plans compared ("what if").
import { useMemo, useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ArrowDown, ArrowUp, GitCompare, Package, Plus, Save, Search, Trash2 } from '@/components/icons';

import { schedulingApi, type PlanRow, type PlanView } from '@/api/scheduling';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { DataTablePagination } from '@/components/ui/data-table';
import { usePagination } from '@/hooks/useDataTable';
import { NativeSelect } from '@/components/ui/native-select';
import { KpiTile } from '@/components/verticals/kit';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { fromLocalInput, toLocalInput } from '@/lib/mesFormat';

const fmt = (iso?: string) => (iso ? new Date(iso).toLocaleString(undefined, { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' }) : '—');

function MaterialsDialog({ orderId, code, onClose, canEdit }: { orderId: number; code: string; onClose: () => void; canEdit: boolean }) {
    const { t } = useTranslation();
    const q = useQuery({ queryKey: ['sched-materials', orderId], queryFn: () => schedulingApi.materials(orderId) });
    const [rows, setRows] = useState<{ item: string; quantity: number; uom: string }[] | null>(null);
    const list = rows ?? q.data ?? [];
    const save = useMutation({
        mutationFn: () => schedulingApi.setMaterials(orderId, list),
        onSuccess: () => { showApiSuccess(t('sched.saved')); onClose(); },
        onError: (e) => showApiError(e),
    });
    const set = (i: number, patch: Partial<(typeof list)[number]>) => setRows(list.map((r, k) => (k === i ? { ...r, ...patch } : r)));
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-lg">
                <DialogHeader><DialogTitle>{t('sched.materials.title', { code })}</DialogTitle></DialogHeader>
                <p className="text-sm text-muted-foreground">{t('sched.materials.help')}</p>
                <div className="space-y-2">
                    {list.map((r, i) => (
                        <div key={i} className="grid grid-cols-[1fr_6rem_4rem_auto] gap-2">
                            <Input value={r.item} placeholder={t('sched.materials.item')} aria-label={t('sched.materials.item')} disabled={!canEdit} onChange={(e) => set(i, { item: e.target.value })} />
                            <Input type="number" min={0} value={r.quantity} aria-label={t('sched.materials.qty')} disabled={!canEdit} onChange={(e) => set(i, { quantity: Number(e.target.value) })} />
                            <Input value={r.uom} placeholder="kg" aria-label={t('sched.materials.uom')} disabled={!canEdit} onChange={(e) => set(i, { uom: e.target.value })} />
                            {canEdit && <Button variant="ghost" size="icon" aria-label={t('common.delete')} onClick={() => setRows(list.filter((_, k) => k !== i))}><Trash2 className="size-4" /></Button>}
                        </div>
                    ))}
                    {list.length === 0 && <div className="text-sm text-muted-foreground">{t('sched.materials.none')}</div>}
                </div>
                <DialogFooter className="gap-2">
                    {canEdit && <Button variant="outline" className="gap-1.5" onClick={() => setRows([...list, { item: '', quantity: 1, uom: '' }])}><Plus className="size-4" />{t('sched.materials.add')}</Button>}
                    {canEdit && <Button className="gap-1.5" disabled={save.isPending} onClick={() => save.mutate()}><Save className="size-4" />{t('common.save')}</Button>}
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

export function OrdersTab({ view, canEdit, onChanged, onShow }: { view: PlanView; canEdit: boolean; onChanged: () => void; onShow: (orderId: number) => void }) {
    const { t } = useTranslation();
    const [search, setSearch] = useState('');
    const [onlyLate, setOnlyLate] = useState(false);
    const [materials, setMaterials] = useState<{ id: number; code: string } | null>(null);
    const detail = useMemo(() => new Map((view.kpi.orders_detail ?? []).map((o) => [o.order_id, o])), [view.kpi]);
    const shortOf = useMemo(() => new Set(view.conflicts.filter((c) => c.kind === 'material').map((c) => c.order_id)), [view.conflicts]);
    const list = useMemo(() => {
        const q = search.trim().toLowerCase();
        return view.orders
            .filter((o) => !q || o.code.toLowerCase().includes(q) || o.item.toLowerCase().includes(q))
            .filter((o) => !onlyLate || detail.get(o.id)?.late)
            .sort((a, b) => (detail.get(a.id)?.start ?? '9').localeCompare(detail.get(b.id)?.start ?? '9') || a.code.localeCompare(b.code));
    }, [view.orders, search, onlyLate, detail]);
    const page = usePagination(list, 25);
    const terms = useMutation({
        mutationFn: (x: { id: number; body: Parameters<typeof schedulingApi.setOrderTerms>[1] }) => schedulingApi.setOrderTerms(x.id, x.body),
        onSuccess: () => { showApiSuccess(t('sched.orders.terms_saved')); onChanged(); },
        onError: (e) => showApiError(e),
    });
    return (
        <div className="space-y-3 pt-3">
            <div className="flex flex-wrap items-center gap-3">
                <div className="relative w-64">
                    <Search className="absolute left-2.5 top-2.5 size-4 text-muted-foreground" aria-hidden />
                    <Input className="pl-8" value={search} onChange={(e) => setSearch(e.target.value)} placeholder={t('sched.orders.search')} aria-label={t('sched.orders.search')} />
                </div>
                <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={onlyLate} onChange={(e) => setOnlyLate(e.target.checked)} /> {t('sched.orders.only_late')}</label>
                {canEdit && <span className="text-xs text-muted-foreground">{t('sched.orders.terms_hint')}</span>}
            </div>
            {list.length === 0 ? <EmptyState icon={Package} title={t('sched.orders.empty')} /> : (
                <div className="overflow-x-auto rounded-md border">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('sched.col_order')}</TableHead>
                                <TableHead>{t('sched.priority')}</TableHead>
                                <TableHead>{t('sched.due')}</TableHead>
                                <TableHead>{t('sched.release')}</TableHead>
                                <TableHead>{t('sched.start')}</TableHead>
                                <TableHead>{t('sched.end')}</TableHead>
                                <TableHead>{t('sched.lateness')}</TableHead>
                                <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {page.visible.map((o) => {
                                const d = detail.get(o.id);
                                return (
                                    <TableRow key={o.id}>
                                        <TableCell>
                                            <button type="button" className="font-medium hover:underline" onClick={() => onShow(o.id)}>{o.code}</button>
                                            <div className="text-xs text-muted-foreground">{o.item} · {o.quantity} {o.uom}</div>
                                        </TableCell>
                                        <TableCell className="w-24">
                                            <NativeSelect className="w-full" value={o.priority} disabled={!canEdit} aria-label={t('sched.priority')}
                                                onChange={(e) => terms.mutate({ id: o.id, body: { priority: Number(e.target.value) } })}>
                                                {[1, 2, 3, 4, 5, 6, 7, 8, 9].map((p) => <option key={p} value={p}>{p}{p === 1 ? ` · ${t('sched.orders.highest')}` : ''}</option>)}
                                            </NativeSelect>
                                        </TableCell>
                                        <TableCell className="w-52">
                                            <Input type="datetime-local" disabled={!canEdit} aria-label={t('sched.due')} defaultValue={o.due_at ? toLocalInput(new Date(o.due_at)) : ''}
                                                onBlur={(e) => {
                                                    const v = e.target.value;
                                                    const cur = o.due_at ? toLocalInput(new Date(o.due_at)) : '';
                                                    if (v !== cur) terms.mutate({ id: o.id, body: v ? { due_at: fromLocalInput(v) } : { clear_due: true } });
                                                }} />
                                        </TableCell>
                                        <TableCell className="w-52">
                                            <Input type="datetime-local" disabled={!canEdit} aria-label={t('sched.release')} defaultValue={o.release_at ? toLocalInput(new Date(o.release_at)) : ''}
                                                onBlur={(e) => {
                                                    const v = e.target.value;
                                                    const cur = o.release_at ? toLocalInput(new Date(o.release_at)) : '';
                                                    if (v !== cur) terms.mutate({ id: o.id, body: v ? { release_at: fromLocalInput(v) } : { clear_release: true } });
                                                }} />
                                        </TableCell>
                                        <TableCell className="whitespace-nowrap">{fmt(d?.start)}</TableCell>
                                        <TableCell className="whitespace-nowrap">{fmt(d?.end)}</TableCell>
                                        <TableCell>
                                            {d?.due ? (d.late ? <StatusBadge tone="critical">+{d.lateness_h.toFixed(1)} h</StatusBadge> : <StatusBadge tone="good">{t('sched.on_time')}</StatusBadge>) : '—'}
                                            {!d?.complete && d && <StatusBadge tone="warning" className="ml-1">{t('sched.orders.incomplete')}</StatusBadge>}
                                        </TableCell>
                                        <TableCell className="text-right">
                                            <Button size="sm" variant={shortOf.has(o.id) ? 'outline' : 'ghost'} className={shortOf.has(o.id) ? 'gap-1.5 border-status-warning text-status-warning' : 'gap-1.5'}
                                                onClick={() => setMaterials({ id: o.id, code: o.code })}>
                                                <Package className="size-4" />{t('sched.materials.button')}
                                            </Button>
                                        </TableCell>
                                    </TableRow>
                                );
                            })}
                        </TableBody>
                    </Table>
                </div>
            )}
            <DataTablePagination {...page} />
            {materials && <MaterialsDialog orderId={materials.id} code={materials.code} canEdit={canEdit} onClose={() => { setMaterials(null); onChanged(); }} />}
        </div>
    );
}

export function CompareTab({ plans, current }: { plans: PlanRow[]; current?: number }) {
    const { t } = useTranslation();
    const published = plans.find((p) => p.status === 'published');
    const [a, setA] = useState<number | ''>(published?.id ?? '');
    const [b, setB] = useState<number | ''>(current && current !== published?.id ? current : '');
    const q = useQuery({ queryKey: ['sched-compare', a, b], queryFn: () => schedulingApi.compare(Number(a), Number(b)), enabled: !!a && !!b && a !== b });
    const pick = (v: number | '', set: (v: number | '') => void, label: string) => (
        <NativeSelect className="w-full" value={v} aria-label={label} onChange={(e) => set(e.target.value ? Number(e.target.value) : '')}>
            <option value="">{label}</option>
            {plans.filter((p) => p.status !== 'archived' || p.id === v).map((p) => <option key={p.id} value={p.id}>{p.name} ({t(`sched.status.${p.status}`)})</option>)}
        </NativeSelect>
    );
    const cell = (x: number, y: number, better: 'low' | 'high', unit = '') => {
        const d = y - x;
        const good = better === 'low' ? d < 0 : d > 0;
        return (
            <span className="tabular-nums">{y.toFixed(1)}{unit}
                {Math.abs(d) > 1e-9 && <span className={`ml-1 inline-flex items-center text-xs ${good ? 'text-status-good' : 'text-status-critical'}`}>
                    {d > 0 ? <ArrowUp className="size-3" /> : <ArrowDown className="size-3" />}{Math.abs(d).toFixed(1)}</span>}
            </span>
        );
    };
    const c = q.data;
    return (
        <div className="space-y-4 pt-3">
            <p className="text-sm text-muted-foreground">{t('sched.compare.help')}</p>
            <div className="grid gap-3 sm:grid-cols-2">{pick(a, setA, t('sched.compare.a'))}{pick(b, setB, t('sched.compare.b'))}</div>
            {!c ? <EmptyState icon={GitCompare} title={t('sched.compare.pick')} /> : (
                <>
                    <div className="overflow-x-auto rounded-md border">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead />
                                    <TableHead>{c.a.name}</TableHead>
                                    <TableHead>{c.b.name}</TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                <TableRow><TableCell>{t('sched.kpi.on_time')}</TableCell><TableCell>{c.a.kpi.on_time_pct.toFixed(1)}%</TableCell><TableCell>{cell(c.a.kpi.on_time_pct, c.b.kpi.on_time_pct, 'high', '%')}</TableCell></TableRow>
                                <TableRow><TableCell>{t('sched.kpi.late_orders')}</TableCell><TableCell>{c.a.kpi.late_orders}</TableCell><TableCell>{cell(c.a.kpi.late_orders, c.b.kpi.late_orders, 'low')}</TableCell></TableRow>
                                <TableRow><TableCell>{t('sched.kpi.tardiness')}</TableCell><TableCell>{c.a.kpi.tardiness_h.toFixed(1)} h</TableCell><TableCell>{cell(c.a.kpi.tardiness_h, c.b.kpi.tardiness_h, 'low', ' h')}</TableCell></TableRow>
                                <TableRow><TableCell>{t('sched.kpi.utilization')}</TableCell><TableCell>{c.a.kpi.utilization_pct.toFixed(1)}%</TableCell><TableCell>{cell(c.a.kpi.utilization_pct, c.b.kpi.utilization_pct, 'high', '%')}</TableCell></TableRow>
                                <TableRow><TableCell>{t('sched.kpi.setups')}</TableCell><TableCell>{c.a.kpi.setups} · {c.a.kpi.setup_h.toFixed(1)} h</TableCell><TableCell>{cell(c.a.kpi.setup_h, c.b.kpi.setup_h, 'low', ' h')}</TableCell></TableRow>
                                <TableRow><TableCell>{t('sched.kpi.makespan')}</TableCell><TableCell>{c.a.kpi.makespan_h.toFixed(1)} h</TableCell><TableCell>{cell(c.a.kpi.makespan_h, c.b.kpi.makespan_h, 'low', ' h')}</TableCell></TableRow>
                            </TableBody>
                        </Table>
                    </div>
                    <div className="overflow-x-auto rounded-md border">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('sched.col_order')}</TableHead>
                                    <TableHead>{t('sched.due')}</TableHead>
                                    <TableHead>{t('sched.compare.end_a')}</TableHead>
                                    <TableHead>{t('sched.compare.end_b')}</TableHead>
                                    <TableHead>{t('sched.compare.delta')}</TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {c.orders.map((o) => (
                                    <TableRow key={o.order_id}>
                                        <TableCell className="font-medium">{o.code}</TableCell>
                                        <TableCell className="whitespace-nowrap">{fmt(o.due_at)}</TableCell>
                                        <TableCell className={`whitespace-nowrap ${o.late_a ? 'text-status-critical' : ''}`}>{fmt(o.end_a)}</TableCell>
                                        <TableCell className={`whitespace-nowrap ${o.late_b ? 'text-status-critical' : ''}`}>{fmt(o.end_b)}</TableCell>
                                        <TableCell className={`tabular-nums ${o.delta_h < 0 ? 'text-status-good' : o.delta_h > 0 ? 'text-status-critical' : ''}`}>{o.delta_h > 0 ? '+' : ''}{o.delta_h.toFixed(1)} h</TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                </>
            )}
        </div>
    );
}

/** The plan's figures in a row of tiles. */
export function PlanKpis({ view }: { view: PlanView }) {
    const { t } = useTranslation();
    const k = view.kpi;
    return (
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-6">
            <KpiTile label={t('sched.kpi.on_time')} value={k.orders ? k.on_time_pct.toFixed(0) : '—'} unit="%" tone={k.late_orders ? 'warning' : 'good'} help={t('sched.kpi.on_time_help')} />
            <KpiTile label={t('sched.kpi.late_orders')} value={`${k.late_orders} / ${k.orders}`} tone={k.late_orders ? 'critical' : undefined} period={k.tardiness_h > 0 ? t('sched.kpi.tardiness_short', { h: k.tardiness_h.toFixed(1) }) : undefined} />
            <KpiTile label={t('sched.kpi.utilization')} value={k.utilization_pct.toFixed(0)} unit="%" help={t('sched.kpi.utilization_help')} />
            <KpiTile label={t('sched.kpi.setups')} value={String(k.setups)} period={`${k.setup_h.toFixed(1)} h`} />
            <KpiTile label={t('sched.kpi.makespan')} value={k.makespan_h.toFixed(0)} unit="h" period={k.end ? new Date(k.end).toLocaleString(undefined, { day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit' }) : undefined} />
            <KpiTile label={t('sched.kpi.placed')} value={`${k.scheduled} / ${k.ops}`} tone={k.unscheduled ? 'warning' : undefined} help={t('sched.kpi.placed_help')} />
        </div>
    );
}
