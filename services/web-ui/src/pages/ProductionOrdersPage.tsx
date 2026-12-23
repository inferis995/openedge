import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate, useParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import { ClipboardList, FileInput, Plus, Search, Trash2 } from 'lucide-react';
import { Link } from 'react-router-dom';

import { mesApi, type OrderAction, type OrderInput, type ProductionOrder } from '@/api/mes';
import { useAuthStore } from '@/stores/useAuthStore';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { allowedActions, formatDuration } from '@/lib/mes';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { confirmAction } from '@/lib/confirm';
import { Field, Figure, MachineSelect, NativeSelect, Progress, StatusBadge, TagSelect, Unanswered } from '@/components/mes/common';
import { fmtNum, fmtTime, fromLocalInput, pct } from '@/lib/mesFormat';
import { quantityEntry, untilAnswered, type QuantityEntry } from '@/lib/quantityEntry';
import { PageHeader } from '@/components/ui/page-header';
import { OrderOperations } from '@/components/mes/OrderOperations';
import { QueryState } from '@/components/ui/page-state';
import { ColumnVisibilityMenu, DataTablePagination, DataTableToolbar } from '@/components/ui/data-table';
import { useColumnVisibility, usePagination } from '@/hooks/useDataTable';
import { useCursorList } from '@/hooks/useCursorList';
import { useOrgModules } from '@/hooks/useOrgModules';
import { CustomFieldsForm } from '@/components/custom-fields/CustomFieldsForm';
import { CustomFieldValue } from '@/components/custom-fields/CustomFieldValue';
import { CustomFieldsCard } from '@/components/custom-fields/CustomFieldsCard';
import { ActiveCustomFilters, CustomFilterMenu, CustomSortHead } from '@/components/custom-fields/CustomListTools';
import { CustomCsvButtons } from '@/components/custom-fields/CustomCsvButtons';
import { useCustomForm } from '@/components/custom-fields/useCustomForm';
import { useCustomList } from '@/components/custom-fields/useCustomList';

const STATUSES = ['', 'planned,released', 'running,paused', 'completed', 'closed'];

/** Where an order came from: by hand, or the ERP connector by its name ("erp:Gestionale"). */
function sourceLabel(t: TFunction, source: string): string {
    if (source.startsWith('erp:')) return `${t('vx.orders.source.erp')} · ${source.slice(4)}`;
    return t(`vx.orders.source.${source}`, { defaultValue: source });
}

const ProductionOrdersPage = () => {
    const { id } = useParams();
    return id ? <OrderDetail key={id} id={Number(id)} /> : <OrdersList />;
};

