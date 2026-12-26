import api from './client';
import type { CustomQuery, CustomValues } from './customFields';

// Advanced buildings: HVAC fault detection (module fdd, docs/modules/BUILDINGS.md)
// and the CMMS (module cmms, docs/modules/CMMS.md). A switched-off module answers
// 403 module_disabled.

// ── FDD ─────────────────────────────────────────────────────────────────

export interface FddParam { key: string; default: number; unit: string; it: string; en: string }

export interface FddRule {
    key: string;
    templates: string[];
    name_it: string;
    name_en: string;
    description_it: string;
    description_en: string;
    action_it: string;
    action_en: string;
    severity: string;
    for_s: number;
    params: FddParam[];
    roles: string[];
    waste: { nominal: number; fan: number };
}

export interface FddRoleDef { id: string; it: string; en: string; required: boolean }

export interface FddTemplate {
    id: string;
    it: string;
    en: string;
    roles: FddRoleDef[];
    rules: string[];
    learn_target?: string;
    learn_inputs?: string[];
}

export interface FddRuleInstance {
    id: number;
    equipment_id: number;
    rule_key: string;
    name_it: string;
    name_en: string;
    enabled: boolean;
    severity: string;
    for_s: number;
    params: Record<string, number>;
    status: string;
    condition?: string;
    automation_rule_id?: number;
    state?: string;
}

export interface FddModel {
    target: string;
    inputs: string[];
    coef: number[];
    r2: number;
    n: number;
    scale: number;
}

export interface FddEquipment {
    id: number;
    name: string;
    template: string;
    site_id: number | null;
    asset_id: number | null;
    roles: Record<string, number>;
    params: Record<string, number>;
    nominal_kw: number;
    fan_kw: number;
    meter_id: number | null;
    learning: boolean;
    enabled: boolean;
    model?: FddModel;
    model_at?: string;
    rules?: FddRuleInstance[];
    active_faults: number;
    cost_per_hour: number;
}

export interface FddEquipmentInput {
    name: string;
    template: string;
    asset_id?: number | null;
    roles: Record<string, number>;
    params?: Record<string, number>;
    nominal_kw: number;
    fan_kw: number;
    meter_id?: number | null;
    learning?: boolean;
    enabled?: boolean;
}

export interface FddEvidenceTag { tag_id: number; role: string; alias: string; unit: string }

export interface FddFault {
    id: number;
    equipment_id: number;
    equipment: string;
    template: string;
    asset_id?: number;
    rule_key: string;
    name_it: string;
    name_en: string;
    description_it: string;
    description_en: string;
    action_it: string;
    action_en: string;
    source: 'rule' | 'learned';
    severity: string;
    status: 'active' | 'cleared';
    started_at: string;
    cleared_at?: string;
    waste_kw: number;
    price_eur_kwh: number;
    cost_per_hour: number;
    currency: string;
    price_source: string;
    confidence?: number;
    message: string;
    evidence: {
        tags: FddEvidenceTag[];
        window_s: number;
        from: string;
        condition?: string;
        finding?: { expected: number; actual: number; z: number; confidence: number; contributions: Record<string, number> };
    };
    alarm_event_id?: number;
    work_order_id?: number;
    cost_so_far: number;
    hours_active: number;
}

export interface FddSettings { price_eur_kwh: number; currency: string; learning_enabled: boolean; learning_days: number }

export interface FddMatch {
    match: { template: string; assigned: { role: string; tag_id: number; tag_name: string; score: number }[]; missing: string[] };
}

