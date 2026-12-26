import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Link, useSearchParams } from 'react-router-dom';
import { Boxes, GitBranch, Plus } from '@/components/icons';

import { mesApi, type Lot } from '@/api/mes';
import { showApiError } from '@/lib/api-error-handler';
import { rereadLots } from '@/lib/lots';
import { cn } from '@/lib/utils';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { SearchInput, Segmented } from '@/components/ui/filters';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field, FieldGroup } from '@/components/mes/common';
import { Genealogy } from '@/components/mes/Genealogy';
import { ProcessValues } from '@/components/mes/ProcessValues';
import { NativeSelect } from '@/components/ui/native-select';
import { EditLotDialog } from '@/components/mes/EditLotDialog';
import { RecordMovementDialog } from '@/components/mes/RecordMovementDialog';
import { fmtDay, fmtNum, fmtWhen } from '@/lib/mesFormat';
import { PageHeader } from '@/components/ui/page-header';
import { EmptyState } from '@/components/ui/empty-state';
import { PageSkeleton, QueryState } from '@/components/ui/page-state';
import { CustomFieldsForm } from '@/components/custom-fields/CustomFieldsForm';
import { CustomFieldValue } from '@/components/custom-fields/CustomFieldValue';
import { CustomFieldsCard } from '@/components/custom-fields/CustomFieldsCard';
import { ActiveCustomFilters, CustomFilterMenu } from '@/components/custom-fields/CustomListTools';
import { CustomCsvButtons } from '@/components/custom-fields/CustomCsvButtons';
import { useCustomForm } from '@/components/custom-fields/useCustomForm';
import { useCustomList } from '@/components/custom-fields/useCustomList';
import { useAuthStore } from '@/stores/useAuthStore';
import { useCursorList } from '@/hooks/useCursorList';
import { fieldLabel } from '@/lib/customFields';
import LotQualityBar from '@/components/quality/LotQualityBar';
import Gs1LabelDialog from '@/components/gs1/Gs1LabelDialog';
import Gs1ScanBox from '@/components/gs1/Gs1ScanBox';

const None = () => <span className="text-muted-foreground">–</span>;

