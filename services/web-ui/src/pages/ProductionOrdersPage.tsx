import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate, useParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import { ClipboardList, Pencil, Plus, Search, Trash2, XCircle } from '@/components/icons';
import { Link } from 'react-router-dom';

import { mesApi, type OrderAction, type OrderEvent, type ProductionOrder } from '@/api/mes';
import { useAuthStore } from '@/stores/useAuthStore';
import { showApiError } from '@/lib/api-error-handler';
import { allowedActions, cancellable, formatDuration } from '@/lib/mes';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { NativeSelect } from '@/components/ui/native-select';
import { EmptyState } from '@/components/ui/empty-state';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { confirmAction } from '@/lib/confirm';
import { Field, MachineSelect, Progress, StatusBadge, Unanswered } from '@/components/mes/common';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Segmented } from '@/components/ui/filters';
import { MoreActions } from '@/components/ui/more-actions';
import { InfoTip } from '@/components/verticals/kit';
import { fmtNum, fmtWhen, MAIN_ACTION, pct } from '@/lib/mesFormat';
import { PageHeader } from '@/components/ui/page-header';
import { OrderFormDialog } from '@/components/mes/OrderFormDialog';
import { useScrapReasons } from '@/components/mes/PiecesDialog';
import { ReasonDialog, type ReasonAsk } from '@/components/mes/ReasonDialog';
import { useProductionAccess } from '@/hooks/useProductionAccess';
import { OrderOperations } from '@/components/mes/OrderOperations';
import { ProcessValues } from '@/components/mes/ProcessValues';
import { QueryState } from '@/components/ui/page-state';
import { ColumnVisibilityMenu, DataTablePagination, DataTableToolbar } from '@/components/ui/data-table';
import { useColumnVisibility, usePagination } from '@/hooks/useDataTable';
import { useCursorList } from '@/hooks/useCursorList';
import { useQuantityEntry } from '@/hooks/useQuantityEntry';
import { useOrgModules } from '@/hooks/useOrgModules';
import { CustomFieldValue } from '@/components/custom-fields/CustomFieldValue';
import { CustomFieldsCard } from '@/components/custom-fields/CustomFieldsCard';
import { ActiveCustomFilters, CustomFilterMenu, CustomSortHead } from '@/components/custom-fields/CustomListTools';
import { CustomCsvButtons } from '@/components/custom-fields/CustomCsvButtons';
import { useCustomList } from '@/components/custom-fields/useCustomList';

const STATUSES = ['', 'planned,released', 'running,paused', 'completed', 'closed', 'cancelled'];

/** Where an order came from: by hand, or the ERP connector by its name ("erp:Gestionale"). */
function sourceLabel(t: TFunction, source: string): string {
    if (source.startsWith('erp:')) return `${t('vx.orders.source.erp')}, ${source.slice(4)}`;
    return t(`vx.orders.source.${source}`, { defaultValue: source });
}

const ProductionOrdersPage = () => {
    const { id } = useParams();
    return id ? <OrderDetail key={id} id={Number(id)} /> : <OrdersList />;
};

