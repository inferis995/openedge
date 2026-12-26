// The orders of a plan with their scheduling terms (priority, due and
// release dates, materials), and two plans compared ("what if").
import { useMemo, useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { GitCompare, Package, Plus, Trash2 } from '@/components/icons';

import { schedulingApi, type PlanRow, type PlanView } from '@/api/scheduling';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { DataTablePagination } from '@/components/ui/data-table';
import { FilterChip, SearchInput, Toolbar } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { Field } from '@/components/mes/common';
import { usePagination } from '@/hooks/useDataTable';
import { NativeSelect } from '@/components/ui/native-select';
import { InfoTip, KpiGrid, KpiTile } from '@/components/verticals/kit';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { cn } from '@/lib/utils';
import { fmtNum, fmtWhen, fromLocalInput, toLocalInput } from '@/lib/mesFormat';

const None = () => <span className="text-muted-foreground">–</span>;
const when = (iso?: string) => (iso ? fmtWhen(iso) : <None />);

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
                <DialogHeader>
                    <DialogTitle>{t('sched.materials.title', { code })}</DialogTitle>
                    <DialogDescription>{t('sched.materials.help')}</DialogDescription>
                </DialogHeader>
                <div className="space-y-2">
                    {list.length > 0 && (
                        <div aria-hidden className="grid grid-cols-[minmax(0,1fr)_6rem_4.5rem_2.25rem] gap-2 text-sm font-medium max-sm:hidden">
                            <span>{t('sched.materials.item')}</span><span>{t('sched.materials.qty')}</span><span>{t('sched.materials.uom')}</span>
                        </div>
                    )}
                    {list.map((r, i) => (
                        <div key={i} className="grid grid-cols-[minmax(0,1fr)_6rem_4.5rem_2.25rem] items-center gap-2">
                            <Input value={r.item} placeholder={t('sched.materials.item')} aria-label={t('sched.materials.item')} disabled={!canEdit} onChange={(e) => set(i, { item: e.target.value })} />
                            <Input type="number" min={0} value={r.quantity} aria-label={t('sched.materials.qty')} disabled={!canEdit} onChange={(e) => set(i, { quantity: Number(e.target.value) })} />
                            <Input value={r.uom} placeholder="kg" aria-label={t('sched.materials.uom')} disabled={!canEdit} onChange={(e) => set(i, { uom: e.target.value })} />
                            {canEdit && <IconButton size="sm" icon={Trash2} label={t('common.delete')} onClick={() => setRows(list.filter((_, k) => k !== i))} />}
                        </div>
                    ))}
                    {q.data ? list.length === 0 && <p className="text-sm text-muted-foreground">{t('sched.materials.none')}</p>
                        : <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()}><span /></QueryState>}
                    {canEdit && q.data && <Button variant="outline" size="sm" onClick={() => setRows([...list, { item: '', quantity: 1, uom: '' }])}><Plus className="size-4" />{t('sched.materials.add')}</Button>}
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{canEdit ? t('common.cancel') : t('common.close')}</Button>
                    {canEdit && <Button disabled={!q.data || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>}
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
            <Toolbar>
                <SearchInput value={search} onValueChange={setSearch} placeholder={t('sched.orders.search')} aria-label={t('sched.orders.search')} />
                <FilterChip pressed={onlyLate} onPressedChange={setOnlyLate}>{t('sched.orders.only_late')}</FilterChip>
                {canEdit && <InfoTip>{t('sched.orders.terms_hint')}</InfoTip>}
            </Toolbar>
            {list.length === 0 ? <EmptyState className="rounded-lg border bg-card" icon={Package} title={t('sched.orders.empty')} description={search || onlyLate ? t('sched.orders.empty_hint') : undefined} /> : (
                <div className="overflow-hidden rounded-lg border bg-card max-sm:overflow-visible max-sm:border-0 max-sm:bg-transparent">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('sched.col_order')}</TableHead>
                                <TableHead>{t('sched.priority')}</TableHead>
                                <TableHead>{t('sched.due')}</TableHead>
                                <TableHead>{t('sched.release')}</TableHead>
                                <TableHead>{t('sched.orders.planned')}</TableHead>
                                <TableHead>{t('sched.lateness')}</TableHead>
                                <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {page.visible.map((o) => {
                                const d = detail.get(o.id);
                                return (
                                    <TableRow key={o.id}>
                                        <TableCell><div className="min-w-0">
                                            <button type="button" className="whitespace-nowrap font-medium text-primary hover:underline" onClick={() => onShow(o.id)}>{o.code}</button>
                                            <div className="text-xs text-muted-foreground sm:whitespace-nowrap">{o.item && `${o.item}, `}{fmtNum(o.quantity)} {o.uom}</div>
                                        </div></TableCell>
                                        <TableCell className="w-28 min-w-28 pr-2">
                                            <NativeSelect className="w-full" value={o.priority} disabled={!canEdit} aria-label={t('sched.priority')}
                                                onChange={(e) => terms.mutate({ id: o.id, body: { priority: Number(e.target.value) } })}>
                                                {[1, 2, 3, 4, 5, 6, 7, 8, 9].map((p) => <option key={p} value={p}>{p === 1 ? `1 (${t('sched.orders.highest')})` : p}</option>)}
                                            </NativeSelect>
                                        </TableCell>
                                        <TableCell className="px-2">
                                            <Input className="w-58 max-w-full max-sm:w-54" type="datetime-local" disabled={!canEdit} aria-label={t('sched.due')} defaultValue={o.due_at ? toLocalInput(new Date(o.due_at)) : ''}
                                                onBlur={(e) => {
                                                    const v = e.target.value;
                                                    const cur = o.due_at ? toLocalInput(new Date(o.due_at)) : '';
                                                    if (v !== cur) terms.mutate({ id: o.id, body: v ? { due_at: fromLocalInput(v) } : { clear_due: true } });
                                                }} />
                                        </TableCell>
                                        <TableCell className="px-2">
                                            <Input className="w-58 max-w-full max-sm:w-54" type="datetime-local" disabled={!canEdit} aria-label={t('sched.release')} defaultValue={o.release_at ? toLocalInput(new Date(o.release_at)) : ''}
                                                onBlur={(e) => {
                                                    const v = e.target.value;
                                                    const cur = o.release_at ? toLocalInput(new Date(o.release_at)) : '';
                                                    if (v !== cur) terms.mutate({ id: o.id, body: v ? { release_at: fromLocalInput(v) } : { clear_release: true } });
                                                }} />
                                        </TableCell>
                                        <TableCell className="whitespace-nowrap"><div>
                                            <div>{when(d?.start)}</div>
                                            {d?.end && <div className="text-xs text-muted-foreground">{t('sched.orders.until', { at: fmtWhen(d.end) })}</div>}
                                        </div></TableCell>
                                        <TableCell>
                                            {d?.due ? (d.late ? <StatusBadge tone="critical">{fmtNum(d.lateness_h, 1)} h</StatusBadge> : <span>{t('sched.on_time')}</span>) : <None />}
                                            {!d?.complete && d && <div><StatusBadge tone="warning" className="mt-1 sm:max-w-26 sm:whitespace-normal">{t('sched.orders.incomplete')}</StatusBadge></div>}
                                        </TableCell>
                                        <TableCell className="whitespace-nowrap text-right sm:pl-1">
                                            <Button size="sm" variant="ghost" className="text-primary" onClick={() => setMaterials({ id: o.id, code: o.code })}>{t('sched.materials.button')}</Button>
                                            {shortOf.has(o.id) && <div><StatusBadge tone="warning">{t('sched.materials.short')}</StatusBadge></div>}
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
        <Field label={label} className="w-full sm:w-72"><NativeSelect value={v} onChange={(e) => set(e.target.value ? Number(e.target.value) : '')}>
            <option value="">{t('sched.compare.pick')}</option>
            {plans.filter((p) => p.status !== 'archived' || p.id === v).map((p) => <option key={p.id} value={p.id}>{p.name} ({t(`sched.status.${p.status}`).toLowerCase()})</option>)}
        </NativeSelect></Field>
    );
    const change = (d: number, better: 'low' | 'high', unit: string) => {
        if (Math.abs(d) < 0.05) return <span className="text-muted-foreground">{t('sched.compare.same')}</span>;
        const good = better === 'low' ? d < 0 : d > 0;
        return <><span className="font-medium">{d > 0 ? '+' : '-'}{fmtNum(Math.abs(d), 1)}{unit}</span> <span className={good ? 'text-status-good' : 'text-status-critical'}>{t(good ? 'sched.compare.better' : 'sched.compare.worse')}</span></>;
    };
    const c = q.data;
    const figures = c && ([
        ['sched.kpi.on_time', c.a.kpi.on_time_pct, c.b.kpi.on_time_pct, 'high', ' %'],
        ['sched.kpi.late_orders', c.a.kpi.late_orders, c.b.kpi.late_orders, 'low', ''],
        ['sched.kpi.tardiness', c.a.kpi.tardiness_h, c.b.kpi.tardiness_h, 'low', ' h'],
        ['sched.kpi.utilization', c.a.kpi.utilization_pct, c.b.kpi.utilization_pct, 'high', ' %'],
        ['sched.kpi.setups', c.a.kpi.setups, c.b.kpi.setups, 'low', ''],
        ['sched.compare.setup_h', c.a.kpi.setup_h, c.b.kpi.setup_h, 'low', ' h'],
        ['sched.compare.length', c.a.kpi.makespan_h, c.b.kpi.makespan_h, 'low', ' h'],
    ] as const);
    return (
        <div className="space-y-6 pt-3">
            <div className="space-y-3">
                <p className="text-sm text-muted-foreground">{t('sched.compare.help')}</p>
                <div className="flex flex-wrap gap-4">{pick(a, setA, t('sched.compare.a'))}{pick(b, setB, t('sched.compare.b'))}</div>
            </div>
            {!c || !figures ? <EmptyState className="rounded-lg border bg-card" icon={GitCompare} title={t('sched.compare.pick')} description={t('sched.compare.pick_hint')} /> : (
                <>
                    <div className="overflow-hidden rounded-lg border bg-card">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('sched.compare.figure')}</TableHead>
                                    <TableHead className="text-right">{c.a.name}</TableHead>
                                    <TableHead className="text-right">{c.b.name}</TableHead>
                                    <TableHead className="text-right">{t('sched.compare.delta')}</TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {figures.map(([key, x, y, better, unit]) => (
                                    <TableRow key={key}>
                                        <TableCell>{t(key)}</TableCell>
                                        <TableCell className="text-right">{fmtNum(x, 1)}{unit}</TableCell>
                                        <TableCell className="text-right">{fmtNum(y, 1)}{unit}</TableCell>
                                        <TableCell className="whitespace-nowrap text-right"><span>{change(y - x, better, unit)}</span></TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                    <section className="space-y-3">
                        <h2 className="text-base font-semibold">{t('sched.compare.orders')}</h2>
                        <div className="overflow-hidden rounded-lg border bg-card">
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('sched.col_order')}</TableHead>
                                        <TableHead>{t('sched.due')}</TableHead>
                                        <TableHead>{t('sched.compare.end_a')}</TableHead>
                                        <TableHead>{t('sched.compare.end_b')}</TableHead>
                                        <TableHead className="text-right">{t('sched.compare.delta')}</TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {c.orders.map((o) => (
                                        <TableRow key={o.order_id}>
                                            <TableCell className="whitespace-nowrap font-medium">{o.code}</TableCell>
                                            <TableCell className="whitespace-nowrap">{when(o.due_at)}</TableCell>
                                            <TableCell className={cn('whitespace-nowrap', o.late_a && 'text-status-critical')}>{when(o.end_a)}</TableCell>
                                            <TableCell className={cn('whitespace-nowrap', o.late_b && 'text-status-critical')}>{when(o.end_b)}</TableCell>
                                            <TableCell className="whitespace-nowrap text-right"><span>{change(o.delta_h, 'low', ' h')}</span></TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                    </section>
                </>
            )}
        </div>
    );
}

/** An empty line under the figure, so that all stand at the same height. */
const LEVEL = '\u00a0';

/** The plan's figures, joined in one panel. */
export function PlanKpis({ view }: { view: PlanView }) {
    const { t } = useTranslation();
    const k = view.kpi;
    return (
        <KpiGrid>
            <KpiTile label={t('sched.kpi.on_time')} value={k.orders ? fmtNum(k.on_time_pct) : '–'} unit="%" period={LEVEL} help={t('sched.kpi.on_time_help')} />
            <KpiTile label={t('sched.kpi.late_orders')} value={fmtNum(k.late_orders)} unit={t('vx.panel.of', { total: fmtNum(k.orders) })} tone={k.late_orders ? 'critical' : undefined} period={k.tardiness_h > 0 ? t('sched.kpi.tardiness_short', { h: fmtNum(k.tardiness_h, 1) }) : LEVEL} />
            <KpiTile label={t('sched.kpi.placed')} value={fmtNum(k.scheduled)} unit={t('vx.panel.of', { total: fmtNum(k.ops) })} tone={k.unscheduled ? 'warning' : undefined} period={LEVEL} help={t('sched.kpi.placed_help')} />
            <KpiTile label={t('sched.kpi.makespan')} value={<span className="max-sm:whitespace-nowrap max-sm:text-xl">{k.end ? fmtWhen(k.end) : '–'}</span>} period={t('sched.kpi.in_hours', { h: fmtNum(k.makespan_h) })} />
            <KpiTile label={t('sched.kpi.utilization')} value={fmtNum(k.utilization_pct)} unit="%" period={LEVEL} help={t('sched.kpi.utilization_help')} />
            <KpiTile label={t('sched.kpi.setups')} value={fmtNum(k.setups)} period={`${fmtNum(k.setup_h, 1)} h`} />
        </KpiGrid>
    );
}