const TraceabilityPage = () => {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [text, setText] = useState('');
    // The lot opened is in the address: other pages link to it, back and reload find it again.
    const [params, setParams] = useSearchParams();
    const openId = Number(params.get('lot')) || 0;
    const [picked, setPicked] = useState<Lot | null>(null);
    const [direction, setDirection] = useState<'forward' | 'backward'>('forward');
    const [labelOf, setLabelOf] = useState<Lot | null>(null);
    const [editing, setEditing] = useState(false);
    const { isAdmin } = useAuthStore();
    // The lots' own fields: filters on the list, the card of the lot, the new lot's form.
    const custom = useCustomList('lot');
    const cf = useCustomForm('lot', { state: 'available' });
    // The lots a page at a time from the server (a plant has hundreds of thousands).
    const lotList = useCursorList(['mes-lots', text, custom.query], (cursor) => mesApi.lotsPage({ q: text }, custom.query, cursor));
    const { rows: lots, isLoading, error, refetch } = lotList;
    const { data: trace } = useQuery({
        queryKey: ['mes-trace', openId, direction],
        queryFn: () => mesApi.trace(openId, direction),
        enabled: openId > 0,
    });
    // The lot as it is: the list may not have it (scanned, or found with
    // another search), and somebody else may have moved it.
    const read = useQuery({ queryKey: ['mes-lot', openId], queryFn: () => mesApi.lot(openId), enabled: openId > 0 });
    const lot = openId > 0 ? read.data?.lot ?? lots.find((l) => l.id === openId) ?? (picked?.id === openId ? picked : undefined) : undefined;
    const show = (id: number | null) => setParams((prev) => {
        const next = new URLSearchParams(prev);
        if (id) next.set('lot', String(id)); else next.delete('lot');
        return next;
    }, { replace: !id || openId > 0 });
    // Opened again (a label scanned twice), it is read again.
    const open = (l: Lot) => {
        setPicked(l);
        show(l.id);
        for (const key of ['mes-lot', 'mes-trace']) void qc.invalidateQueries({ queryKey: [key, l.id] });
    };
    const [newLot, setNewLot] = useState<Partial<Lot> | null>(null);
    const [recording, setRecording] = useState(false);
    const saveLot = useMutation({
        mutationFn: () => mesApi.saveLot({ ...(newLot ?? {}), custom: cf.payload() }),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['mes-lots'] }); setNewLot(null); },
        onError: (e) => { if (!cf.serverErrors(e)) showApiError(e, t('mes.trace.lot_failed')); },
    });
    const values = (trace?.nodes ?? []).flatMap((n) => (n.process_values ?? []).filter((p) => p.samples > 0).map((p) => ({ ...p, order: n.order?.code })));
    const shownFields = custom.defs.slice(0, 3);
    return (
        <div className="space-y-6">
            <PageHeader
                title={t('mes.trace.title')}
                description={t('mes.trace.subtitle')}
                secondaryActions={<Button variant="outline" onClick={() => setRecording(true)}>{t('mes.trace.record')}</Button>}
                actions={<Button onClick={() => { cf.reset(); setNewLot({ kind: 'raw', status: 'available' }); }}><Plus size={16} /> {t('mes.trace.new_lot')}</Button>}
            />
            <div className="grid gap-6 lg:grid-cols-[20rem_minmax(0,1fr)] lg:items-start">
                {/* On a phone the lot opened takes the place of the list. */}
                <div className={cn('min-w-0 space-y-3', openId > 0 && 'max-lg:hidden')}>
                    <Gs1ScanBox onLot={open} />
                    <SearchInput className="sm:w-full sm:max-w-none" placeholder={t('mes.trace.search')} value={text} onValueChange={setText} />
                    {custom.defs.length > 0 && (
                        <div className="flex flex-wrap gap-2">
                            <CustomFilterMenu list={custom} />
                            <CustomCsvButtons entity="lot" query={custom.query} canImport={isAdmin()} onImported={() => void refetch()} />
                        </div>
                    )}
                    <ActiveCustomFilters list={custom} />
                    <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('vx.trace.load_failed')}>
                        <div className="max-h-[70vh] divide-y overflow-y-auto rounded-lg border bg-card">
                            {lots.length === 0 && <EmptyState icon={Boxes} title={text ? t('vx.trace.no_match') : t('vx.trace.empty')} description={text ? undefined : t('vx.trace.empty_hint')} />}
                            {lots.map((l) => (
                                <button key={l.id} type="button" onClick={() => open(l)} aria-pressed={openId === l.id}
                                    className={cn('block min-h-14 w-full px-4 py-2.5 text-left text-sm focus-visible:-outline-offset-2', openId === l.id ? 'bg-accent shadow-[inset_3px_0_0_hsl(var(--primary))]' : 'hover:bg-accent')}>
                                    <span className="flex items-baseline justify-between gap-3">
                                        <span className="truncate font-medium">{l.code}</span>
                                        <span className="shrink-0 text-xs text-muted-foreground">{t(`mes.trace.kind.${l.kind}`)}</span>
                                    </span>
                                    <span className="flex items-baseline justify-between gap-3">
                                        <span className="truncate">{l.item || <span className="text-muted-foreground">–</span>}</span>
                                        <span className="shrink-0 text-muted-foreground">{fmtNum(l.quantity, 2)} {l.uom}</span>
                                    </span>
                                    {l.supplier && <span className="block truncate text-xs text-muted-foreground">{l.supplier}</span>}
                                    {shownFields.some((d) => l.custom?.[d.key] != null) && (
                                        <span className="mt-1 flex flex-wrap gap-x-3 gap-y-1 text-xs">
                                            {shownFields.filter((d) => l.custom?.[d.key] != null).map((d) => (
                                                <span key={d.key} className="inline-flex items-center gap-1"><span className="text-muted-foreground">{fieldLabel(d, custom.lang)}:</span>
                                                    <CustomFieldValue def={d} value={l.custom?.[d.key]} lang={custom.lang} /></span>
                                            ))}
                                        </span>
                                    )}
                                </button>
                            ))}
                            {lotList.hasMore && (
                                <div className="p-2">
                                    <Button variant="ghost" size="sm" className="w-full" disabled={lotList.loadingMore} onClick={lotList.loadMore}>
                                        {lotList.loadingMore ? t('shell.table.loading_more') : t('shell.table.load_more')}
                                    </Button>
                                </div>
                            )}
                        </div>
                    </QueryState>
                </div>
                <div className="min-w-0 space-y-6">
                    {!lot && openId > 0 ? (
                        <>
                            <Button variant="outline" size="sm" className="lg:hidden" onClick={() => show(null)}>{t('vx.trace.back_to_list')}</Button>
                            <QueryState isLoading={read.isLoading} error={read.error} onRetry={() => void read.refetch()} errorTitle={t('vx.trace.lot_load_failed')}>{null}</QueryState>
                        </>
                    ) : !lot ? <EmptyState icon={GitBranch} title={t('mes.trace.pick_lot')} description={t('vx.trace.pick_hint')} className="rounded-lg border bg-card max-lg:hidden" /> : (
                        <>
                            <section className="space-y-4">
                                <Button variant="outline" size="sm" className="lg:hidden" onClick={() => show(null)}>{t('vx.trace.back_to_list')}</Button>
                                <div className="flex flex-wrap items-center justify-between gap-3">
                                    <h2 className="text-xl font-semibold">{lot.code}</h2>
                                    <div className="flex flex-wrap gap-2">
                                        <Button size="sm" variant="outline" onClick={() => setEditing(true)}>{t('common.edit')}</Button>
                                        <Button size="sm" variant="outline" onClick={() => setLabelOf(lot)}>{t('gs1.label')}</Button>
                                    </div>
                                </div>
                                <div className="rounded-lg border bg-card">
                                    <DetailList columns={2} className="px-4 py-1">
                                        <DetailItem label={t('mes.orders.item')}>{lot.item || <None />}</DetailItem>
                                        <DetailItem label={t('mes.trace.kind_label')}>{t(`mes.trace.kind.${lot.kind}`)}</DetailItem>
                                        <DetailItem label={t('mes.orders.quantity')}>{lot.quantity > 0 ? `${fmtNum(lot.quantity, 2)} ${lot.uom}` : <None />}</DetailItem>
                                        <DetailItem label={t('mes.trace.supplier')}>{lot.supplier || <None />}</DetailItem>
                                        <DetailItem label={t('gs1.production_date')}>{lot.production_date ? fmtDay(lot.production_date) : <None />}</DetailItem>
                                        <DetailItem label={t('gs1.expiry_date')}>{lot.expiry_date ? fmtDay(lot.expiry_date) : <None />}</DetailItem>
                                        {lot.notes && <DetailItem label={t('mes.trace.notes')}>{lot.notes}</DetailItem>}
                                    </DetailList>
                                    <div className="border-t px-4 py-3 empty:hidden [&>*]:border-0 [&>*]:bg-transparent [&>*]:p-0"><LotQualityBar lot={lot} /></div>
                                </div>
                                <CustomFieldsCard key={lot.id} entity="lot" id={lot.id} onSaved={() => rereadLots(qc)} />
                            </section>
                            <section className="space-y-3" aria-labelledby="lot-genealogy">
                                <div className="flex flex-wrap items-center justify-between gap-3">
                                    <h2 id="lot-genealogy" className="text-base font-semibold">{t('vx.trace.genealogy')}</h2>
                                    <Segmented label={t('vx.trace.direction')} value={direction} onValueChange={setDirection}
                                        options={[{ value: 'backward', label: t('mes.trace.backward') }, { value: 'forward', label: t('mes.trace.forward') }]} />
                                </div>
                                {trace?.truncated && <Alert variant="warning" role="status"><AlertDescription>{t('vx.trace.truncated')}</AlertDescription></Alert>}
                                {!trace ? <PageSkeleton rows={3} />
                                    : trace.links.length === 0 ? <p className="rounded-lg border bg-card px-4 py-6 text-sm text-muted-foreground">{t('vx.trace.no_links')}</p>
                                        : <Genealogy nodes={trace.nodes} links={trace.links} direction={direction} start={lot.id} onLot={open} />}
                            </section>
                            {values.length > 0 && (
                                <section className="space-y-3">
                                    <h2 className="text-base font-semibold">{t('mes.orders.process_values')}</h2>
                                    <div className="overflow-hidden rounded-lg border bg-card"><ProcessValues rows={values} /></div>
                                </section>
                            )}
                            {trace && trace.links.length > 0 && (
                                <section className="space-y-3">
                                    <h2 className="text-base font-semibold">{t('vx.trace.movements')}</h2>
                                    <div className="overflow-hidden rounded-lg border bg-card">
                                        <Table>
                                            <TableHeader><TableRow><TableHead>{t('mes.trace.when')}</TableHead><TableHead>{t('mes.trace.lot')}</TableHead><TableHead>{t('vx.trace.movement')}</TableHead><TableHead>{t('mes.trace.order')}</TableHead><TableHead className="text-right">{t('mes.orders.quantity')}</TableHead></TableRow></TableHeader>
                                            <TableBody>
                                                {trace.links.map((l) => (
                                                    <TableRow key={l.id}>
                                                        <TableCell className="whitespace-nowrap">{fmtWhen(l.at)}</TableCell>
                                                        <TableCell className="font-medium">{l.lot_code}</TableCell>
                                                        <TableCell><span className="inline-block first-letter:uppercase">{t(`mes.trace.${l.kind}`)}</span>{l.override && <div className="text-xs text-status-warning">{t('mes.trace.by_override', { reason: l.override })}</div>}</TableCell>
                                                        <TableCell><Link to={`/production-orders/${l.order_id}`} className="text-primary hover:underline">{l.order_code}</Link></TableCell>
                                                        <TableCell className="whitespace-nowrap text-right">{fmtNum(l.quantity, 2)} {l.uom}</TableCell>
                                                    </TableRow>
                                                ))}
                                            </TableBody>
                                        </Table>
                                    </div>
                                </section>
                            )}
                        </>
                    )}
                </div>
            </div>
            <Dialog open={!!newLot} onOpenChange={(o) => !o && setNewLot(null)}>
                <DialogContent className="max-w-2xl">
                    <DialogHeader><DialogTitle>{t('mes.trace.new_lot')}</DialogTitle></DialogHeader>
                    {newLot && (
                        <div className="space-y-5">
                            <FieldGroup title={t('vx.trace.group_what')}>
                                <Field label={t('mes.trace.code')}><Input value={newLot.code ?? ''} onChange={(e) => setNewLot({ ...newLot, code: e.target.value })} /></Field>
                                <Field label={t('mes.orders.item')}><Input value={newLot.item ?? ''} onChange={(e) => setNewLot({ ...newLot, item: e.target.value })} /></Field>
                                <Field label={t('mes.trace.kind_label')}>
                                    <NativeSelect value={newLot.kind} onChange={(e) => setNewLot({ ...newLot, kind: e.target.value as Lot['kind'] })}>
                                        {(['raw', 'intermediate', 'finished'] as const).map((k) => <option key={k} value={k}>{t(`mes.trace.kind.${k}`)}</option>)}
                                    </NativeSelect>
                                </Field>
                                <Field label={t('mes.trace.supplier')}><Input value={newLot.supplier ?? ''} onChange={(e) => setNewLot({ ...newLot, supplier: e.target.value })} /></Field>
                            </FieldGroup>
                            <FieldGroup title={t('vx.trace.group_amount')}>
                                <Field label={t('mes.orders.quantity')}><Input type="number" value={newLot.quantity ?? ''} onChange={(e) => setNewLot({ ...newLot, quantity: Number(e.target.value) })} /></Field>
                                <Field label={t('mes.orders.uom')}><Input className="w-24" value={newLot.uom ?? ''} onChange={(e) => setNewLot({ ...newLot, uom: e.target.value })} /></Field>
                                <Field label={t('gs1.production_date')}><Input type="date" value={newLot.production_date ?? ''} onChange={(e) => setNewLot({ ...newLot, production_date: e.target.value })} /></Field>
                                <Field label={t('gs1.expiry_date')}><Input type="date" value={newLot.expiry_date ?? ''} onChange={(e) => setNewLot({ ...newLot, expiry_date: e.target.value })} /></Field>
                            </FieldGroup>
                            {cf.has && <div className="border-t pt-4"><CustomFieldsForm {...cf.formProps} idPrefix="lot-cf" /></div>}
                        </div>
                    )}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setNewLot(null)}>{t('common.cancel')}</Button>
                        <Button disabled={!newLot?.code || saveLot.isPending} onClick={() => { if (cf.validate()) saveLot.mutate(); }}>{t('vx.trace.create')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
            {labelOf && <Gs1LabelDialog key={labelOf.id} target={{ kind: 'lot', lot: labelOf }} onClose={() => setLabelOf(null)} />}
            {editing && lot && <EditLotDialog key={lot.id} lot={lot} onClose={() => setEditing(false)} />}
            {recording && <RecordMovementDialog onClose={() => setRecording(false)} />}
        </div>
    );
};

export default TraceabilityPage;
