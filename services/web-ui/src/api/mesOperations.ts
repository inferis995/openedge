import api from './client';
import type { CustomValues } from './customFields';
import type { DowntimeEvent, ProductionOrder } from './mes';
import type { QuantityEntry } from '@/lib/quantityEntry';

// The routing of a production order executed operation by operation
// (docs/modules/MES.md "Routing"): its operations, their actions and quantities,
// and what a machine's operator panel shows.

export type OperationStatus = 'pending' | 'ready' | 'running' | 'paused' | 'completed';
export type OperationAction = 'start' | 'pause' | 'resume' | 'complete' | 'reopen';

export interface Operation {
    id: number;
    order_id: number;
    order_code?: string;
    position: number;
    seq: number;
    stage: number;
    name: string;
    work_center?: string;
    asset_id?: number;
    asset_name?: string;
    setup_s: number;
    run_s: number;
    quantity: number;
    status: OperationStatus;
    good_qty: number;
    scrap_qty: number;
    rework_qty?: number;
    external_ref?: string;
    started_at?: string;
    completed_at?: string;
    progress: number;
    /** Of the routing's last stage: completing it completes the order. */
    last: boolean;
    custom?: CustomValues;
}

export interface OperationSummary extends Operation {
    active_seconds: number;
    oee: { availability: number; performance?: number; quality?: number; oee?: number };
    downtime: DowntimeEvent[];
}

/** An order as the API answers it, with its routing's size. */
export type RoutedOrder = ProductionOrder & { operations?: number; current_operation?: Operation };

export interface MachineOperations {
    operation: Operation | null;
    order: RoutedOrder | null;
    ready: Operation[];
}

/** The actions an operation's state allows, in the order a panel shows them. */
export function operationActions(status: OperationStatus): OperationAction[] {
    switch (status) {
        case 'ready': return ['start'];
        case 'running': return ['pause', 'complete'];
        case 'paused': return ['resume', 'complete'];
        default: return [];
    }
}

export const mesOperationsApi = {
    list: async (orderId: number): Promise<OperationSummary[]> =>
        (await api.get(`/production-orders/${orderId}/operations`)).data,
    action: async (orderId: number, opId: number, action: OperationAction, reason = ''): Promise<Operation> =>
        (await api.post(`/production-orders/${orderId}/operations/${opId}/actions`, { action, reason })).data,
    quantity: async (orderId: number, opId: number, q: QuantityEntry): Promise<Operation> =>
        (await api.post(`/production-orders/${orderId}/operations/${opId}/quantities`, q)).data,
    onMachine: async (assetId: number): Promise<MachineOperations> =>
        (await api.get('/production-orders/current-operation', { params: { asset_id: assetId } })).data,
};