export const fddApi = {
    templates: async (): Promise<FddTemplate[]> => (await api.get('/fdd/templates')).data,
    rules: async (): Promise<FddRule[]> => (await api.get('/fdd/rules')).data,
    settings: async (): Promise<FddSettings> => (await api.get('/fdd/settings')).data,
    saveSettings: async (s: FddSettings): Promise<FddSettings> => (await api.put('/fdd/settings', s)).data,
    match: async (gatewayId: number, prefix: string, template: string): Promise<FddMatch> =>
        (await api.post('/fdd/match', { gateway_id: gatewayId, prefix, template })).data,
    equipment: async (): Promise<FddEquipment[]> => (await api.get('/fdd/equipment')).data,
    unit: async (id: number): Promise<FddEquipment> => (await api.get(`/fdd/equipment/${id}`)).data,
    createUnit: async (e: FddEquipmentInput): Promise<FddEquipment> => (await api.post('/fdd/equipment', e)).data,
    updateUnit: async (id: number, e: FddEquipmentInput): Promise<FddEquipment> => (await api.put(`/fdd/equipment/${id}`, e)).data,
    deleteUnit: async (id: number) => { await api.delete(`/fdd/equipment/${id}`); },
    updateRule: async (id: number, key: string, s: { enabled?: boolean; severity?: string; for_s?: number; params?: Record<string, number> }): Promise<FddEquipment> =>
        (await api.put(`/fdd/equipment/${id}/rules/${key}`, s)).data,
    replay: async (id: number, hours: number): Promise<{ rules: { rule_key: string; status: string; episodes: { start: number; end: number }[] }[] }> =>
        (await api.post(`/fdd/equipment/${id}/replay`, { hours })).data,
    learn: async (id: number): Promise<{ model: FddModel | null; usable: boolean; action: string }> =>
        (await api.post(`/fdd/equipment/${id}/learn`, {})).data,
    faults: async (status?: string, equipmentId?: number): Promise<{ faults: FddFault[]; active_cost_per_hour: number }> => {
        const q = new URLSearchParams();
        if (status) q.set('status', status);
        if (equipmentId) q.set('equipment_id', String(equipmentId));
        return (await api.get(`/fdd/faults?${q.toString()}`)).data;
    },
    fault: async (id: number): Promise<FddFault> => (await api.get(`/fdd/faults/${id}`)).data,
    workOrder: async (id: number, assignee?: string): Promise<WorkOrder> =>
        (await api.post(`/fdd/faults/${id}/work-order`, { assignee })).data,
};

// ── CMMS ────────────────────────────────────────────────────────────────

export type WOStatus = 'open' | 'assigned' | 'in_progress' | 'on_hold' | 'completed' | 'closed' | 'cancelled';
export type WOAction = 'assign' | 'start' | 'hold' | 'resume' | 'complete' | 'close' | 'reopen' | 'cancel';
export type WOPriority = 'low' | 'medium' | 'high' | 'urgent';

export interface WorkOrder {
    id: number;
    number: string;
    title: string;
    description: string;
    asset_id: number | null;
    asset: string;
    source: string;
    source_ref?: number;
    plan_id?: number;
    kind: 'corrective' | 'preventive';
    priority: WOPriority;
    status: WOStatus;
    assignee: string;
    due_at?: string;
    started_at?: string;
    completed_at?: string;
    closed_at?: string;
    notes: string;
    labor_hours: number;
    labor_cost: number;
    parts_cost: number;
    total_cost: number;
    created_by: string;
    created_at: string;
    allowed: WOAction[];
    photos: number;
    checklist?: { id: number; position: number; text: string; done: boolean; done_by: string; done_at?: string; note: string }[];
    parts?: { id: number; part_id: number; code: string; name: string; unit: string; qty: number; unit_cost: number; by: string; at: string }[];
    labor?: { id: number; who: string; hours: number; rate: number; note: string; at: string }[];
    photo_list?: { id: number; filename: string; content_type: string; size: number; by: string; at: string }[];
    events?: { from: string; to: string; action: string; by: string; note: string; at: string }[];
    custom?: CustomValues;
}

export interface CmmsAsset {
    id: number;
    code: string;
    name: string;
    kind: string;
    location: string;
    machine_id: number | null;
    equipment_id: number | null;
    resource_id: number | null;
    manufacturer: string;
    model: string;
    serial: string;
    installed_on: string;
    criticality: number;
    run_hours_tag_id: number | null;
    cycles_tag_id: number | null;
    notes: string;
    open_work_orders: number;
    run_hours?: number;
    cycles?: number;
    custom?: CustomValues;
}

export interface SparePart { id: number; code: string; name: string; unit: string; stock: number; min_stock: number; unit_cost: number; location: string; low: boolean }

export interface CmmsPlan {
    id: number;
    asset_id: number;
    asset: string;
    title: string;
    kind: 'calendar' | 'run_hours' | 'cycles';
    interval_days: number | null;
    interval_value: number | null;
    priority: WOPriority;
    checklist: string[];
    enabled: boolean;
    due: boolean;
    due_at?: string;
    reading?: number;
    remaining?: number;
    open_work_order?: number;
}

export interface Reliability { asset_id: number; asset: string; failures: number; repair_hours: number; mttr_hours: number | null; mtbf_hours: number | null; availability: number }

export interface CmmsKpis {
    created: number;
    completed: number;
    corrective: number;
    preventive: number;
    labor_hours: number;
    labor_cost: number;
    parts_cost: number;
    preventive_share: number;
    backlog: { open: number; overdue: number; by_priority: Record<string, number>; by_status: Record<string, number>; age_days: number };
    reliability: Reliability[];
}

