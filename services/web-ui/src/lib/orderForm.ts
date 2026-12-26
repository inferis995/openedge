// The form of an order: its fields as they are typed, and what of them to send.
import type { OrderInput, ProductionOrder } from '@/api/mes';
import { fromLocalInput, toLocalInput } from '@/lib/mesFormat';

export interface OrderForm {
    code: string; item: string; item_description: string; uom: string; notes: string;
    quantity: string; counter_max: string; ideal_cycle_s: string;
    planned_start: string; planned_end: string;
    asset_id: number | ''; good_tag_id: number | ''; total_tag_id: number | ''; scrap_tag_id: number | '';
}

const num = (v?: number) => (v ? String(v) : '');
const local = (iso?: string) => (iso ? toLocalInput(new Date(iso)) : '');

export function orderForm(o?: ProductionOrder): OrderForm {
    return {
        code: o?.code ?? '', item: o?.item ?? '', item_description: o?.item_description ?? '', uom: o?.uom ?? 'pz', notes: o?.notes ?? '',
        quantity: num(o?.quantity), counter_max: num(o?.counter_max), ideal_cycle_s: num(o?.ideal_cycle_s),
        planned_start: local(o?.planned_start), planned_end: local(o?.planned_end),
        asset_id: o?.asset_id ?? '', good_tag_id: o?.good_tag_id ?? '', total_tag_id: o?.total_tag_id ?? '', scrap_tag_id: o?.scrap_tag_id ?? '',
    };
}

/** What the form changes of an order (of none: what was filled in). A machine or a counter taken away is 0. */
export function changedOrder(f: OrderForm, o?: ProductionOrder): OrderInput {
    const was = orderForm(o);
    const out: OrderInput = {};
    (['code', 'item', 'item_description', 'uom', 'notes'] as const).forEach((k) => {
        if (o ? f[k] !== was[k] : f[k].trim()) out[k] = f[k].trim();
    });
    (['quantity', 'counter_max', 'ideal_cycle_s', 'asset_id', 'good_tag_id', 'total_tag_id', 'scrap_tag_id'] as const).forEach((k) => {
        if (f[k] !== was[k]) out[k] = Number(f[k]) || 0;
    });
    (['planned_start', 'planned_end'] as const).forEach((k) => {
        if (f[k] !== was[k] && f[k]) out[k] = fromLocalInput(f[k]);
    });
    return out;
}
