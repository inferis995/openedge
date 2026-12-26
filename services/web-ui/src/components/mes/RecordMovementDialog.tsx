// Records a lot consumed or produced by an order. What the server refuses
// to consume (held, expired, not enough) quality may allow, saying why; a
// code nobody received is made a lot only when asked.
import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { mesApi } from '@/api/mes';
import { formatApiError, showApiSuccess } from '@/lib/api-error-handler';
import { rereadLots } from '@/lib/lots';
import { useIsQuality } from '@/hooks/useIsQuality';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { NativeSelect } from '@/components/ui/native-select';
import { Field } from '@/components/mes/common';

const OVERRIDABLE = ['lot_not_available', 'lot_expired', 'lot_quantity'];
const EXPLAINED = [...OVERRIDABLE, 'lot_not_found'];

export function RecordMovementDialog({ onClose }: { onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const quality = useIsQuality();
    const [kind, setKind] = useState<'consumed' | 'produced'>('consumed');
    const [order, setOrder] = useState('');
    const [lot, setLot] = useState('');
    const [quantity, setQuantity] = useState('');
    const [create, setCreate] = useState(false);
    const [received, setReceived] = useState('');
    // The code was refused as nobody's: another one is asked about again.
    const [unknown, setUnknown] = useState(false);
    const [override, setOverride] = useState('');
    // What material is recorded against: the orders on the floor or just done.
    const { data: orders = [] } = useQuery({ queryKey: ['mes-orders-active'], queryFn: () => mesApi.orders({ status: 'released,running,paused,completed' }) });
    const add = useMutation({
        mutationFn: () => mesApi.addLink({
            kind, order_id: Number(order), lot_code: lot.trim(), quantity: Number(quantity) || 0,
            create_lot: kind === 'consumed' && create, lot_quantity: (kind === 'consumed' && create && Number(received)) || undefined,
            override: override.trim() || undefined,
        }),
        onSuccess: () => {
            rereadLots(qc);
            showApiSuccess(t('mes.trace.linked'));
            onClose();
        },
        onError: (e) => setUnknown(formatApiError(e).code === 'lot_not_found'),
    });
    const refused = add.error ? formatApiError(add.error) : null;
    const code = refused?.code ?? '';
    // Another lot, order or movement: what was refused no longer applies.
    const change = (f: () => void) => { f(); setOverride(''); add.reset(); };
    const changeLot = (value: string) => change(() => {
        setLot(value);
        if (unknown) { setCreate(false); setReceived(''); setUnknown(false); }
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader><DialogTitle>{t('mes.trace.record')}</DialogTitle></DialogHeader>
                <form id="movement" className="grid grid-cols-[minmax(0,1fr)] gap-4 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); add.mutate(); }}>
                    <Field label={t('mes.trace.movement')}>
                        <NativeSelect id="mv-kind" value={kind} onChange={(e) => change(() => setKind(e.target.value as 'consumed' | 'produced'))}>
                            <option value="consumed">{t('mes.trace.consumed')}</option>
                            <option value="produced">{t('mes.trace.produced')}</option>
                        </NativeSelect>
                    </Field>
                    <Field label={t('mes.trace.order')}>
                        <NativeSelect id="mv-order" value={order} onChange={(e) => change(() => setOrder(e.target.value))}>
                            <option value="">{t('vx.trace.pick_order')}</option>
                            {orders.map((o) => <option key={o.id} value={o.id}>{o.code}{o.item && `, ${o.item}`} ({t(`mes.status.${o.status}`)})</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={kind === 'produced' ? t('mes.trace.lot_code_hint') : t('mes.trace.code')}>
                        <Input id="mv-lot" value={lot} onChange={(e) => changeLot(e.target.value)} />
                    </Field>
                    {kind === 'consumed' && (
                        <div className="flex items-center gap-2 sm:col-span-2">
                            <Checkbox id="mv-new" checked={create} onCheckedChange={(v) => setCreate(v === true)} />
                            <Label htmlFor="mv-new" className="font-normal">{t('mes.trace.create_lot')}</Label>
                        </div>
                    )}
                    {kind === 'consumed' && create && (
                        <Field label={t('mes.trace.lot_received')}>
                            <Input id="mv-received" type="number" min={0} step="any" value={received} onChange={(e) => change(() => setReceived(e.target.value))} />
                        </Field>
                    )}
                    <Field label={t('mes.orders.quantity')}>
                        <Input id="mv-qty" type="number" min={0} step="any" value={quantity} onChange={(e) => change(() => setQuantity(e.target.value))} />
                    </Field>
                    {refused && (
                        <Alert variant="warning" className="sm:col-span-2">
                            <AlertDescription>{EXPLAINED.includes(code) ? t(`mes.trace.refused.${code}`) : t('mes.trace.link_failed')}<br /><span className="text-muted-foreground">{refused.message}</span></AlertDescription>
                        </Alert>
                    )}
                    {quality && OVERRIDABLE.includes(code) && (
                        <Field label={t('mes.trace.override')} className="sm:col-span-2">
                            <Input id="mv-override" value={override} maxLength={500} onChange={(e) => setOverride(e.target.value)} />
                        </Field>
                    )}
                </form>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button type="submit" form="movement" disabled={!order || !lot.trim() || add.isPending}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
