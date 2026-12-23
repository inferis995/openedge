// Corrects a lot: what it is and how much of it there is. What a held lot
// is stays as it was found, except for quality (the server refuses it too).
import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { mesApi, type Lot } from '@/api/mes';
import { useIsQuality } from '@/hooks/useIsQuality';
import { showApiError } from '@/lib/api-error-handler';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { NativeSelect } from '@/components/mes/common';

const HELD = ['quarantine', 'blocked', 'scrapped', 'returned'];
const FIELDS = ['item', 'kind', 'quantity', 'uom', 'supplier', 'notes'] as const;

export function EditLotDialog({ lot, onSaved, onClose }: { lot: Lot; onSaved: (l: Lot) => void; onClose: () => void }) {
    const { t } = useTranslation();
    const quality = useIsQuality();
    const [form, setForm] = useState({ item: lot.item, kind: lot.kind, quantity: String(lot.quantity), uom: lot.uom, supplier: lot.supplier, notes: lot.notes });
    const set = (change: Partial<typeof form>) => setForm({ ...form, ...change });
    const locked = HELD.includes(lot.status) && !quality;
    // Only what was changed is sent: the rest may have moved meanwhile.
    const now = { ...form, quantity: Number(form.quantity) || 0 };
    const changed = Object.fromEntries(FIELDS.filter((f) => now[f] !== lot[f]).map((f) => [f, now[f]]));
    const save = useMutation({
        mutationFn: () => mesApi.saveLot({ id: lot.id, seen_status: lot.status, ...changed }),
        onSuccess: (saved) => { onSaved(saved); onClose(); },
        onError: (e) => showApiError(e, t('mes.trace.lot_failed')),
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent>
                <DialogHeader><DialogTitle>{t('mes.trace.edit_lot', { code: lot.code })}</DialogTitle></DialogHeader>
                <form id="edit-lot" className="grid gap-3 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
                    <div className="grid gap-1">
                        <Label htmlFor="el-qty">{t('mes.orders.quantity')}</Label>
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
