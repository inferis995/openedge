import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { mesApi, type OrderInput, type ProductionOrder } from '@/api/mes';
import { CustomFieldsForm } from '@/components/custom-fields/CustomFieldsForm';
import { useCustomForm } from '@/components/custom-fields/useCustomForm';
import { Field, FieldGroup, MachineSelect, TagSelect } from '@/components/mes/common';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { changedOrder, orderForm, type OrderForm } from '@/lib/orderForm';

/** A new order, or the change of one: once it has started, only what may still change. */
export function OrderFormDialog({ open, order, onClose }: { open: boolean; order?: ProductionOrder; onClose: () => void }) {
    return (
        <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
            {open && <Body order={order} onClose={onClose} />}
        </Dialog>
    );
}

function Body({ order, onClose }: { order?: ProductionOrder; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [form, setForm] = useState<OrderForm>(() => orderForm(order));
    // The custom fields of an order that exists have their own card in its page.
    const cf = useCustomForm('production_order', { state: 'planned', enabled: !order });
    const set = (p: Partial<OrderForm>) => setForm((f) => ({ ...f, ...p }));
    const started = !!order && order.status !== 'planned' && order.status !== 'released';
    const save = useMutation({
        mutationFn: () => {
            const body: OrderInput = changedOrder(form, order);
            return order ? mesApi.updateOrder(order.id, body) : mesApi.createOrder({ ...body, custom: cf.payload() });
        },
        onSuccess: (o) => {
            qc.invalidateQueries({ queryKey: ['mes-orders'] });
            qc.invalidateQueries({ queryKey: ['mes-order'] });
            qc.invalidateQueries({ queryKey: ['mes-order-operations'] });
            showApiSuccess(t(order ? 'prod.order.saved' : 'mes.orders.created', { code: o.code }));
            onClose();
        },
        onError: (e) => { if (!cf.serverErrors(e)) showApiError(e, t(order ? 'prod.order.save_failed' : 'mes.orders.create_failed')); },
    });
    const text = (k: 'code' | 'item' | 'item_description' | 'uom') => <Input value={form[k]} onChange={(e) => set({ [k]: e.target.value })} />;
    const num = (k: 'quantity' | 'counter_max' | 'ideal_cycle_s', step?: string) =>
        <Input type="number" min={0} step={step ?? 'any'} value={form[k]} onChange={(e) => set({ [k]: e.target.value })} />;
    const tag = (k: 'total_tag_id' | 'scrap_tag_id' | 'good_tag_id') => <TagSelect value={form[k]} onChange={(v) => set({ [k]: v })} />;
    return (
        <DialogContent className="max-w-2xl">
            <DialogHeader>
                <DialogTitle>{order ? t('prod.order.edit', { code: order.code }) : t('mes.orders.new')}</DialogTitle>
                {started && <DialogDescription>{t('prod.order.started_hint')}</DialogDescription>}
            </DialogHeader>
            <div className="space-y-5">
                <FieldGroup title={t('vx.orders.group_what')}>
                    {!started && <>
                        <Field label={t('mes.orders.code')}>{text('code')}</Field>
                        <Field label={t('mes.orders.item')}>{text('item')}</Field>
                        <Field label={t('prod.order.description')} optional>{text('item_description')}</Field>
                    </>}
                    <div className="grid grid-cols-[minmax(0,1fr)_6rem] gap-3">
                        <Field label={t('mes.orders.quantity')}>{num('quantity')}</Field>
                        {!started && <Field label={t('mes.orders.uom')}>{text('uom')}</Field>}
                    </div>
                </FieldGroup>
                <FieldGroup title={t('vx.orders.group_where')}>
                    {!started && <Field label={t('mes.machine')} className="sm:col-span-2"><MachineSelect value={form.asset_id} onChange={(v) => set({ asset_id: v })} /></Field>}
                    <Field label={t('mes.orders.planned_start')}><Input type="datetime-local" value={form.planned_start} onChange={(e) => set({ planned_start: e.target.value })} /></Field>
                    <Field label={t('prod.order.planned_end')}><Input type="datetime-local" value={form.planned_end} onChange={(e) => set({ planned_end: e.target.value })} /></Field>
                </FieldGroup>
                <FieldGroup title={t('vx.orders.group_count')} hint={started ? undefined : t('prod.order.counters_hint')}>
                    {!started && <>
                        <Field label={t('mes.orders.total_tag')}>{tag('total_tag_id')}</Field>
                        <Field label={t('mes.orders.scrap_tag')}>{tag('scrap_tag_id')}</Field>
                        <Field label={t('mes.orders.good_tag')}>{tag('good_tag_id')}</Field>
                        <Field label={t('mes.orders.counter_max')}>{num('counter_max')}</Field>
                    </>}
                    <Field label={t('mes.orders.ideal_cycle')}>{num('ideal_cycle_s', '0.1')}</Field>
                </FieldGroup>
                <Field label={t('prod.order.notes')} optional><Textarea rows={2} maxLength={2000} value={form.notes} onChange={(e) => set({ notes: e.target.value })} /></Field>
                {!order && cf.has && <div className="border-t pt-4"><CustomFieldsForm {...cf.formProps} idPrefix="order-cf" /></div>}
            </div>
            <DialogFooter>
                <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                <Button disabled={!form.code.trim() || save.isPending} onClick={() => { if (order || cf.validate()) save.mutate(); }}>{order ? t('common.save') : t('vx.orders.create')}</Button>
            </DialogFooter>
        </DialogContent>
    );
}
