import api from './client';
import { getPage, type Page } from './page';

// Operator labor time (module labor, docs/modules/LABOR.md). What a list holds
// depends on who asks: an operator their own entries, a supervisor their
// areas', an administrator everything with costs.

export type SplitRule = 'full' | 'split' | 'exclusive';
export type ActivityKind = 'direct' | 'setup' | 'indirect';
export type ActivityTarget = 'operation' | 'order' | 'work_order' | 'none';

export interface LaborSettings {
    split_rule: SplitRule; shift_end_stop: boolean; warn_before_min: number; max_open_hours: number;
    default_rate: number; currency: string; default_crew: number; allow_kiosk: boolean; post_to_work_orders: boolean;
}

export interface Activity { id: number; code: string; name: string; kind: ActivityKind; target: ActivityTarget; active: boolean; position: number }

export interface LaborRole { id: number; key: string; name: string; hourly_rate?: number }

export interface Operator {
    id: number; user_id?: number; username?: string; name: string; badge?: string; role_id?: number; role?: string;
    area_id?: number; area?: string; hourly_rate?: number | null; rate?: number; active: boolean;
}

export interface Entry {
    id: number; operator_id: number; operator: string; activity_id: number; activity: string; activity_name: string; kind: ActivityKind;
    order_id?: number; order_code?: string; operation_id?: number; operation_name?: string; work_order_id?: number; work_order?: string;
    asset_id?: number; asset?: string; area_id?: number; area?: string;
    start_at: string; end_at?: string; open: boolean; elapsed_s: number; credited_s: number;
    source: string; auto_stopped: boolean; stop_reason?: string; shift_end?: string; voided: boolean; corrected: boolean;
    note?: string; created_by: string; cost?: number;
}

export interface Change { at: string; by: string; action: string; reason: string; before?: Record<string, unknown>; after?: Record<string, unknown> }

export interface Me {
    admin: boolean; supervisor: boolean; supervisor_scope: { all: boolean; areas: number[] }; allow_kiosk: boolean; split_rule: SplitRule;
    operator?: Operator; open: Entry[]; today_s: number;
}

export interface Crew {
    operator_id: number; operator: string; entry_id: number; activity: string; operation?: string; order_code?: string;
    since: string; shift_end?: string; mine: boolean;
}

export interface ClockInput {
    action: 'in' | 'out' | 'switch'; operator_id?: number; badge?: string; activity?: string; activity_id?: number;
    order_id?: number; operation_id?: number; work_order_id?: number; asset_id?: number; entry_id?: number; source?: string; note?: string;
}

export interface ClockResult { operator: Operator; started: Entry[]; stopped: Entry[]; warning?: string }

export interface ScanHit { kind: 'operator' | 'operation' | 'order' | 'work_order' | 'activity' | 'machine'; id: number; label: string; order_id?: number; asset_id?: number }

export interface SummaryRow { key: string; label: string; direct_s: number; setup_s: number; indirect_s: number; total_s: number; entries: number; cost?: number }

export interface OpEfficiency {
    operation_id?: number; seq?: number; name: string; status: string; machine?: string; qty: number;
    standard_s: number; actual_s: number; setup_s: number; operators: number; efficiency: number | null; cost?: number;
}

export interface OrderEfficiency {
    order_id: number; code: string; item: string; status: string; crew: number; operations: OpEfficiency[];
    standard_s: number; actual_s: number; efficiency: number | null; cost?: number; currency?: string;
}

export interface CorrectInput {
    start_at?: string; end_at?: string; activity?: string; order_id?: number | null; operation_id?: number | null; work_order_id?: number | null;
    asset_id?: number | null; note?: string; void?: boolean; reason: string; operator_id?: number;
}

function clean(f: Record<string, string | number | boolean | undefined>) {
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(f)) {
        if (v === undefined || v === '' || v === false || v === 0) continue;
        out[k] = v === true ? '1' : String(v);
    }
    return out;
}

export interface EntryFilter { from?: string; to?: string; operator_id?: number; order_id?: number; asset_id?: number; mine?: boolean; open?: boolean }

