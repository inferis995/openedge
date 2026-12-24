// Corrects a lot: what it is and how much of it there is. What a held lot
// is stays as it was found, except for quality (the server refuses it too).
// Moved meanwhile by somebody else, it is read again: what was typed stays,
// the rest is as the lot is now.
import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { mesApi, type Lot } from '@/api/mes';
import { useIsQuality } from '@/hooks/useIsQuality';
import { showApiError } from '@/lib/api-error-handler';
import { rereadLots } from '@/lib/lots';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { NativeSelect } from '@/components/ui/native-select';


const HELD = ['quarantine', 'blocked', 'scrapped', 'returned'];
const FIELDS = ['item', 'kind', 'quantity', 'uom', 'supplier', 'notes'] as const;

interface Form { item: string; kind: Lot['kind']; quantity: string; uom: string; supplier: string; notes: string }

export function EditLotDialog({ lot, onClose }: { lot: Lot; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const quality = useIsQuality();
    const [typed, setTyped] = useState<Partial<Form>>({});
    const set = (change: Partial<Form>) => setTyped({ ...typed, ...change });
    const locked = HELD.includes(lot.status) && !quality;
    const form: Form = { item: lot.item, kind: lot.kind, quantity: String(lot.quantity), uom: lot.uom,
        supplier: typed.supplier ?? lot.supplier, notes: typed.notes ?? lot.notes, ...(locked ? {} : typed) };
    // Only what was changed is sent: the rest may have moved meanwhile.
    const now = { ...form, quantity: Number(form.quantity) || 0 };
    const changed = Object.fromEntries(FIELDS.filter((f) => now[f] !== lot[f]).map((f) => [f, now[f]]));
    const save = useMutation({
        mutationFn: () => mesApi.saveLot({ id: lot.id, seen_status: lot.status, ...changed }),
        onSuccess: onClose,
        onError: (e) => showApiError(e, t('mes.trace.lot_failed')),
        onSettled: () => rereadLots(qc),
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent>
                <DialogHeader><DialogTitle>{t('mes.trace.edit_lot', { code: lot.code })}</DialogTitle></DialogHeader>
                <form id="edit-lot" className="grid gap-3 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
                    <div className="grid gap-1">
                        <Label htmlFor="el-qty">{t('mes.trace.total_quantity')}</Label>
                        <Input id="el-qty" type="number" min={0} step="any" disabled={locked} value={form.quantity} onChange={(e) => set({ quantity: e.target.value })} />
                    </div>
                    <div className="grid gap-1">
                        <Label htmlFor="el-uom">{t('mes.orders.uom')}</Label>
                        <Input id="el-uom" disabled={locked} value={form.uom} onChange={(e) => set({ uom: e.target.value })} />
                    </div>
                    <div className="grid gap-1">
                        <Label htmlFor="el-item">{t('mes.orders.item')}</Label>
                        <Input id="el-item" disabled={locked} value={form.item} onChange={(e) => set({ item: e.target.value })} />
                    </div>
                    <div className="grid gap-1">
                        <Label htmlFor="el-kind">{t('mes.trace.kind_label')}</Label>
                        <NativeSelect id="el-kind" disabled={locked} value={form.kind} onChange={(e) => set({ kind: e.target.value as Lot['kind'] })}>
                            {(['raw', 'intermediate', 'finished'] as const).map((k) => <option key={k} value={k}>{t(`mes.trace.kind.${k}`)}</option>)}
                        </NativeSelect>
                    </div>
                    <div className="grid gap-1">
                        <Label htmlFor="el-supplier">{t('mes.trace.supplier')}</Label>
                        <Input id="el-supplier" value={form.supplier} onChange={(e) => set({ supplier: e.target.value })} />
                    </div>
                    <div className="grid gap-1">
                        <Label htmlFor="el-notes">{t('mes.trace.notes')}</Label>
                        <Input id="el-notes" value={form.notes} onChange={(e) => set({ notes: e.target.value })} />
                    </div>
                    <p className="text-xs text-muted-foreground sm:col-span-2">{t(locked ? 'mes.trace.held_lot' : 'mes.trace.unknown_quantity')}</p>
                </form>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button type="submit" form="edit-lot" disabled={Object.keys(changed).length === 0 || save.isPending}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