function OrdersList() {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const { isAdmin } = useAuthStore();
    const { plan } = useProductionAccess();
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
    const openNew = () => setOpen(true);
    // Nothing yet: the page's buttons are in the empty state.
    const nothing = !isLoading && !error && orders.length === 0 && !(status || machine || text || custom.active);
    return (
        <div className="space-y-6">
            <PageHeader
                title={t('mes.orders.title')}
                description={t('mes.orders.subtitle')}
                secondaryActions={!nothing && isAdmin() && (!modules || modules.has('production_orders')) ? <Button asChild variant="outline"><Link to="/settings/integrations/erp">{t('vx.orders.import_erp')}</Link></Button> : undefined}
                actions={!nothing && plan ? <Button onClick={openNew}><Plus size={16} /> {t('mes.orders.new')}</Button> : undefined}
            />
            <div className="space-y-3">
                <Segmented className={SEG} label={t('mes.orders.filter_status')} value={status} onValueChange={setStatus}
                    options={STATUSES.map((s) => ({ value: s, label: t(`mes.orders.filter.${s ? s.split(',')[0] : 'all'}`) }))} />
                <DataTableToolbar search={text} onSearch={setText} searchPlaceholder={t('mes.orders.search')}
                    filters={<>
                        <MachineSelect className="w-56" value={machine} onChange={setMachine} allowAll label={t('mes.machine')} />
                        <CustomFilterMenu list={custom} />
                    </>}
                    actions={<>
                        <CustomCsvButtons entity="production_order" query={custom.query} canImport={isAdmin()} onImported={() => void refetch()} />
                        <ColumnVisibilityMenu {...cols} />
                    </>} />
                <ActiveCustomFilters list={custom} />
                <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('vx.orders.load_failed')}>
                    {orders.length === 0 ? (
                        <div className="rounded-lg border bg-card">
                            {status || machine || text || custom.active ? (
                                <EmptyState icon={Search} title={t('vx.orders.no_match')} description={t('vx.orders.no_match_hint')} />
                            ) : (
                                <EmptyState icon={ClipboardList} title={t('vx.orders.empty')} description={t('vx.orders.empty_hint')}
                                    action={plan ? <div className="flex flex-wrap justify-center gap-2">
                                        <Button onClick={openNew}><Plus size={16} /> {t('mes.orders.new')}</Button>
                                        {isAdmin() && <Button asChild variant="outline"><Link to="/settings/integrations/erp">{t('vx.orders.import_erp')}</Link></Button>}
                                    </div> : undefined} />
                            )}
                        </div>
                    ) : (
                        <div>
                            <div className="overflow-hidden rounded-lg border bg-card max-sm:overflow-visible max-sm:border-0 max-sm:bg-transparent">
                                <Table>
                                    <TableHeader>
                                        <TableRow>
                                            <TableHead>{t('mes.orders.code')}</TableHead>
                                            {show('item') && <TableHead>{t('mes.orders.item')}</TableHead>}
                                            {show('machine') && <TableHead>{t('mes.machine')}</TableHead>}
                                            {show('state') && <TableHead>{t('mes.orders.state')}</TableHead>}
                                            {show('good') && <TableHead className="text-right">{t('mes.orders.good')}</TableHead>}
                                            {show('scrap') && <TableHead className="text-right">{t('mes.orders.scrap')}</TableHead>}
                                            {show('progress') && <TableHead className="w-56">{t('mes.orders.progress')}</TableHead>}
                                            {show('source') && <TableHead>{t('mes.orders.source')}</TableHead>}
                                            {customShown.map((d) => <CustomSortHead key={d.key} d={d} list={custom} />)}
                                        </TableRow>
                                    </TableHeader>
                                    <TableBody>
                                        {page.visible.map((o) => (
                                            <TableRow key={o.id} className="cursor-pointer" onClick={() => navigate(`/production-orders/${o.id}`)}>
                                                <TableCell className="whitespace-nowrap font-medium"><Link to={`/production-orders/${o.id}`} className="text-primary hover:underline" onClick={(e) => e.stopPropagation()}>{o.code}</Link></TableCell>
                                                {show('item') && <TableCell className="whitespace-nowrap">{o.item || <None />}</TableCell>}
                                                {show('machine') && <TableCell className="whitespace-nowrap">{o.asset_name || <None />}</TableCell>}
                                                {show('state') && <TableCell><StatusBadge status={o.status} /></TableCell>}
                                                {show('good') && <TableCell className="whitespace-nowrap text-right"><span><span className="font-medium">{fmtNum(o.good_qty)}</span> <span className="text-muted-foreground">{t('vx.panel.of', { total: fmtNum(o.quantity) })} {o.uom}</span></span></TableCell>}
                                                {show('scrap') && <TableCell className="text-right">{fmtNum(o.scrap_qty)}</TableCell>}
                                                {show('progress') && <TableCell><div className="flex w-full items-center justify-end gap-3"><Progress value={o.progress} className="max-sm:max-w-40" /><span className="w-16 shrink-0 whitespace-nowrap text-right">{pct(o.progress)}<span className="text-muted-foreground"> %</span></span></div></TableCell>}
                                                {show('source') && <TableCell className="whitespace-nowrap text-muted-foreground"><span className="inline-block first-letter:uppercase">{sourceLabel(t, o.source)}</span></TableCell>}
                                                {customShown.map((d) => <TableCell key={d.key} className="whitespace-nowrap"><CustomFieldValue def={d} value={o.custom?.[d.key]} lang={custom.lang} /></TableCell>)}
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            </div>
                            <DataTablePagination {...page} more={list} />
                        </div>
                    )}
                </QueryState>
            </div>
            <OrderFormDialog open={open} onClose={() => setOpen(false)} />
        </div>
    );
}

/** Words of different length: each choice as wide as its own, scrolling when they do not fit. */
const SEG = '[&>button]:shrink-0 [&>button]:basis-auto';

const None = () => <span className="text-muted-foreground">–</span>;

/** What an event of the order's story says: the state it took, the pieces, the note. */
function eventText(t: TFunction, e: OrderEvent): string {
    if (e.kind === 'status') return t(`mes.status.${e.to_status}`);
    // The steps of a routed order: the server writes them too, the API type does not name them.
    if ((e.kind as string) === 'operation') return `${t('mesRouting.operation')}: ${t(`mesRouting.status.${e.to_status}`).toLowerCase()}`;
    return [e.good_delta && `+${fmtNum(e.good_delta, 2)} ${t('mes.orders.good').toLowerCase()}`, e.scrap_delta && `+${fmtNum(e.scrap_delta, 2)} ${t('mes.orders.scrap').toLowerCase()}${e.defect ? ` (${e.defect})` : ''}`,
        e.rework_delta && `${fmtNum(e.rework_delta, 2)} ${t('prod.pieces.rework').toLowerCase()}`]
        .filter(Boolean).join(', ') || (e.kind === 'note' ? e.reason ?? '' : '');
}

function OrderDetail({ id }: { id: number }) {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const qc = useQueryClient();
    const { manage, plan, operate } = useProductionAccess();
    const { data: reasons = [] } = useScrapReasons();
    const [editing, setEditing] = useState(false);
    const [ask, setAsk] = useState<ReasonAsk | null>(null);
    const { data, isLoading, error, refetch } = useQuery({ queryKey: ['mes-order', id], queryFn: () => mesApi.order(id), refetchInterval: 5_000 });
    const [good, setGood] = useState('');
    const [scrap, setScrap] = useState('');
    const [rework, setRework] = useState('');
    const [defect, setDefect] = useState('');
    const refresh = () => {
        qc.invalidateQueries({ queryKey: ['mes-order', id] });
        qc.invalidateQueries({ queryKey: ['mes-orders'] });
    };
    const act = useMutation({
        mutationFn: ({ a, reason }: { a: OrderAction; reason?: string }) => mesApi.action(id, a, reason),
        onSuccess: refresh,
        onError: (e) => showApiError(e, t('mes.orders.action_failed')),
    });
    const pieces = useQuantityEntry(id, () => { setGood(''); setScrap(''); setRework(''); setDefect(''); refresh(); });
    const del = useMutation({
        mutationFn: () => mesApi.deleteOrder(id),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['mes-orders'] }); navigate('/production-orders'); },
        onError: (e) => showApiError(e),
    });
    if (isLoading || error || !data) {
        return (
            <div className="space-y-6">
                <PageHeader title={t('vx.orders.order')} breadcrumbs={[{ label: t('mes.orders.title'), to: '/production-orders' }, { label: `#${id}` }]} />
                <QueryState isLoading={isLoading} error={error ?? (isLoading ? undefined : new Error(t('vx.orders.not_found')))} onRetry={() => void refetch()} errorTitle={t('vx.orders.load_one_failed')} skeleton="cards"><span /></QueryState>
            </div>
        );
    }
    const o: ProductionOrder = data.order;
    const oee = data.oee;
    const made = o.good_qty + o.scrap_qty;
    const byHand = operate && (o.status === 'running' || o.status === 'paused' || o.status === 'completed');
    const mayDo = (a: OrderAction) => (a === 'close' ? manage : a === 'reopen' ? plan : operate);
    const press = (a: OrderAction) => {
        if (a === 'pause') setAsk({ title: t('prod.order.pause'), confirm: t('mes.action.pause'), onConfirm: (reason) => act.mutate({ a, reason }) });
        else act.mutate({ a });
    };
    return (
        <div className="space-y-6">
            <PageHeader
                title={<span className="flex flex-wrap items-center gap-x-4 gap-y-1">{o.code} <StatusBadge status={o.status} /></span>}
                breadcrumbs={[{ label: t('mes.orders.title'), to: '/production-orders' }, { label: o.code }]}
                description={[o.item, o.item_description].filter(Boolean).join(', ')}
                actions={<>
                    {allowedActions(o.status).filter(mayDo).map((a) => (
                        <Button key={a} variant={a === MAIN_ACTION[o.status] ? 'default' : 'outline'} disabled={act.isPending || pieces.busy}
                            onClick={() => press(a)}>{t(`mes.action.${a}`)}</Button>
                    ))}
                    <MoreActions actions={[plan && o.status !== 'closed' && o.status !== 'cancelled' && {
                        id: 'edit', label: t('prod.order.edit_action'), icon: Pencil, onSelect: () => setEditing(true),
                    }, plan && cancellable(o.status) && {
                        id: 'cancel', label: t('prod.order.cancel'), icon: XCircle, separatorBefore: true,
                        onSelect: () => setAsk({ title: t('prod.order.cancel_title', { code: o.code }), description: t('prod.order.cancel_hint'), confirm: t('prod.order.cancel'),
                            required: true, destructive: true, onConfirm: (reason) => act.mutate({ a: 'cancel', reason }) }),
                    }, plan && (o.status === 'planned' || o.status === 'released') && {
                        id: 'delete', label: t('vx.orders.delete'), icon: Trash2, destructive: true, onSelect: async () => {
                            if (await confirmAction({ title: t('mes.orders.delete_confirm', { code: o.code }), destructive: true })) del.mutate();
                        },
                    }]} />
                </>}
            />
            <OrderFormDialog open={editing} order={o} onClose={() => setEditing(false)} />
            <ReasonDialog ask={ask} onClose={() => setAsk(null)} />
            {/* The pieces first, then how well the machine made them. */}
            <section className="rounded-lg border bg-card lg:grid lg:grid-cols-2 lg:divide-x max-lg:divide-y">
                <div className="flex flex-col gap-4 p-4">
                    <div>
                        <h2 className="text-sm text-muted-foreground">{t('mes.orders.good')}</h2>
                        <p className="flex flex-wrap items-baseline gap-x-2"><span className="text-3xl font-semibold">{fmtNum(o.good_qty)}</span>
                            <span className="text-base text-muted-foreground">{t('vx.panel.of', { total: fmtNum(o.quantity) })} {o.uom}</span></p>
                    </div>
                    <div className="flex items-center gap-3">
                        <Progress value={o.progress} label={t('mes.orders.progress')} className="h-3" />
                        <span className="shrink-0 text-base font-semibold">{pct(o.progress)}<span className="text-sm font-medium text-muted-foreground"> %</span></span>
                    </div>
                    <dl className="flex flex-wrap gap-x-10 gap-y-2 text-sm">
                        <div className="flex gap-2"><dt className="text-muted-foreground">{t('mes.orders.scrap')}</dt>
                            <dd className="font-medium">{fmtNum(o.scrap_qty)} {o.uom}{made > 0 && <span className="font-normal text-muted-foreground"> ({pct((o.scrap_qty / made) * 100)} %)</span>}</dd></div>
                        {!!o.rework_qty && <div className="flex gap-2"><dt className="text-muted-foreground">{t('prod.pieces.rework')}</dt><dd className="font-medium">{fmtNum(o.rework_qty)} {o.uom}</dd></div>}
                        <div className="flex gap-2"><dt className="text-muted-foreground">{t('mes.orders.run_time')}</dt><dd className="font-medium">{formatDuration(data.active_seconds)}</dd></div>
                    </dl>
                    {byHand && (
                        <form className="mt-auto border-t pt-4" onSubmit={(e) => { e.preventDefault(); if (good || scrap || rework) pieces.enter(Number(good) || 0, Number(scrap) || 0, '', undefined, { rework: Number(rework) || undefined, defect_id: Number(scrap) ? Number(defect) || undefined : undefined }); }}>
                            <div className="flex flex-wrap items-end gap-3">
                                <Field label={t('mes.orders.add_good')}><Input className="w-28" type="number" value={good} onChange={(e) => setGood(e.target.value)} /></Field>
                                <Field label={t('mes.orders.add_scrap')}><Input className="w-28" type="number" value={scrap} onChange={(e) => setScrap(e.target.value)} /></Field>
                                {reasons.length > 0 && Number(scrap) !== 0 && scrap !== '' && <Field label={t('prod.pieces.why_scrap')}><NativeSelect className="w-44" value={defect} onChange={(e) => setDefect(e.target.value)}>
                                    <option value="">{t('prod.report.no_reason')}</option>{reasons.map((r) => <option key={r.id} value={r.id}>{r.name}</option>)}</NativeSelect></Field>}
                                <Field label={t('prod.pieces.rework')}><Input className="w-28" type="number" value={rework} onChange={(e) => setRework(e.target.value)} /></Field>
                                <Button type="submit" variant="outline" className="max-sm:h-11" disabled={pieces.busy || (!good && !scrap && !rework)}>{t('mes.orders.record')}</Button>
                            </div>
                            <div className="mt-3 empty:hidden"><Unanswered entry={pieces.waiting} /></div>
                        </form>
                    )}
                </div>
                <div className="p-4">
                    <h2 className="flex items-center text-sm text-muted-foreground">OEE<InfoTip className="-my-1">{t('vx.oee_formula')}</InfoTip></h2>
                    <p className="text-3xl font-semibold">{pct(oee.oee)}{oee.oee != null && <span className="ml-1 text-base font-medium text-muted-foreground">%</span>}</p>
                    <dl className="mt-3 divide-y">
                        {([['availability', oee.availability], ['performance', oee.performance], ['quality', oee.quality]] as const).map(([k, v]) => (
                            <div key={k} className="grid grid-cols-[9rem_minmax(0,1fr)_4.5rem] items-center gap-3 py-2 text-sm">
                                <dt className="flex items-center text-muted-foreground">{t(`mes.${k}`)}<InfoTip className="-my-1">{t(`vx.${k}_formula`)}</InfoTip></dt>
                                <dd aria-hidden><Progress value={v ?? 0} /></dd>
                                <dd className="text-right font-medium">{pct(v)}{v != null && <span className="font-normal text-muted-foreground"> %</span>}</dd>
                            </div>
                        ))}
                    </dl>
                </div>
            </section>
            <OrderOperations order={o} />
            <div className="grid gap-6 lg:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
                <div className="min-w-0 space-y-6">
                    <section className="space-y-3">
                        <h2 className="text-base font-semibold">{t('mes.downtime.title')}</h2>
                        {data.downtime.length === 0 ? <p className="text-sm text-muted-foreground">{t('mes.downtime.none')}</p> : (
                            <div className="overflow-hidden rounded-lg border bg-card">
                                <Table>
                                    <TableHeader><TableRow><TableHead>{t('mes.downtime.start')}</TableHead><TableHead>{t('mes.downtime.reason')}</TableHead><TableHead className="text-right">{t('mes.downtime.duration')}</TableHead></TableRow></TableHeader>
                                    <TableBody>
                                        {data.downtime.map((d) => (
                                            <TableRow key={d.id}>
                                                <TableCell className="whitespace-nowrap">{fmtWhen(d.start_at)}</TableCell>
                                                <TableCell>{d.reason_name || <ToneBadge tone="warning">{t('mes.downtime.to_justify')}</ToneBadge>}</TableCell>
                                                <TableCell className="whitespace-nowrap text-right">{formatDuration(d.seconds)}</TableCell>
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            </div>
                        )}
                    </section>
                    {data.process_values.length > 0 && (
                        <section className="space-y-3">
                            <h2 className="text-base font-semibold">{t('mes.orders.process_values')}</h2>
                            <div className="overflow-hidden rounded-lg border bg-card"><ProcessValues rows={data.process_values} /></div>
                        </section>
                    )}
                    {data.lots && data.lots.length > 0 && (
                        <section className="space-y-3">
                            <h2 className="text-base font-semibold">{t('mes.trace.lots')}</h2>
                            <div className="overflow-hidden rounded-lg border bg-card">
                                <Table>
                                    <TableHeader><TableRow><TableHead>{t('mes.trace.lot')}</TableHead><TableHead>{t('mes.orders.item')}</TableHead><TableHead>{t('vx.trace.movement')}</TableHead><TableHead className="text-right">{t('mes.orders.quantity')}</TableHead></TableRow></TableHeader>
                                    <TableBody>
                                        {data.lots.map((l) => (
                                            <TableRow key={l.id}>
                                                <TableCell className="font-medium">{l.lot_code}</TableCell>
                                                <TableCell>{l.item || <None />}</TableCell>
                                                <TableCell><span className="inline-block first-letter:uppercase">{t(`mes.trace.${l.kind}`)}</span></TableCell>
                                                <TableCell className="whitespace-nowrap text-right"><span>{fmtNum(l.quantity, 2)}{l.uom && <span className="text-muted-foreground"> {l.uom}</span>}</span></TableCell>
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            </div>
                        </section>
                    )}
                </div>
                <div className="min-w-0 space-y-6">
                    <section className="space-y-3">
                        <h2 className="text-base font-semibold">{t('vx.orders.data')}</h2>
                        <DetailList className="rounded-lg border bg-card px-4 py-1">
                            <DetailItem label={t('mes.machine')}>{o.asset_name || <None />}</DetailItem>
                            <DetailItem label={t('mes.orders.planned_start')}>{o.planned_start ? fmtWhen(o.planned_start) : <None />}</DetailItem>
                            <DetailItem label={t('mes.orders.started')}>{o.started_at ? fmtWhen(o.started_at) : <None />}</DetailItem>
                            <DetailItem label={t('mes.orders.completed_at')}>{o.completed_at ? fmtWhen(o.completed_at) : <None />}</DetailItem>
                            <DetailItem label={t('mes.orders.source')}><span className="inline-block first-letter:uppercase">{sourceLabel(t, o.source)}</span></DetailItem>
                        </DetailList>
                    </section>
                    <CustomFieldsCard key={`${o.id}-${o.status}`} entity="production_order" id={o.id} onSaved={refresh} />
                    <section className="space-y-3">
                        <h2 className="text-base font-semibold">{t('mes.orders.timeline')}</h2>
                        <ol className="max-h-96 divide-y overflow-y-auto rounded-lg border bg-card">
                            {data.events.map((e) => (
                                <li key={e.id} className="px-4 py-2.5 text-sm">
                                    <div className="flex items-baseline justify-between gap-3">
                                        <span className="font-medium">{eventText(t, e)}</span>
                                        <time dateTime={e.at} className="shrink-0 text-xs text-muted-foreground">{fmtWhen(e.at)}</time>
                                    </div>
                                    {(e.by || (e.reason && e.kind !== 'note')) && <div className="text-xs text-muted-foreground">{[e.by, e.kind !== 'note' && e.reason?.replace(/^operation /, `${t('mesRouting.operation')} `)].filter(Boolean).join(', ')}</div>}
                                </li>
                            ))}
                        </ol>
                    </section>
                </div>
            </div>
        </div>
    );
}

export default ProductionOrdersPage;