export interface WOInput {
    title: string;
    description?: string;
    asset_id?: number | null;
    priority?: WOPriority;
    assignee?: string;
    due_at?: string;
    checklist?: string[];
    source?: string;
    source_ref?: number;
    custom?: CustomValues;
}

export const cmmsApi = {
    workOrders: async (f: { status?: string; mine?: boolean; asset_id?: number; q?: string } = {}, custom: CustomQuery = {}): Promise<WorkOrder[]> => {
        const q = new URLSearchParams(custom);
        if (f.status) q.set('status', f.status);
        if (f.mine) q.set('mine', '1');
        if (f.asset_id) q.set('asset_id', String(f.asset_id));
        if (f.q) q.set('q', f.q);
        return (await api.get(`/cmms/work-orders?${q.toString()}`)).data;
    },
    workOrder: async (id: number): Promise<WorkOrder> => (await api.get(`/cmms/work-orders/${id}`)).data,
    create: async (w: WOInput): Promise<WorkOrder> => (await api.post('/cmms/work-orders', w)).data,
    update: async (id: number, w: WOInput): Promise<WorkOrder> => (await api.put(`/cmms/work-orders/${id}`, w)).data,
    remove: async (id: number) => { await api.delete(`/cmms/work-orders/${id}`); },
    act: async (id: number, action: WOAction, extra: { assignee?: string; notes?: string } = {}): Promise<WorkOrder> =>
        (await api.post(`/cmms/work-orders/${id}/actions`, { action, ...extra })).data,
    addStep: async (id: number, text: string): Promise<WorkOrder> => (await api.post(`/cmms/work-orders/${id}/checklist`, { text })).data,
    check: async (id: number, item: number, done: boolean, note = ''): Promise<WorkOrder> =>
        (await api.put(`/cmms/work-orders/${id}/checklist/${item}`, { done, note })).data,
    usePart: async (id: number, partId: number, qty: number, force = false): Promise<WorkOrder> =>
        (await api.post(`/cmms/work-orders/${id}/parts`, { part_id: partId, qty, force })).data,
    returnPart: async (id: number, line: number): Promise<WorkOrder> => (await api.delete(`/cmms/work-orders/${id}/parts/${line}`)).data,
    addLabor: async (id: number, hours: number, note = ''): Promise<WorkOrder> => (await api.post(`/cmms/work-orders/${id}/labor`, { hours, note })).data,
    addPhoto: async (id: number, file: File) => {
        const fd = new FormData();
        fd.append('photo', file);
        return (await api.post(`/cmms/work-orders/${id}/photos`, fd, { headers: { 'Content-Type': 'multipart/form-data' } })).data;
    },
    photoBlob: async (id: number, photo: number): Promise<Blob> =>
        (await api.get(`/cmms/work-orders/${id}/photos/${photo}`, { responseType: 'blob' })).data,
    assets: async (custom: CustomQuery = {}): Promise<CmmsAsset[]> => (await api.get('/cmms/assets', { params: custom })).data,
    saveAsset: async (a: Partial<CmmsAsset>): Promise<CmmsAsset> =>
        a.id ? (await api.put(`/cmms/assets/${a.id}`, a)).data : (await api.post('/cmms/assets', a)).data,
    deleteAsset: async (id: number) => { await api.delete(`/cmms/assets/${id}`); },
    parts: async (): Promise<SparePart[]> => (await api.get('/cmms/parts')).data,
    savePart: async (p: Partial<SparePart>): Promise<SparePart> =>
        p.id ? (await api.put(`/cmms/parts/${p.id}`, p)).data : (await api.post('/cmms/parts', p)).data,
    adjustStock: async (id: number, delta: number): Promise<SparePart> => (await api.post(`/cmms/parts/${id}/stock`, { delta })).data,
    plans: async (): Promise<CmmsPlan[]> => (await api.get('/cmms/plans')).data,
    savePlan: async (p: Partial<CmmsPlan>): Promise<CmmsPlan> =>
        p.id ? (await api.put(`/cmms/plans/${p.id}`, p)).data : (await api.post('/cmms/plans', p)).data,
    deletePlan: async (id: number) => { await api.delete(`/cmms/plans/${id}`); },
    kpis: async (from?: string, to?: string): Promise<CmmsKpis> => (await api.get(`/cmms/kpis`, { params: { from, to } })).data,
};
