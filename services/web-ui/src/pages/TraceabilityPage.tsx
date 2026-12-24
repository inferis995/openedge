import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { Boxes, GitBranch, Plus, Search, ArrowRight, ArrowLeft, QrCode } from '@/components/icons';

import { mesApi, type Lot } from '@/api/mes';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { traceLevels } from '@/lib/mes';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Badge } from '@/components/ui/badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field, StatusBadge } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';
import { fmtNum, fmtTime } from '@/lib/mesFormat';
import { PageHeader } from '@/components/ui/page-header';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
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

const TraceabilityPage = () => {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [text, setText] = useState('');
    const [selected, setSelected] = useState<Lot | null>(null);
    const [direction, setDirection] = useState<'forward' | 'backward'>('forward');
    const [labelOf, setLabelOf] = useState<Lot | null>(null);
    const { isAdmin } = useAuthStore();
    // The lots' own fields: filters on the list, the card of the lot, the new lot's form.
    const custom = useCustomList('lot');
    const cf = useCustomForm('lot', { state: 'available' });
    // The lots a page at a time from the server (a plant has hundreds of thousands).
    const lotList = useCursorList(['mes-lots', text, custom.query], (cursor) => mesApi.lotsPage({ q: text }, custom.query, cursor));
    const { rows: lots, isLoading, error, refetch } = lotList;
    const { data: trace } = useQuery({
        queryKey: ['mes-trace', selected?.id, direction],
        queryFn: () => mesApi.trace(selected?.id ?? 0, direction),
        enabled: !!selected,
    });
    const levels = useMemo(() => traceLevels(trace?.nodes ?? []), [trace]);
    const [newLot, setNewLot] = useState<Partial<Lot> | null>(null);
    const [link, setLink] = useState<{ kind: 'consumed' | 'produced'; order_id: number | ''; lot_code: string; quantity: string } | null>(null);
    // What material is recorded against: the orders on the floor or just done.
    const { data: orders = [] } = useQuery({ queryKey: ['mes-orders-active'], queryFn: () => mesApi.orders({ status: 'released,running,paused,completed' }), enabled: !!link });
    const saveLot = useMutation({
        mutationFn: () => mesApi.saveLot({ ...(newLot ?? {}), custom: cf.payload() }),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['mes-lots'] }); setNewLot(null); },
        onError: (e) => { if (!cf.serverErrors(e)) showApiError(e, t('mes.trace.lot_failed')); },
    });
    const addLink = useMutation({
        mutationFn: () => {
            if (!link) throw new Error('no link');
            return mesApi.addLink({ kind: link.kind, order_id: Number(link.order_id), lot_code: link.lot_code, quantity: Number(link.quantity) || 0 });
        },
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['mes-lots'] });
            qc.invalidateQueries({ queryKey: ['mes-trace'] });
            showApiSuccess(t('mes.trace.linked'));
            setLink(null);
        },
        onError: (e) => showApiError(e, t('mes.trace.link_failed')),
    });
    return (
        <div className="space-y-6">
            <PageHeader
                title={t('mes.trace.title')}
                icon={GitBranch}
                description={t('mes.trace.subtitle')}
                actions={<>
                <div className="flex gap-2">
                    <Button variant="outline" className="gap-2" onClick={() => setLink({ kind: 'consumed', order_id: '', lot_code: '', quantity: '' })}>{t('mes.trace.record')}</Button>
                    <Button className="gap-2" onClick={() => { cf.reset(); setNewLot({ kind: 'raw', status: 'available' }); }}><Plus size={16} /> {t('mes.trace.new_lot')}</Button>
                </div>
                </>}
            />
            <div className="grid gap-6 lg:grid-cols-[340px_1fr]">
                <div className="space-y-2">
                    <Gs1ScanBox onLot={setSelected} />
                    <div className="relative">
                        <Search className="absolute left-3 top-3 size-4 text-muted-foreground" />
                        <Input className="pl-9" placeholder={t('mes.trace.search')} value={text} onChange={(e) => setText(e.target.value)} />
                    </div>
                    {custom.defs.length > 0 && (
                        <div className="flex flex-wrap gap-2">
                            <CustomFilterMenu list={custom} />
                            <CustomCsvButtons entity="lot" query={custom.query} canImport={isAdmin()} onImported={() => void refetch()} />
                        </div>
                    )}
                    <ActiveCustomFilters list={custom} />
                    <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('vx.trace.load_failed')}>
                    {lots.length === 0 && (
                        <EmptyState icon={Boxes} title={text ? t('vx.trace.no_match') : t('vx.trace.empty')} description={text ? undefined : t('vx.trace.empty_hint')} className="rounded-md border" />
                    )}
                    <div className="max-h-[60vh] space-y-1 overflow-y-auto">
                        {lots.map((l) => (
                            <button key={l.id} type="button" onClick={() => setSelected(l)}
                                aria-pressed={selected?.id === l.id} className={`min-h-11 w-full rounded-md border px-3 py-2 text-left text-sm ${selected?.id === l.id ? 'border-primary bg-primary/5' : 'hover:bg-muted/50'}`}>
                                <div className="flex justify-between"><span className="font-medium">{l.code}</span><Badge variant="outline">{t(`mes.trace.kind.${l.kind}`)}</Badge></div>
                                <div className="text-xs text-muted-foreground">{l.item} · {fmtNum(l.quantity, 2)} {l.uom} {l.supplier && `· ${l.supplier}`}</div>
                                {custom.defs.slice(0, 3).some((d) => l.custom?.[d.key] != null) && (
                                    <div className="mt-1 flex flex-wrap gap-x-3 gap-y-1 text-xs">
                                        {custom.defs.slice(0, 3).filter((d) => l.custom?.[d.key] != null).map((d) => (
                                            <span key={d.key} className="inline-flex items-center gap-1"><span className="text-muted-foreground">{fieldLabel(d, custom.lang)}:</span>
                                                <CustomFieldValue def={d} value={l.custom?.[d.key]} lang={custom.lang} /></span>
                                        ))}
                                    </div>
                                )}
                            </button>
                        ))}
                        {lotList.hasMore && (
                            <Button variant="outline" size="sm" className="w-full" disabled={lotList.loadingMore} onClick={lotList.loadMore}>
                                {lotList.loadingMore ? t('shell.table.loading_more') : t('shell.table.load_more')}
                            </Button>
                        )}
                    </div>
                    </QueryState>
                </div>
                <div className="space-y-4">
                    {!selected ? <EmptyState icon={GitBranch} title={t('mes.trace.pick_lot')} description={t('vx.trace.pick_hint')} className="rounded-md border border-dashed" /> : (
                        <>
                            <div className="flex flex-wrap items-center gap-2">
                                <h2 className="text-lg font-semibold">{selected.code}</h2>
                                <Button size="sm" variant={direction === 'forward' ? 'default' : 'outline'} className="gap-1" onClick={() => setDirection('forward')}><ArrowRight size={16} /> {t('mes.trace.forward')}</Button>
                                <Button size="sm" variant={direction === 'backward' ? 'default' : 'outline'} className="gap-1" onClick={() => setDirection('backward')}><ArrowLeft size={16} /> {t('mes.trace.backward')}</Button>
                                <Button size="sm" variant="outline" className="ml-auto gap-1" onClick={() => setLabelOf(lots.find((l) => l.id === selected.id) ?? selected)}><QrCode size={16} /> {t('gs1.label')}</Button>
                            </div>
                            {(() => {
                                const cur = lots.find((l) => l.id === selected.id) ?? selected;
                                return (cur.production_date || cur.expiry_date) ? (
                                    <p className="text-sm text-muted-foreground">
                                        {cur.production_date && <>{t('gs1.production_date')}: <span className="tabular-nums text-foreground">{cur.production_date}</span></>}
                                        {cur.production_date && cur.expiry_date && ' · '}
                                        {cur.expiry_date && <>{t('gs1.expiry_date')}: <span className="tabular-nums text-foreground">{cur.expiry_date}</span></>}
                                    </p>
                                ) : null;
                            })()}
                            <LotQualityBar lot={lots.find((l) => l.id === selected.id) ?? selected} />
                            <CustomFieldsCard key={selected.id} entity="lot" id={selected.id} onSaved={() => qc.invalidateQueries({ queryKey: ['mes-lots'] })} />
                            {trace?.truncated && (
                                <p role="status" className="rounded-md border border-status-warning/50 bg-status-warning/10 px-3 py-2 text-sm">{t('vx.trace.truncated')}</p>
                            )}
                            {trace && trace.links.length === 0 && <p className="text-sm text-muted-foreground">{t('vx.trace.no_links')}</p>}
                            <div className="flex gap-3 overflow-x-auto pb-2">
                                {levels.map((level, i) => (
                                    <div key={i} className="min-w-[220px] space-y-2">
                                        {level.map((n) => n.type === 'lot' && n.lot ? (
                                            <div key={`l${n.id}`} className="rounded-md border p-2 text-sm">
                                                <div className="font-medium">{n.lot.code}</div>
                                                <div className="text-xs text-muted-foreground">{t(`mes.trace.kind.${n.lot.kind}`)} · {n.lot.item}</div>
                                            </div>
                                        ) : n.order ? (
                                            <div key={`o${n.id}`} className="rounded-md border border-primary/40 bg-primary/5 p-2 text-sm">
                                                <div className="flex items-center justify-between gap-2">
                                                    <Link to={`/production-orders/${n.order.id}`} className="font-medium underline-offset-2 hover:underline">{n.order.code}</Link>
                                                    <StatusBadge status={n.order.status} />
                                                </div>
                                                <div className="text-xs text-muted-foreground">{n.order.asset_name} · {fmtTime(n.order.started_at)}</div>
                                                {(n.process_values ?? []).filter((p) => p.samples > 0).slice(0, 6).map((p) => (
                                                    <div key={p.tag_id} className="text-xs tabular-nums">{p.alias}: {fmtNum(p.min, 2)} / {fmtNum(p.avg, 2)} / {fmtNum(p.max, 2)} {p.unit}</div>
                                                ))}
                                            </div>
                                        ) : null)}
                                    </div>
                                ))}
                            </div>
                            {trace && trace.links.length > 0 && (
                                <div className="rounded-md border">
                                    <Table>
                                        <TableHeader><TableRow><TableHead>{t('mes.trace.lot')}</TableHead><TableHead>{t('vx.trace.movement')}</TableHead><TableHead>{t('mes.trace.order')}</TableHead><TableHead className="text-right">{t('mes.orders.quantity')}</TableHead><TableHead>{t('mes.trace.when')}</TableHead></TableRow></TableHeader>
                                        <TableBody>
                                            {trace.links.map((l) => (
                                                <TableRow key={l.id}>
                                                    <TableCell>{l.lot_code}</TableCell>
                                                    <TableCell>{t(`mes.trace.${l.kind}`)}</TableCell>
                                                    <TableCell>{l.order_code}</TableCell>
                                                    <TableCell className="text-right tabular-nums">{fmtNum(l.quantity, 2)} {l.uom}</TableCell>
                                                    <TableCell className="text-xs">{fmtTime(l.at)}</TableCell>
                                                </TableRow>
                                            ))}
                                        </TableBody>
                                    </Table>
                                </div>
                            )}
                        </>
                    )}
                </div>
            </div>
            <Dialog open={!!newLot} onOpenChange={(o) => !o && setNewLot(null)}>
                <DialogContent className="max-h-[92vh] max-w-2xl overflow-y-auto">
                    <DialogHeader><DialogTitle>{t('mes.trace.new_lot')}</DialogTitle></DialogHeader>
                    {newLot && (
                        <div className="grid gap-3 sm:grid-cols-2">
                            <Field label={t('mes.trace.code')}><Input value={newLot.code ?? ''} onChange={(e) => setNewLot({ ...newLot, code: e.target.value })} /></Field>
                            <Field label={t('mes.orders.item')}><Input value={newLot.item ?? ''} onChange={(e) => setNewLot({ ...newLot, item: e.target.value })} /></Field>
                            <Field label={t('mes.trace.kind_label')}>
                                <NativeSelect className="w-full" value={newLot.kind} onChange={(e) => setNewLot({ ...newLot, kind: e.target.value as Lot['kind'] })}>
                                    {(['raw', 'intermediate', 'finished'] as const).map((k) => <option key={k} value={k}>{t(`mes.trace.kind.${k}`)}</option>)}
                                </NativeSelect>
                            </Field>
                            <Field label={t('mes.trace.supplier')}><Input value={newLot.supplier ?? ''} onChange={(e) => setNewLot({ ...newLot, supplier: e.target.value })} /></Field>
                            <Field label={t('mes.orders.quantity')}><Input type="number" value={newLot.quantity ?? ''} onChange={(e) => setNewLot({ ...newLot, quantity: Number(e.target.value) })} /></Field>
                            <Field label={t('mes.orders.uom')}><Input value={newLot.uom ?? ''} onChange={(e) => setNewLot({ ...newLot, uom: e.target.value })} /></Field>
                            <Field label={t('gs1.production_date')}><Input type="date" value={newLot.production_date ?? ''} onChange={(e) => setNewLot({ ...newLot, production_date: e.target.value })} /></Field>
                            <Field label={t('gs1.expiry_date')}><Input type="date" value={newLot.expiry_date ?? ''} onChange={(e) => setNewLot({ ...newLot, expiry_date: e.target.value })} /></Field>
                        </div>
                    )}
                    {newLot && cf.has && <div className="border-t pt-4"><CustomFieldsForm {...cf.formProps} idPrefix="lot-cf" /></div>}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setNewLot(null)}>{t('common.cancel')}</Button>
                        <Button disabled={!newLot?.code || saveLot.isPending} onClick={() => { if (cf.validate()) saveLot.mutate(); }}>{t('common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
            {labelOf && <Gs1LabelDialog key={labelOf.id} target={{ kind: 'lot', lot: labelOf }} onClose={() => setLabelOf(null)} />}
            <Dialog open={!!link} onOpenChange={(o) => !o && setLink(null)}>
                <DialogContent>
                    <DialogHeader><DialogTitle>{t('mes.trace.record')}</DialogTitle></DialogHeader>
                    {link && (
                        <div className="grid gap-3">
                            <Field label={t('mes.trace.movement')}>
                                <NativeSelect className="w-full" value={link.kind} onChange={(e) => setLink({ ...link, kind: e.target.value as 'consumed' | 'produced' })}>
                                    <option value="consumed">{t('mes.trace.consumed')}</option>
                                    <option value="produced">{t('mes.trace.produced')}</option>
                                </NativeSelect>
                            </Field>
                            <Field label={t('mes.trace.order')}>
                                <NativeSelect className="w-full" value={link.order_id} onChange={(e) => setLink({ ...link, order_id: e.target.value ? Number(e.target.value) : '' })}>
                                    <option value="">—</option>
                                    {orders.map((o) => <option key={o.id} value={o.id}>{o.code} · {o.item} ({t(`mes.status.${o.status}`)})</option>)}
                                </NativeSelect>
                            </Field>
                            <Field label={t('mes.trace.lot_code_hint')}><Input value={link.lot_code} onChange={(e) => setLink({ ...link, lot_code: e.target.value })} /></Field>
                            <Field label={t('mes.orders.quantity')}><Input type="number" value={link.quantity} onChange={(e) => setLink({ ...link, quantity: e.target.value })} /></Field>
                        </div>
                    )}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setLink(null)}>{t('common.cancel')}</Button>
                        <Button disabled={!link?.order_id || !link?.lot_code || addLink.isPending} onClick={() => addLink.mutate()}>{t('common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default TraceabilityPage;
