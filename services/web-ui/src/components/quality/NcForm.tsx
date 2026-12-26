import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Minus, Plus } from '@/components/icons';
import { toast } from 'sonner';
import { qualityApi, MANUAL_SOURCES, SEVERITIES, type NcSource, type NonConformity, type Severity } from '@/api/qualityNc';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Textarea } from '@/components/ui/textarea';
import { MachineSelect } from '@/components/mes/common';
import { CustomFieldsForm } from '@/components/custom-fields/CustomFieldsForm';
import { useCustomForm } from '@/components/custom-fields/useCustomForm';
import { showApiError } from '@/lib/api-error-handler';
import { numberError, numberOrNull } from '@/lib/numbers';
import { cn } from '@/lib/utils';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { PersonSelect } from './common';
import { useQualityRole } from './hooks';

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
            qty_affected: numberOrNull(qty) || defectTotal, unit_cost: numberOrNull(unitCost) ?? 0, supplier: supplier.trim() || undefined,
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
    // At the machine, with gloves: everything pressed is 48px high.
    const big = compact ? 'h-12 text-base' : '';
    const step = compact ? 'size-12' : 'max-sm:size-11';
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-2xl">
                <DialogHeader>
                    <DialogTitle>{t('qnc.new')}</DialogTitle>
                    <DialogDescription>{t('qnc.new_help')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-4 sm:grid-cols-2">
                    <Field label={t('qnc.title_field')} htmlFor="nc-title" className="sm:col-span-2">
                        <Input id="nc-title" className={big} value={title} maxLength={200} onChange={(e) => setTitle(e.target.value)} placeholder={t('qnc.title_placeholder')} />
                    </Field>
                    <Field label={t('qnc.severity_field')}>
                        <Segmented label={t('qnc.severity_field')} value={severity} onValueChange={setSeverity} className={cn('w-full', compact && 'h-12 max-sm:h-12 [&>button]:text-base')}
                            options={SEVERITIES.map((s) => ({ value: s, label: t(`qnc.severity.${s}`) }))} />
                    </Field>
                    <Field label={t('qnc.source_field')} htmlFor="nc-source">
                        <NativeSelect id="nc-source" className={cn('w-full', big)} value={source} onChange={(e) => setSource(e.target.value as NcSource)}>
                            {MANUAL_SOURCES.map((s) => <option key={s} value={s}>{t(`qnc.source.${s}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    {(source === 'supplier' || source === 'customer') && (
                        <Field label={t(source === 'supplier' ? 'qnc.supplier' : 'qnc.customer')} htmlFor="nc-party" className="sm:col-span-2">
                            <Input id="nc-party" className={big} value={source === 'supplier' ? supplier : customer}
                                onChange={(e) => (source === 'supplier' ? setSupplier(e.target.value) : setCustomer(e.target.value))} />
                        </Field>
                    )}
                    <Field label={t('qnc.machine')} htmlFor="nc-machine">
                        <MachineSelect id="nc-machine" className={big} value={asset} onChange={setAsset} />
                    </Field>
                    <Field label={t('qnc.lot_code')} htmlFor="nc-lot" hint={t('qnc.lot_placeholder')} optional>
                        <Input id="nc-lot" className={big} value={lot} onChange={(e) => setLot(e.target.value)} />
                    </Field>
                    <Field label={t('qnc.qty_affected')} htmlFor="nc-qty" error={numberError(t, qty)} hint={defectTotal > 0 && !qty ? t('qnc.qty_from_defects') : undefined}>
                        <Input id="nc-qty" className={big} inputMode="decimal" value={qty} onChange={(e) => setQty(e.target.value)} placeholder={defectTotal ? String(defectTotal) : '0'} />
                    </Field>
                    <Field label={t('qnc.unit_cost')} htmlFor="nc-unit" optional error={numberError(t, unitCost)}>
                        <Input id="nc-unit" className={big} inputMode="decimal" value={unitCost} onChange={(e) => setUnitCost(e.target.value)} />
                    </Field>
                    <Field label={t('qnc.description')} htmlFor="nc-desc" optional className="sm:col-span-2">
                        <Textarea id="nc-desc" rows={compact ? 2 : 3} value={description} onChange={(e) => setDescription(e.target.value)} />
                    </Field>
                    {role.manager && (
                        <Field label={t('qnc.owner')} htmlFor="nc-owner"><PersonSelect id="nc-owner" value={owner} onChange={setOwner} /></Field>
                    )}
                </div>
                <fieldset className="border-t pt-4">
                    <legend className="float-left mb-1 w-full text-sm font-semibold">{t('qnc.defects')}</legend>
                    {(catalog.data ?? []).length === 0 ? <p className="clear-both text-sm text-muted-foreground">{t('qnc.no_catalog')}</p> : (
                        <ul className="clear-both grid gap-x-8 sm:grid-cols-2">
                            {(catalog.data ?? []).map((d) => {
                                const n = defects[d.id] ?? 0;
                                return (
                                    <li key={d.id} className="flex items-center justify-between gap-3 border-b py-2">
                                        <span className={cn('min-w-0 text-sm', n > 0 && 'font-semibold')}>{d.name}<span className="block font-mono text-xs font-normal text-muted-foreground">{d.code}</span></span>
                                        <span className="flex shrink-0 items-center gap-1">
                                            <IconButton variant="outline" icon={Minus} className={step} label={t('qnc.less', { code: d.code })} disabled={n === 0} onClick={() => bump(d.id, -1)} />
                                            <span className={cn('w-9 text-center text-base', n > 0 ? 'font-semibold' : 'text-muted-foreground')} aria-live="polite">{n}</span>
                                            <IconButton variant="outline" icon={Plus} className={step} label={t('qnc.more', { code: d.code })} onClick={() => bump(d.id, 1)} />
                                        </span>
                                    </li>
                                );
                            })}
                        </ul>
                    )}
                </fieldset>
                {cf.has && <div className="border-t pt-4"><CustomFieldsForm {...cf.formProps} idPrefix="nc-cf" /></div>}
                <DialogFooter>
                    <Button variant="outline" className={big} onClick={() => onClose()}>{t('common.cancel')}</Button>
                    <Button className={big} disabled={!title.trim() || !!numberError(t, qty) || !!numberError(t, unitCost) || save.isPending} onClick={() => { if (cf.validate()) save.mutate(); }}>{t('qnc.open_nc')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
