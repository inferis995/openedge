import api from './client';

// Production scheduling (docs/modules/SCHEDULING.md): plans on a Gantt with finite
// capacity. Module `scheduling` (requires production_orders); its calls
// answer 403 module_disabled when the organization switched it off.

export type Rule = 'edd' | 'priority' | 'setup';
export type Direction = 'forward' | 'backward';
export type PlanStatus = 'draft' | 'published' | 'archived';

export interface Span { From: string; To: string }

export interface Band {
    from: string;
    to: string;
    kind: 'holiday' | 'maintenance' | 'block' | 'block_maintenance' | 'cmms' | 'downtime';
    title?: string;
    id?: number;
}

export interface SchedResource {
    id: number;
    name: string;
    line: string;
    work_center: string;
    calendar: 'shifts' | '24x7';
    shift_ids: number[];
    efficiency_pct: number;
    active: boolean;
    configured: boolean;
    /** Working spans in the plan's window (Go's intervals.Span). */
    working: Span[];
    bands: Band[];
    stopped_since?: string;
}

export interface SchedOrder {
    id: number;
    code: string;
    item: string;
    status: string;
    family: string;
    quantity: number;
    good: number;
    uom: string;
    priority: number;
    due_at?: string;
    release_at?: string;
    asset_id?: number;
    custom: Record<string, unknown>;
    routing: boolean;
}

export interface SchedOp {
    key: string;
    order_id: number;
    operation_id?: number;
    name: string;
    seq: number;
    stage: number;
    work_center: string;
    status: string;
    quantity: number;
    good: number;
    progress: number;
    asset_id?: number;
    alt_asset_ids: number[];
    candidates: number[];
    setup_s: number;
    run_s: number;
    transfer_s: number;
    no_standard?: boolean;
    started_at?: string;
    completed_at?: string;
    family: string;
    placed: boolean;
    resource?: number;
    start?: string;
    end?: string;
    plan_setup_s: number;
    plan_run_s: number;
    pinned: boolean;
    locked: boolean;
    late: boolean;
    unscheduled_reason?: string;
}

export interface Conflict {
    kind: string;
    severity: 'error' | 'warning';
    keys?: string[];
    order_id?: number;
    resource?: number;
    minutes?: number;
    message: string;
}

export interface ResourceKPI {
    id: number;
    name: string;
    ops: number;
    busy_h: number;
    available_h: number;
    utilization_pct: number;
    setups: number;
    setup_h: number;
}

export interface OrderKPI {
    order_id: number;
    code: string;
    start?: string;
    end?: string;
    due?: string;
    lateness_h: number;
    late: boolean;
    complete: boolean;
}

export interface KPI {
    ops: number;
    scheduled: number;
    unscheduled: number;
    orders: number;
    late_orders: number;
    on_time_pct: number;
    tardiness_h: number;
    max_lateness_h: number;
    setups: number;
    setup_h: number;
    start?: string;
    end?: string;
    makespan_h: number;
    utilization_pct: number;
    resources: ResourceKPI[];
    orders_detail?: OrderKPI[];
}

export interface PlanRow {
    id: number;
    name: string;
    status: PlanStatus;
    rule: Rule;
    direction: Direction;
    horizon_from: string;
    horizon_to: string;
    kpi: KPI;
    errors: number;
    warnings: number;
    based_on?: number;
    notes: string;
    created_by: string;
    created_at: string;
    updated_at: string;
    published_at?: string;
    published_by?: string;
}

export interface Holidays {
    fixed?: string[];
    dates?: string[];
    easter?: boolean;
    easter_monday?: boolean;
}

export interface SchedSettings {
    holidays: Holidays;
    family_source: string;
    same_family_no_setup: boolean;
    default_rule: Rule;
    default_direction: Direction;
    horizon_days: number;
    freeze_hours: number;
    maintenance_minutes: number;
    stop_minutes: number;
    default_op_minutes: number;
    late_tolerance_min: number;
    material_check: boolean;
    planners: number[];
}

export interface PlanView {
    plan: PlanRow;
    now: string;
    from: string;
    to: string;
    resources: SchedResource[];
    orders: SchedOrder[];
    ops: SchedOp[];
    conflicts: Conflict[];
    kpi: KPI;
    settings: SchedSettings;
    can_plan: boolean;
}

export interface MoveResult {
    ok: boolean;
    start: string;
    end: string;
    setup_s: number;
    conflicts: Conflict[];
}

export interface Health {
    plan_id: number;
    name?: string;
    published_at?: string;
    feasible: boolean;
    issues: Conflict[];
    checked_at: string;
    running: number;
    completed: number;
    behind: number;
    new_work: number;
}