function OrdersList() {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const qc = useQueryClient();
    const { isAdmin } = useAuthStore();
    const [status, setStatus] = useState('');
    const [machine, setMachine] = useState<number | ''>('');
    const [text, setText] = useState('');
    const { user } = useAuthStore();
    const modules = useOrgModules(user?.org_id);
    // The organization's own fields: columns, filters and sort on the server.
    const custom = useCustomList('production_order');
    // A page of 200 at a time from the server (the plant's whole history
    // is there: "load more" under the table), 25 a page on screen.
    const list = useCursorList(['mes-orders', status, machine, text, custom.query],
        (cursor) => mesApi.ordersPage({ status, asset_id: machine || undefined, q: text }, custom.query, cursor),
        { refetchInterval: 10_000 });
    const { rows: orders, isLoading, error, refetch } = list;
    const cols = useColumnVisibility('production-orders', [...['code', 'item', 'machine', 'state', 'good', 'scrap', 'progress', 'source'].map((id) => ({
        id, label: t(id === 'machine' ? 'mes.machine' : `mes.orders.${id}`), locked: id === 'code',
    })), ...custom.columns]);
    const customShown = custom.defs.filter((d) => cols.isVisible(`cf.${d.key}`));

    const show = cols.isVisible;
    const page = usePagination(orders, 25);
    const [open, setOpen] = useState(false);
    const [form, setForm] = useState<OrderInput & { planned_start_local?: string }>({});
    const cf = useCustomForm('production_order', { state: 'planned' });
    const set = (p: Partial<typeof form>) => setForm((f) => ({ ...f, ...p }));
    const create = useMutation({
        mutationFn: () => mesApi.createOrder({ ...form, planned_start: fromLocalInput(form.planned_start_local ?? ''), custom: cf.payload() }),
        onSuccess: (o) => {
            qc.invalidateQueries({ queryKey: ['mes-orders'] });
            showApiSuccess(t('mes.orders.created', { code: o.code }));
            setOpen(false);
        },
        onError: (e) => { if (!cf.serverErrors(e)) showApiError(e, t('mes.orders.create_failed')); },
    });

    return (
        <div className="space-y-6">
            <PageHeader
                title={t('mes.orders.title')}
                icon={ClipboardList}
                description={t('mes.orders.subtitle')}
                secondaryActions={isAdmin() && (!modules || modules.has('production_orders')) ? <Button asChild variant="outline" className="gap-2"><Link to="/settings/integrations/erp"><FileInput size={16} /> {t('vx.orders.import_erp')}</Link></Button> : undefined}
                actions={<>
                {isAdmin() && <Button className="gap-2" onClick={() => { setForm({ uom: 'pz' }); cf.reset(); setOpen(true); }}><Plus size={16} /> {t('mes.orders.new')}</Button>}
                </>}
            />
            <DataTableToolbar search={text} onSearch={setText} searchPlaceholder={t('mes.orders.search')}
                filters={<>
                    <NativeSelect className="w-48" value={status} onChange={(e) => setStatus(e.target.value)} aria-label={t('mes.orders.filter_status')}>
                        {STATUSES.map((s) => <option key={s} value={s}>{t(`mes.orders.filter.${s ? s.split(',')[0] : 'all'}`)}</option>)}
                    </NativeSelect>
                    <div className="w-56"><MachineSelect value={machine} onChange={setMachine} allowAll /></div>
                    <CustomFilterMenu list={custom} />
                </>}
                actions={<>
                    <CustomCsvButtons entity="production_order" query={custom.query} canImport={isAdmin()} onImported={() => void refetch()} />
                    <ColumnVisibilityMenu {...cols} />
                </>} />
            <ActiveCustomFilters list={custom} />
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('vx.orders.load_failed')}>
                {orders.length === 0 ? (
                    status || machine || text || custom.active ? (
                        <EmptyState icon={Search} title={t('vx.orders.no_match')} description={t('vx.orders.no_match_hint')} />
                    ) : (
                        <EmptyState icon={ClipboardList} title={t('vx.orders.empty')} description={t('vx.orders.empty_hint')}
                            action={isAdmin() ? <div className="flex flex-wrap justify-center gap-2">
                                <Button className="gap-2" onClick={() => { setForm({ uom: 'pz' }); cf.reset(); setOpen(true); }}><Plus size={16} /> {t('mes.orders.new')}</Button>
                                <Button asChild variant="outline" className="gap-2"><Link to="/settings/integrations/erp"><FileInput size={16} /> {t('vx.orders.import_erp')}</Link></Button>
                            </div> : undefined} />
                    )
                ) : (
                    <>
                        <div className="overflow-x-auto rounded-md border">
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('mes.orders.code')}</TableHead>
                                        {show('item') && <TableHead>{t('mes.orders.item')}</TableHead>}
                                        {show('machine') && <TableHead>{t('mes.machine')}</TableHead>}
                                        {show('state') && <TableHead>{t('mes.orders.state')}</TableHead>}
                                        {show('good') && <TableHead className="text-right">{t('mes.orders.good')}</TableHead>}
                                        {show('scrap') && <TableHead className="text-right">{t('mes.orders.scrap')}</TableHead>}
                                        {show('progress') && <TableHead className="w-44">{t('mes.orders.progress')}</TableHead>}
                                        {show('source') && <TableHead>{t('mes.orders.source')}</TableHead>}
                                        {customShown.map((d) => <CustomSortHead key={d.key} d={d} list={custom} />)}
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {page.visible.map((o) => (
                                        <TableRow key={o.id} className="cursor-pointer" onClick={() => navigate(`/production-orders/${o.id}`)}>
                                            <TableCell className="whitespace-nowrap font-medium"><Link to={`/production-orders/${o.id}`} className="hover:underline" onClick={(e) => e.stopPropagation()}>{o.code}</Link></TableCell>
                                            {show('item') && <TableCell className="whitespace-nowrap">{o.item}</TableCell>}
                                            {show('machine') && <TableCell className="whitespace-nowrap">{o.asset_name || '—'}</TableCell>}
                                            {show('state') && <TableCell><StatusBadge status={o.status} /></TableCell>}
                                            {show('good') && <TableCell className="whitespace-nowrap text-right tabular-nums">{fmtNum(o.good_qty)} / {fmtNum(o.quantity)} {o.uom}</TableCell>}
                                            {show('scrap') && <TableCell className="text-right tabular-nums">{fmtNum(o.scrap_qty)}</TableCell>}
                                            {show('progress') && <TableCell><div className="flex items-center gap-2"><Progress value={o.progress} /><span className="w-10 text-right text-xs tabular-nums text-muted-foreground">{pct(o.progress)}%</span></div></TableCell>}
                                            {show('source') && <TableCell className="whitespace-nowrap text-xs text-muted-foreground">{sourceLabel(t, o.source)}</TableCell>}
                                            {customShown.map((d) => <TableCell key={d.key} className="whitespace-nowrap"><CustomFieldValue def={d} value={o.custom?.[d.key]} lang={custom.lang} /></TableCell>)}
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                        <DataTablePagination {...page} more={list} />
                    </>
                )}
            </QueryState>
            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className="max-h-[92vh] max-w-2xl overflow-y-auto">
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
                    {cf.has && <div className="border-t pt-4"><CustomFieldsForm {...cf.formProps} idPrefix="order-cf" /></div>}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setOpen(false)}>{t('common.cancel')}</Button>
                        <Button disabled={!form.code || create.isPending} onClick={() => { if (cf.validate()) create.mutate(); }}>{t('common.save')}</Button>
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
    const { data, isLoading, error, refetch } = useQuery({ queryKey: ['mes-order', id], queryFn: () => mesApi.order(id), refetchInterval: 5_000 });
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
        ...untilAnswered,
        mutationFn: ({ order, entry }: { order: number; entry: QuantityEntry }) => mesApi.quantity(order, entry),
        onSuccess: () => { setGood(''); setScrap(''); refresh(); },
        onError: (e) => showApiError(e, t('mes.orders.quantity_failed')),
    });
    const del = useMutation({
        mutationFn: () => mesApi.deleteOrder(id),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['mes-orders'] }); navigate('/production-orders'); },
        onError: (e) => showApiError(e),
    });
    if (isLoading || error || !data) {
        return (
            <div className="space-y-6">
                <PageHeader title={t('vx.orders.order')} icon={ClipboardList} breadcrumbs={[{ label: t('mes.orders.title'), to: '/production-orders' }, { label: `#${id}` }]} />
                <QueryState isLoading={isLoading} error={error ?? new Error(t('vx.orders.not_found'))} onRetry={() => void refetch()} errorTitle={t('vx.orders.load_one_failed')} skeleton="cards"><span /></QueryState>
            </div>
        );
    }
    const o: ProductionOrder = data.order;
    const oee = data.oee;
    return (
        <div className="space-y-6">
            <PageHeader
                title={o.code}
                icon={ClipboardList}
                breadcrumbs={[{ label: t('mes.orders.title'), to: '/production-orders' }, { label: o.code }]}
                description={<>{o.item}{o.item_description && ` — ${o.item_description}`} · {o.asset_name || t('mes.no_machine')} · {sourceLabel(t, o.source)}</>}
                secondaryActions={isAdmin() && (o.status === 'planned' || o.status === 'released') ? (
                    <Button variant="ghost" className="gap-1 text-status-critical" onClick={async () => {
                        if (await confirmAction({ title: t('mes.orders.delete_confirm', { code: o.code }), destructive: true })) del.mutate();
                    }}><Trash2 size={16} /> {t('common.delete')}</Button>
                ) : undefined}
                actions={<div className="flex flex-wrap gap-2">
                    {allowedActions(o.status).map((a) => (
                        <Button key={a} variant={a === 'complete' || a === 'close' ? 'default' : 'outline'} disabled={act.isPending}
                            onClick={() => act.mutate(a)}>{t(`mes.action.${a}`)}</Button>
                    ))}
                </div>}
            >
                <div className="pt-1"><StatusBadge status={o.status} /></div>
            </PageHeader>
            <div className="grid grid-cols-2 gap-3 md:grid-cols-4 lg:grid-cols-7">
                <Figure label={t('mes.orders.good')} value={fmtNum(o.good_qty)} unit={`/ ${fmtNum(o.quantity)} ${o.uom}`} tone="good" />
                <Figure label={t('mes.orders.scrap')} value={fmtNum(o.scrap_qty)} tone={o.scrap_qty > 0 ? 'warn' : undefined} />
                <Figure label={t('mes.orders.progress')} value={pct(o.progress)} unit="%" />
                <Figure label="OEE" value={pct(oee.oee)} unit="%" help={t('vx.oee_formula')} period={t('vx.panel.this_order')} />
                <Figure label={t('mes.availability')} value={pct(oee.availability)} unit="%" help={t('vx.availability_formula')} />
                <Figure label={t('mes.performance')} value={pct(oee.performance)} unit="%" help={t('vx.performance_formula')} />
                <Figure label={t('mes.quality')} value={pct(oee.quality)} unit="%" help={t('vx.quality_formula')} />
            </div>
            <CustomFieldsCard key={`${o.id}-${o.status}`} entity="production_order" id={o.id} onSaved={refresh} />
            <OrderOperations order={o} />
            <div className="grid gap-6 lg:grid-cols-2">
                <section className="space-y-2">
                    <h2 className="font-semibold">{t('mes.orders.timeline')}</h2>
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
                            <Button variant="outline" disabled={qty.isPending || (!good && !scrap)} onClick={() => qty.mutate({ order: id, entry: quantityEntry(Number(good) || 0, Number(scrap) || 0) })}>{t('mes.orders.record')}</Button>
                            <Unanswered entry={qty} />
                        </div>
                    )}
                </section>
                <section className="space-y-2">
                    <h2 className="font-semibold">{t('mes.downtime.title')}</h2>
                    {data.downtime.length === 0 ? <p className="text-sm text-muted-foreground">{t('mes.downtime.none')}</p> : (
                        <div className="rounded-md border">
                            <Table>
                                <TableBody>
                                    {data.downtime.map((d) => (
                                        <TableRow key={d.id}>
                                            <TableCell className="text-xs">{fmtTime(d.start_at)}</TableCell>
                                            <TableCell>{formatDuration(d.seconds)}</TableCell>
                                            <TableCell>{d.reason_name || <ToneBadge tone="warning">{t('mes.downtime.to_justify')}</ToneBadge>}</TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                    )}
                    <h2 className="pt-2 font-semibold">{t('mes.orders.process_values')}</h2>
                    <div className="rounded-md border">
                        <Table>
                            <TableHeader><TableRow><TableHead>{t('vx.orders.tag')}</TableHead><TableHead className="text-right">{t('vx.orders.min')}</TableHead><TableHead className="text-right">{t('vx.orders.avg')}</TableHead><TableHead className="text-right">{t('vx.orders.max')}</TableHead><TableHead className="text-right">{t('vx.orders.samples')}</TableHead></TableRow></TableHeader>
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
                            <h2 className="pt-2 font-semibold">{t('mes.trace.lots')}</h2>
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