export const laborApi = {
    me: async (): Promise<Me> => (await api.get('/labor/me')).data,
    clock: async (c: ClockInput): Promise<ClockResult> => (await api.post('/labor/clock', c)).data,
    scan: async (code: string): Promise<ScanHit> => (await api.get('/labor/scan', { params: { code } })).data,
    crew: async (asset: number): Promise<Crew[]> => (await api.get('/labor/current', { params: { asset_id: asset } })).data,
    entriesPage: (f: EntryFilter = {}, cursor?: string): Promise<Page<Entry>> =>
        getPage<Entry>('/labor/entries', clean(f as Record<string, string | number | boolean | undefined>), cursor),
    entries: async (f: EntryFilter = {}): Promise<Entry[]> =>
        (await api.get('/labor/entries', { params: clean(f as Record<string, string | number | boolean | undefined>) })).data,
    entry: async (id: number): Promise<{ entry: Entry; changes: Change[]; can_correct: boolean }> => (await api.get(`/labor/entries/${id}`)).data,
    correct: async (id: number, c: CorrectInput): Promise<Entry> => (await api.put(`/labor/entries/${id}`, c)).data,
    addEntry: async (c: CorrectInput): Promise<Entry> => (await api.post('/labor/entries', c)).data,
    exportCsv: async (f: EntryFilter = {}): Promise<Blob> =>
        (await api.get('/labor/entries.csv', { params: clean(f as Record<string, string | number | boolean | undefined>), responseType: 'blob', timeout: 60_000 })).data,
    summary: async (groupBy: string, from?: string, to?: string): Promise<{ rows: SummaryRow[] }> =>
        (await api.get('/labor/summary', { params: clean({ group_by: groupBy, from, to }) })).data,
    efficiency: async (orderId: number): Promise<OrderEfficiency> => (await api.get('/labor/efficiency', { params: { order_id: orderId } })).data,
    efficiencyOver: async (from?: string, to?: string): Promise<OrderEfficiency[]> =>
        (await api.get('/labor/efficiency', { params: clean({ from, to }) })).data,
    settings: async (): Promise<LaborSettings> => (await api.get('/labor/settings')).data,
    saveSettings: async (s: LaborSettings): Promise<LaborSettings> => (await api.put('/labor/settings', s)).data,
    activities: async (all = false): Promise<Activity[]> => (await api.get('/labor/activities', { params: all ? { all: '1' } : {} })).data,
    saveActivity: async (a: Partial<Activity>): Promise<Activity> =>
        a.id ? (await api.put(`/labor/activities/${a.id}`, a)).data : (await api.post('/labor/activities', a)).data,
    deleteActivity: async (id: number) => (await api.delete(`/labor/activities/${id}`)).data,
    roles: async (): Promise<LaborRole[]> => (await api.get('/labor/roles')).data,
    saveRole: async (r: Partial<LaborRole>): Promise<LaborRole> =>
        r.id ? (await api.put(`/labor/roles/${r.id}`, r)).data : (await api.post('/labor/roles', r)).data,
    deleteRole: async (id: number) => { await api.delete(`/labor/roles/${id}`); },
    operators: async (): Promise<Operator[]> => (await api.get('/labor/operators')).data,
    saveOperator: async (o: Partial<Operator>): Promise<Operator> =>
        o.id ? (await api.put(`/labor/operators/${o.id}`, o)).data : (await api.post('/labor/operators', o)).data,
    deleteOperator: async (id: number) => (await api.delete(`/labor/operators/${id}`)).data,
    supervisors: async (): Promise<{ id: number; user_id: number; username: string; name: string; area_id?: number; area?: string }[]> =>
        (await api.get('/labor/supervisors')).data,
    addSupervisor: async (userId: number, areaId?: number | null) => (await api.post('/labor/supervisors', { user_id: userId, area_id: areaId ?? null })).data,
    removeSupervisor: async (id: number) => { await api.delete(`/labor/supervisors/${id}`); },
};