export interface MachineCounters {
    good_tag_id: number | null;
    total_tag_id: number | null;
    scrap_tag_id: number | null;
    counter_max: number;
}

export interface MachineRow {
    id: number;
    name: string;
    line: string;
    calendar: 'shifts' | '24x7';
    shift_ids: number[];
    efficiency_pct: number;
    work_center: string;
    active: boolean;
    configured: boolean;
    counters: MachineCounters;
}

export interface MatrixEntry {
    id?: number;
    asset_id?: number | null;
    from_family: string;
    to_family: string;
    setup_s: number;
}

export interface Block {
    id: number;
    asset_id?: number | null;
    start_at: string;
    end_at: string;
    title: string;
    kind: 'maintenance' | 'other';
    created_by?: string;
}

export interface Comparison {
    a: PlanRow;
    b: PlanRow;
    orders: { order_id: number; code: string; due_at?: string; end_a?: string; end_b?: string; late_a: boolean; late_b: boolean; delta_h: number }[];
}

export interface QueueItem {
    key: string;
    order_id: number;
    order_code: string;
    item: string;
    name: string;
    start: string;
    end: string;
    status: string;
    quantity: number;
    good: number;
}

export interface CreatePlanInput {
    name?: string;
    rule?: Rule;
    direction?: Direction;
    notes?: string;
    replan?: boolean;
    based_on?: number;
}

const base = '/scheduling';

export const schedulingApi = {
    me: () => api.get<{ can_plan: boolean; admin: boolean }>(`${base}/me`).then((r) => r.data),
    settings: () => api.get<SchedSettings>(`${base}/settings`).then((r) => r.data),
    saveSettings: (s: SchedSettings) => api.put<SchedSettings>(`${base}/settings`, s).then((r) => r.data),
    machines: () => api.get<MachineRow[]>(`${base}/resources`).then((r) => r.data),
    saveMachine: (id: number, m: Partial<MachineRow>) => api.put(`${base}/resources/${id}`, m).then((r) => r.data),
    matrix: () => api.get<MatrixEntry[]>(`${base}/setup-matrix`).then((r) => r.data),
    saveMatrix: (list: MatrixEntry[]) => api.put<MatrixEntry[]>(`${base}/setup-matrix`, list).then((r) => r.data),
    blocks: () => api.get<Block[]>(`${base}/blocks`).then((r) => r.data),
    addBlock: (b: Omit<Block, 'id'>) => api.post<Block>(`${base}/blocks`, b).then((r) => r.data),
    deleteBlock: (id: number) => api.delete(`${base}/blocks/${id}`),
    setOrderTerms: (id: number, t: { priority?: number; due_at?: string; release_at?: string; clear_due?: boolean; clear_release?: boolean }) =>
        api.put(`${base}/orders/${id}`, t).then((r) => r.data),
    materials: (id: number) => api.get<{ item: string; quantity: number; uom: string }[]>(`${base}/orders/${id}/materials`).then((r) => r.data),
    setMaterials: (id: number, list: { item: string; quantity: number; uom: string }[]) => api.put(`${base}/orders/${id}/materials`, list).then((r) => r.data),
    setOperationTerms: (id: number, t: { alt_asset_ids?: number[]; transfer_s?: number }) => api.put(`${base}/operations/${id}`, t).then((r) => r.data),
    plans: () => api.get<PlanRow[]>(`${base}/plans`).then((r) => r.data),
    plan: (id: number | 'published') => api.get<PlanView>(`${base}/plans/${id}`).then((r) => r.data),
    create: (input: CreatePlanInput) => api.post<PlanView>(`${base}/plans`, input).then((r) => r.data),
    rerun: (id: number, rule?: Rule, direction?: Direction) => api.post<PlanView>(`${base}/plans/${id}/run`, { rule, direction }).then((r) => r.data),
    rename: (id: number, name: string) => api.put(`${base}/plans/${id}`, { name }),
    remove: (id: number) => api.delete(`${base}/plans/${id}`),
    move: (id: number, key: string, resource: number, start: string, dryRun = false) =>
        api.post<MoveResult>(`${base}/plans/${id}/moves`, { key, resource, start, dry_run: dryRun }).then((r) => r.data),
    pin: (id: number, key: string, pinned: boolean) => api.post(`${base}/plans/${id}/pins`, { key, pinned }),
    publish: (id: number) => api.post<PlanRow>(`${base}/plans/${id}/publish`, {}).then((r) => r.data),
    compare: (a: number, b: number) => api.get<Comparison>(`${base}/plans/compare`, { params: { a, b } }).then((r) => r.data),
    status: () => api.get<Health>(`${base}/status`).then((r) => r.data),
    queue: (asset: number) => api.get<QueueItem[]>(`${base}/machines/${asset}/queue`).then((r) => r.data),
};
