import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Minus, Plus } from '@/components/icons';
import { toast } from 'sonner';
import { qualityApi, MANUAL_SOURCES, SEVERITIES, type NcSource, type NonConformity, type Severity } from '@/api/qualityNc';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { MachineSelect } from '@/components/mes/common';
import { CustomFieldsForm } from '@/components/custom-fields/CustomFieldsForm';
import { useCustomForm } from '@/components/custom-fields/useCustomForm';
import { showApiError } from '@/lib/api-error-handler';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { PersonSelect } from './common';
import { useQualityRole } from './hooks';
import { NativeSelect } from '@/components/ui/native-select';

/** Defaults a caller gives the form: the machine and order at the panel. */
export interface NcDefaults {
    asset_id?: number;
    order_id?: number;
    operation_id?: number;
    lot_code?: string;
    source?: NcSource;
    title?: string;
}

/**
 * Opening an NC: what is wrong, where (machine, order, lot), how many, the
 * defects of the catalog with their quantities, and the organization's own
 * fields. Big enough to be used at the machine; the photo is added from the
 * NC once it exists.
 */
export function NcForm({ defaults = {}, onClose, compact }: { defaults?: NcDefaults; onClose: (nc?: NonConformity) => void; compact?: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const role = useQualityRole();
    const [title, setTitle] = useState(defaults.title ?? '');
    const [description, setDescription] = useState('');
    const [source, setSource] = useState<NcSource>(defaults.source ?? 'operator');
    const [severity, setSeverity] = useState<Severity>('major');
    const [asset, setAsset] = useState<number | ''>(defaults.asset_id ?? '');
    const [lot, setLot] = useState(defaults.lot_code ?? '');
    const [qty, setQty] = useState('');
    const [unitCost, setUnitCost] = useState('');
    const [supplier, setSupplier] = useState('');
    const [customer, setCustomer] = useState('');
    const [owner, setOwner] = useState<number | ''>('');
    const [defects, setDefects] = useState<Record<number, number>>({});
    const catalog = useQuery({ queryKey: ['qnc-defects', selectedOrgId], queryFn: () => qualityApi.defects(), enabled: !!selectedOrgId });
    const cf = useCustomForm('nonconformity', { state: 'open' });
    const save = useMutation({
        mutationFn: () => qualityApi.create({
            title, description, source, severity, asset_id: asset || null, lot_code: lot.trim() || undefined,
            order_id: defaults.order_id ?? null, operation_id: defaults.operation_id ?? null,
            qty_affected: Number(qty) || defectTotal, unit_cost: Number(unitCost) || 0, supplier: supplier.trim() || undefined,
            customer: customer.trim() || undefined, owner_id: owner || null,
            defects: Object.entries(defects).filter(([, n]) => n > 0).map(([id, n]) => ({ defect_id: Number(id), qty: n })),
            custom: cf.payload(),
        }),
        onSuccess: (nc) => {
            qc.invalidateQueries({ queryKey: ['qnc-list'] });
            toast.success(t('qnc.created', { number: nc.number }));
            onClose(nc);
        },
        onError: (e) => { if (!cf.serverErrors(e)) showApiError(e, t('qnc.create_failed')); },
    });
    const bump = (id: number, d: number) => setDefects((m) => ({ ...m, [id]: Math.max(0, (m[id] ?? 0) + d) }));
    const defectTotal = Object.values(defects).reduce((s, n) => s + n, 0);
    const big = compact ? 'h-12 text-base' : '';
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-h-[92vh] max-w-2xl overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{t('qnc.new')}</DialogTitle>
                    <DialogDescription>{t('qnc.new_help')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-3 sm:grid-cols-2">
                    <div className="grid gap-1 sm:col-span-2">
                        <Label htmlFor="nc-title">{t('qnc.title_field')}</Label>
                        <Input id="nc-title" className={big} value={title} maxLength={200} onChange={(e) => setTitle(e.target.value)} placeholder={t('qnc.title_placeholder')} />
                    </div>
                    <div className="grid gap-1">
                        <Label htmlFor="nc-source">{t('qnc.source_field')}</Label>
                        <NativeSelect id="nc-source" value={source} onChange={(e) => setSource(e.target.value as NcSource)}>
                            {MANUAL_SOURCES.map((s) => <option key={s} value={s}>{t(`qnc.source.${s}`)}</option>)}
                        </NativeSelect>
                    </div>
                    <div className="grid gap-1">
                        <Label>{t('qnc.severity_field')}</Label>
                        <div className="grid grid-cols-3 gap-1" role="radiogroup" aria-label={t('qnc.severity_field')}>
                            {SEVERITIES.map((s) => (
                                <Button key={s} type="button" role="radio" aria-checked={severity === s} variant={severity === s ? 'default' : 'outline'}
                                    className={big} onClick={() => setSeverity(s)}>{t(`qnc.severity.${s}`)}</Button>
                            ))}
                        </div>
                    </div>
                    <div className="grid gap-1">
                        <Label htmlFor="nc-machine">{t('qnc.machine')}</Label>
                        <MachineSelect id="nc-machine" value={asset} onChange={setAsset} />
                    </div>
                    <div className="grid gap-1">
                        <Label htmlFor="nc-lot">{t('qnc.lot_code')}</Label>
                        <Input id="nc-lot" className={big} value={lot} onChange={(e) => setLot(e.target.value)} placeholder={t('qnc.lot_placeholder')} />
                    </div>
                    <div className="grid gap-1">
                        <Label htmlFor="nc-qty">{t('qnc.qty_affected')}</Label>
                        <Input id="nc-qty" className={big} inputMode="decimal" value={qty} onChange={(e) => setQty(e.target.value)} placeholder={defectTotal ? String(defectTotal) : '0'} />
                    </div>
                    <div className="grid gap-1">
                        <Label htmlFor="nc-unit">{t('qnc.unit_cost')}</Label>
                        <Input id="nc-unit" inputMode="decimal" value={unitCost} onChange={(e) => setUnitCost(e.target.value)} />
                    </div>
                    {(source === 'supplier' || source === 'customer') && (
                        <div className="grid gap-1 sm:col-span-2">
                            <Label htmlFor="nc-party">{t(source === 'supplier' ? 'qnc.supplier' : 'qnc.customer')}</Label>
                            <Input id="nc-party" value={source === 'supplier' ? supplier : customer}
                                onChange={(e) => (source === 'supplier' ? setSupplier(e.target.value) : setCustomer(e.target.value))} />
                        </div>
                    )}
                    {role.manager && (
                        <div className="grid gap-1 sm:col-span-2">
                            <Label htmlFor="nc-owner">{t('qnc.owner')}</Label>
                            <PersonSelect id="nc-owner" value={owner} onChange={setOwner} />
                        </div>
                    )}
                    <div className="grid gap-1 sm:col-span-2">
                        <Label htmlFor="nc-desc">{t('qnc.description')}</Label>
                        <Textarea id="nc-desc" rows={compact ? 2 : 3} value={description} onChange={(e) => setDescription(e.target.value)} />
                    </div>
                </div>
                <fieldset className="space-y-2">
                    <legend className="text-sm font-medium">{t('qnc.defects')}</legend>
                    {(catalog.data ?? []).length === 0 ? <p className="text-sm text-muted-foreground">{t('qnc.no_catalog')}</p> : (
                        <div className="grid gap-2 sm:grid-cols-2">
                            {(catalog.data ?? []).map((d) => (
                                <div key={d.id} className={`flex items-center justify-between gap-2 rounded-md border p-2 ${defects[d.id] ? 'border-primary bg-primary/5' : ''}`}>
                                    <span className="min-w-0 text-sm"><span className="font-mono text-xs">{d.code}</span> {d.name}</span>
                                    <span className="flex shrink-0 items-center gap-1">
                                        <Button type="button" size="icon" variant="outline" className="h-9 w-9" aria-label={t('qnc.less', { code: d.code })} onClick={() => bump(d.id, -1)}><Minus className="size-4" aria-hidden /></Button>
                                        <span className="w-8 text-center tabular-nums" aria-live="polite">{defects[d.id] ?? 0}</span>
                                        <Button type="button" size="icon" variant="outline" className="h-9 w-9" aria-label={t('qnc.more', { code: d.code })} onClick={() => bump(d.id, 1)}><Plus className="size-4" aria-hidden /></Button>
                                    </span>
                                </div>
                            ))}
                        </div>
                    )}
                </fieldset>
                {cf.has && <div className="border-t pt-4"><CustomFieldsForm {...cf.formProps} idPrefix="nc-cf" /></div>}
                <DialogFooter>
                    <Button variant="outline" onClick={() => onClose()}>{t('common.cancel')}</Button>
                    <Button className={big} disabled={!title.trim() || save.isPending} onClick={() => { if (cf.validate()) save.mutate(); }}>{t('qnc.open_nc')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
