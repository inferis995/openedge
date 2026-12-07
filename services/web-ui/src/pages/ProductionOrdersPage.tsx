import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate, useParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { ClipboardList, Plus, Search, ArrowLeft, Trash2 } from 'lucide-react';

import { mesApi, type OrderAction, type OrderInput, type ProductionOrder } from '@/api/mes';
import { useAuthStore } from '@/stores/useAuthStore';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { allowedActions, formatDuration } from '@/lib/mes';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { confirmAction } from '@/lib/confirm';
import { Field, Figure, MachineSelect, NativeSelect, Progress, StatusBadge, TagSelect } from '@/components/mes/common';
import { fmtNum, fmtTime, fromLocalInput, pct } from '@/lib/mesFormat';

const STATUSES = ['', 'planned,released', 'running,paused', 'completed', 'closed'];

const ProductionOrdersPage = () => {
    const { id } = useParams();
    return id ? <OrderDetail id={Number(id)} /> : <OrdersList />;
};

function OrdersList() {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const qc = useQueryClient();
    const { isAdmin } = useAuthStore();
    const [status, setStatus] = useState('');
    const [machine, setMachine] = useState<number | ''>('');
    const [text, setText] = useState('');
    const { data: orders = [], isLoading } = useQuery({
        queryKey: ['mes-orders', status, machine, text],
        queryFn: () => mesApi.orders({ status, asset_id: machine || undefined, q: text }),
        refetchInterval: 10_000,
    });
    const [open, setOpen] = useState(false);
    const [form, setForm] = useState<OrderInput & { planned_start_local?: string }>({});
    const set = (p: Partial<typeof form>) => setForm((f) => ({ ...f, ...p }));
    const create = useMutation({
        mutationFn: () => mesApi.createOrder({ ...form, planned_start: fromLocalInput(form.planned_start_local ?? '') }),
        onSuccess: (o) => {
            qc.invalidateQueries({ queryKey: ['mes-orders'] });
            showApiSuccess(t('mes.orders.created', { code: o.code }));
            setOpen(false);
        },
        onError: (e) => showApiError(e, t('mes.orders.create_failed')),
    });

    return (
        <div className="space-y-6">
            <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <div>
                    <h2 className="flex items-center gap-2 text-2xl font-semibold tracking-tight"><ClipboardList size={22} /> {t('mes.orders.title')}</h2>
                    <p className="text-muted-foreground">{t('mes.orders.subtitle')}</p>
                </div>
                {isAdmin() && <Button className="gap-2" onClick={() => { setForm({ uom: 'pz' }); setOpen(true); }}><Plus size={16} /> {t('mes.orders.new')}</Button>}
            </div>
            <div className="grid gap-3 sm:grid-cols-3">
                <div className="relative">
                    <Search className="absolute left-3 top-3 h-4 w-4 text-muted-foreground" />
                    <Input className="pl-9" placeholder={t('mes.orders.search')} value={text} onChange={(e) => setText(e.target.value)} />
                </div>
                <NativeSelect value={status} onChange={(e) => setStatus(e.target.value)} aria-label={t('mes.orders.filter_status')}>
                    {STATUSES.map((s) => <option key={s} value={s}>{t(`mes.orders.filter.${s ? s.split(',')[0] : 'all'}`)}</option>)}
                </NativeSelect>
                <MachineSelect value={machine} onChange={setMachine} allowAll />
            </div>
            {!isLoading && orders.length === 0 ? (
                <EmptyState icon={ClipboardList} title={t('mes.orders.empty')} description={t('mes.orders.empty_hint')} />
            ) : (
                <div className="overflow-x-auto rounded-md border">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('mes.orders.code')}</TableHead>
                                <TableHead>{t('mes.orders.item')}</TableHead>
                                <TableHead>{t('mes.machine')}</TableHead>
                                <TableHead>{t('mes.orders.state')}</TableHead>
                                <TableHead className="text-right">{t('mes.orders.good')}</TableHead>
                                <TableHead className="text-right">{t('mes.orders.scrap')}</TableHead>
                                <TableHead className="w-40">{t('mes.orders.progress')}</TableHead>
                                <TableHead>{t('mes.orders.source')}</TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {orders.map((o) => (
                                <TableRow key={o.id} className="cursor-pointer" onClick={() => navigate(`/production-orders/${o.id}`)}>
                                    <TableCell className="font-medium">{o.code}</TableCell>
                                    <TableCell>{o.item}</TableCell>
                                    <TableCell>{o.asset_name || '—'}</TableCell>
                                    <TableCell><StatusBadge status={o.status} /></TableCell>
                                    <TableCell className="text-right tabular-nums">{fmtNum(o.good_qty)} / {fmtNum(o.quantity)} {o.uom}</TableCell>
                                    <TableCell className="text-right tabular-nums">{fmtNum(o.scrap_qty)}</TableCell>
                                    <TableCell><Progress value={o.progress} /></TableCell>
                                    <TableCell className="text-xs text-muted-foreground">{o.source}</TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
            )}
            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className="max-w-2xl">
                    <DialogHeader><DialogTitle>{t('mes.orders.new')}</DialogTitle></DialogHeader>
                    <div className="grid gap-3 sm:grid-cols-2">
                        <Field label={t('mes.orders.code')}><Input value={form.code ?? ''} onChange={(e) => set({ code: e.target.value })} /></Field>
                        <Field label={t('mes.orders.item')}><Input value={form.item ?? ''} onChange={(e) => set({ item: e.target.value })} /></Field>
                        <Field label={t('mes.orders.quantity')}><Input type="number" min={0} value={form.quantity ?? ''} onChange={(e) => set({ quantity: Number(e.target.value) })} /></Field>
                        <Field label={t('mes.orders.uom')}><Input value={form.uom ?? ''} onChange={(e) => set({ uom: e.target.value })} /></Field>
                        <Field label={t('mes.machine')}><MachineSelect value={form.asset_id ?? ''} onChange={(v) => set({ asset_id: v || undefined })} /></Field>
                        <Field label={t('mes.orders.planned_start')}><Input type="datetime-local" value={form.planned_start_local ?? ''} onChange={(e) => set({ planned_start_local: e.target.value })} /></Field>
                        <Field label={t('mes.orders.total_tag')}><TagSelect value={form.total_tag_id ?? ''} onChange={(v) => set({ total_tag_id: v || undefined })} /></Field>
                        <Field label={t('mes.orders.scrap_tag')}><TagSelect value={form.scrap_tag_id ?? ''} onChange={(v) => set({ scrap_tag_id: v || undefined })} /></Field>
                        <Field label={t('mes.orders.good_tag')}><TagSelect value={form.good_tag_id ?? ''} onChange={(v) => set({ good_tag_id: v || undefined })} /></Field>
                        <Field label={t('mes.orders.ideal_cycle')}><Input type="number" min={0} step="0.1" value={form.ideal_cycle_s ?? ''} onChange={(e) => set({ ideal_cycle_s: Number(e.target.value) })} /></Field>
                        <Field label={t('mes.orders.counter_max')}><Input type="number" min={0} value={form.counter_max ?? ''} onChange={(e) => set({ counter_max: Number(e.target.value) })} /></Field>
                    </div>
                    <p className="text-xs text-muted-foreground">{t('mes.orders.counters_hint')}</p>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setOpen(false)}>{t('common.cancel')}</Button>
                        <Button disabled={!form.code || create.isPending} onClick={() => create.mutate()}>{t('common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}

function OrderDetail({ id }: { id: number }) {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const qc = useQueryClient();
    const { isAdmin } = useAuthStore();
    const { data, isLoading } = useQuery({ queryKey: ['mes-order', id], queryFn: () => mesApi.order(id), refetchInterval: 5_000 });
    const [good, setGood] = useState('');
    const [scrap, setScrap] = useState('');
    const refresh = () => {
        qc.invalidateQueries({ queryKey: ['mes-order', id] });
        qc.invalidateQueries({ queryKey: ['mes-orders'] });
    };
    const act = useMutation({
        mutationFn: (a: OrderAction) => mesApi.action(id, a),
        onSuccess: refresh,
        onError: (e) => showApiError(e, t('mes.orders.action_failed')),
    });
    const qty = useMutation({
        mutationFn: () => mesApi.quantity(id, Number(good) || 0, Number(scrap) || 0),
        onSuccess: () => { setGood(''); setScrap(''); refresh(); },
        onError: (e) => showApiError(e, t('mes.orders.quantity_failed')),
    });
    const del = useMutation({
        mutationFn: () => mesApi.deleteOrder(id),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['mes-orders'] }); navigate('/production-orders'); },
        onError: (e) => showApiError(e),
    });
    if (isLoading || !data) return <div className="text-muted-foreground">{t('common.loading')}</div>;
    const o: ProductionOrder = data.order;
    const oee = data.oee;
    return (
        <div className="space-y-6">
            <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
                <div>
                    <Button variant="ghost" size="sm" className="mb-2 gap-1" onClick={() => navigate('/production-orders')}><ArrowLeft size={14} /> {t('mes.orders.title')}</Button>
                    <h2 className="flex flex-wrap items-center gap-3 text-2xl font-semibold tracking-tight">{o.code} <StatusBadge status={o.status} /></h2>
                    <p className="text-muted-foreground">{o.item} {o.item_description && `— ${o.item_description}`} · {o.asset_name || t('mes.no_machine')} · {o.source}</p>
                </div>
                <div className="flex flex-wrap gap-2">
                    {allowedActions(o.status).map((a) => (
                        <Button key={a} variant={a === 'complete' || a === 'close' ? 'default' : 'outline'} disabled={act.isPending}
                            onClick={() => act.mutate(a)}>{t(`mes.action.${a}`)}</Button>
                    ))}
                    {isAdmin() && (o.status === 'planned' || o.status === 'released') && (
                        <Button variant="ghost" className="text-destructive" onClick={async () => {
                            if (await confirmAction({ title: t('mes.orders.delete_confirm', { code: o.code }), destructive: true })) del.mutate();
                        }}><Trash2 size={16} /></Button>
                    )}
                </div>
            </div>
            <div className="grid grid-cols-2 gap-3 md:grid-cols-4 lg:grid-cols-7">
                <Figure label={t('mes.orders.good')} value={fmtNum(o.good_qty)} unit={`/ ${fmtNum(o.quantity)} ${o.uom}`} tone="good" />
                <Figure label={t('mes.orders.scrap')} value={fmtNum(o.scrap_qty)} tone={o.scrap_qty > 0 ? 'warn' : undefined} />
                <Figure label={t('mes.orders.progress')} value={pct(o.progress)} unit="%" />
                <Figure label="OEE" value={pct(oee.oee)} unit="%" />
                <Figure label={t('mes.availability')} value={pct(oee.availability)} unit="%" />
                <Figure label={t('mes.performance')} value={pct(oee.performance)} unit="%" />
                <Figure label={t('mes.quality')} value={pct(oee.quality)} unit="%" />
            </div>
            <div className="grid gap-6 lg:grid-cols-2">
                <section className="space-y-2">
                    <h3 className="font-semibold">{t('mes.orders.timeline')}</h3>
                    <div className="text-sm text-muted-foreground">
                        {t('mes.orders.started')}: {fmtTime(o.started_at)} · {t('mes.orders.completed_at')}: {fmtTime(o.completed_at)} · {t('mes.orders.run_time')}: {formatDuration(data.active_seconds)}
                    </div>
                    <div className="max-h-72 overflow-y-auto rounded-md border">
                        <Table>
                            <TableBody>
                                {data.events.map((e) => (
                                    <TableRow key={e.id}>
                                        <TableCell className="whitespace-nowrap text-xs">{fmtTime(e.at)}</TableCell>
                                        <TableCell>{e.kind === 'status' ? `${e.from_status ? t(`mes.status.${e.from_status}`) + ' → ' : ''}${t(`mes.status.${e.to_status}`)}`
                                            : `+${fmtNum(e.good_delta, 2)} ${t('mes.orders.good').toLowerCase()} / +${fmtNum(e.scrap_delta, 2)} ${t('mes.orders.scrap').toLowerCase()}`}</TableCell>
                                        <TableCell className="text-xs text-muted-foreground">{e.by} {e.reason}</TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                    {(o.status === 'running' || o.status === 'paused' || o.status === 'completed') && (
                        <div className="flex flex-wrap items-end gap-2">
                            <Field label={t('mes.orders.add_good')}><Input className="w-28" type="number" value={good} onChange={(e) => setGood(e.target.value)} /></Field>
                            <Field label={t('mes.orders.add_scrap')}><Input className="w-28" type="number" value={scrap} onChange={(e) => setScrap(e.target.value)} /></Field>
                            <Button variant="outline" disabled={qty.isPending || (!good && !scrap)} onClick={() => qty.mutate()}>{t('mes.orders.record')}</Button>
                        </div>
                    )}
                </section>
                <section className="space-y-2">
                    <h3 className="font-semibold">{t('mes.downtime.title')}</h3>
                    {data.downtime.length === 0 ? <p className="text-sm text-muted-foreground">{t('mes.downtime.none')}</p> : (
                        <div className="rounded-md border">
                            <Table>
                                <TableBody>
                                    {data.downtime.map((d) => (
                                        <TableRow key={d.id}>
                                            <TableCell className="text-xs">{fmtTime(d.start_at)}</TableCell>
                                            <TableCell>{formatDuration(d.seconds)}</TableCell>
                                            <TableCell>{d.reason_name || <span className="text-amber-600">{t('mes.downtime.to_justify')}</span>}</TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                    )}
                    <h3 className="pt-2 font-semibold">{t('mes.orders.process_values')}</h3>
                    <div className="rounded-md border">
                        <Table>
                            <TableHeader><TableRow><TableHead>Tag</TableHead><TableHead className="text-right">min</TableHead><TableHead className="text-right">avg</TableHead><TableHead className="text-right">max</TableHead><TableHead className="text-right">n</TableHead></TableRow></TableHeader>
                            <TableBody>
                                {data.process_values.map((p) => (
                                    <TableRow key={p.tag_id}>
                                        <TableCell>{p.alias} <span className="text-xs text-muted-foreground">{p.unit}</span></TableCell>
                                        <TableCell className="text-right tabular-nums">{fmtNum(p.min, 2)}</TableCell>
                                        <TableCell className="text-right tabular-nums">{fmtNum(p.avg, 2)}</TableCell>
                                        <TableCell className="text-right tabular-nums">{fmtNum(p.max, 2)}</TableCell>
                                        <TableCell className="text-right tabular-nums">{p.samples}</TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                    {data.lots && data.lots.length > 0 && (
                        <>
                            <h3 className="pt-2 font-semibold">{t('mes.trace.lots')}</h3>
                            <ul className="text-sm">
                                {data.lots.map((l) => (
                                    <li key={l.id}>{t(`mes.trace.${l.kind}`)}: <span className="font-medium">{l.lot_code}</span> {l.item} — {fmtNum(l.quantity, 2)} {l.uom}</li>
                                ))}
                            </ul>
                        </>
                    )}
                </section>
            </div>
        </div>
    );
}

export default ProductionOrdersPage;
