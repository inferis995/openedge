import api from './client';
import { getPage, type Page } from './page';
import type { CustomQuery, CustomValues } from './customFields';
import type { QuantityEntry } from '@/lib/quantityEntry';

// The MES-lite (docs/modules/MES.md): production orders, downtime, SPC, lot
// traceability and the ERP connectors. Each part is a module the
// organization may switch off; its calls then answer 403 module_disabled.

export type OrderStatus = 'planned' | 'released' | 'running' | 'paused' | 'completed' | 'closed' | 'cancelled';
export type OrderAction = 'release' | 'start' | 'pause' | 'resume' | 'complete' | 'close' | 'reopen' | 'cancel';

export interface Machine {
    id: number;
    name: string;
    line: string;
    equipment_type: string;
    state: string;
    since?: number;
}

export interface ProductionOrder {
    id: number;
    code: string;
    /** How many operations its routing has (0: none). */
    operations?: number;
    item: string;
    item_description: string;
    quantity: number;
    uom: string;
    asset_id?: number;
    asset_name?: string;
    line: string;
    routing: unknown[];
    status: OrderStatus;
    good_qty: number;
    scrap_qty: number;
    /** Of the good ones, those worked again. */
    rework_qty?: number;
    good_tag_id?: number;
    total_tag_id?: number;
    scrap_tag_id?: number;
    counter_max: number;
    ideal_cycle_s: number;
    planned_start?: string;
    planned_end?: string;
    started_at?: string;
    completed_at?: string;
    closed_at?: string;
    source: string;
    external_ref?: string;
    notes: string;
    progress: number;
    created_at: string;
    /** The organization's own fields (docs/modules/CUSTOM_FIELDS.md): those the user sees. */
    custom?: CustomValues;
}

export interface OrderInput {
    code?: string;
    item?: string;
    item_description?: string;
    quantity?: number;
    uom?: string;
    asset_id?: number;
    line?: string;
    good_tag_id?: number;
    total_tag_id?: number;
    scrap_tag_id?: number;
    counter_max?: number;
    ideal_cycle_s?: number;
    planned_start?: string;
    planned_end?: string;
    notes?: string;
    custom?: CustomValues;
}

export interface OrderEvent {
    id: number;
    kind: 'status' | 'quantity' | 'note';
    from_status?: string;
    to_status?: string;
    good_delta?: number;
    scrap_delta?: number;
    rework_delta?: number;
    defect_id?: number;
    /** Why the pieces were scrapped. */
    defect?: string;
    source: string;
    reason?: string;
    by?: string;
    at: string;
}

export interface OrderOEE {
    planned_seconds: number;
    downtime_seconds: number;
    run_seconds: number;
    availability: number;
    performance?: number;
    quality?: number;
    oee?: number;
}

export interface ProcessValue {
    tag_id: number;
    alias: string;
    unit: string;
    samples: number;
    min?: number;
    avg?: number;
    max?: number;
}

export interface LotLink {
    id: number;
    kind: 'consumed' | 'produced';
    lot_id: number;
    lot_code: string;
    item: string;
    order_id: number;
    order_code: string;
    quantity: number;
    uom: string;
    at: string;
    /** Why quality had it consumed against the checks. */
    override?: string;
}

export interface DowntimeEvent {
    id: number;
    asset_id: number;
    asset_name: string;
    order_id?: number;
    order_code?: string;
    shift_id?: number;
    shift_name?: string;
    start_at: string;
    end_at?: string;
    seconds: number;
    reason_id?: number;
    reason_code?: string;
    reason_name?: string;
    category: 'planned' | 'unplanned';
    oee_loss?: string;
    state?: string;
    comment?: string;
    justified_by?: string;
    source: 'auto' | 'manual';
    planned_time: boolean;
    justified: boolean;
    custom?: CustomValues;
}

export interface DowntimeChange {
    id: number;
    event_id: number;
    asset_id: number;
    asset_name: string;
    action: 'justify' | 'correct' | 'split' | 'void';
    before: DowntimeEvent;
    /** Absent: the stop was taken away. */
    after?: DowntimeEvent;
    reason?: string;
    by_user: string;
    at: string;
}

export interface MicroStops { asset_id: number; asset_name: string; stops: number; seconds: number }

/** Why pieces are scrapped: the quality module's defect catalog. */
export interface ScrapReason {
    id: number;
    code: string;
    name: string;
    category: 'man' | 'machine' | 'method' | 'material' | 'measurement' | 'environment';
    severity: 'minor' | 'major' | 'critical';
    active: boolean;
}

export const PRODUCTION_ROLES = ['production_manager', 'planner', 'production_viewer'] as const;
export type ProductionRole = (typeof PRODUCTION_ROLES)[number];
export interface ProductionRoleOf { id: number; user_id: number; username: string; name: string; role: ProductionRole; area_id?: number; area?: string }

export type ReportGroup = 'shift' | 'hour' | 'day' | 'order' | 'item' | 'machine' | 'operator' | 'reason';
export interface ProductionRow {
    key: string;
    label: string;
    day?: string;
    asset_id?: number;
    good: number;
    scrap: number;
    rework: number;
    quality?: number;
    first_pass?: number;
    planned?: number;
    made?: number;
}
export interface ProductionReport { group_by: ReportGroup; from: string; to: string; rows: ProductionRow[]; total: ProductionRow; truncated?: boolean }

export interface OrderSummary {
    order: ProductionOrder;
    events: OrderEvent[];
    downtime: DowntimeEvent[];
    oee: OrderOEE;
    active_seconds: number;
    process_values: ProcessValue[];
    lots?: LotLink[];
}

export interface Reason {
    id: number;
    parent_id?: number;
    code: string;
    name: string;
    category: 'planned' | 'unplanned';
    oee_loss: string;
    color: string;
    sort_order: number;
    active: boolean;
}

export interface Detector {
    id: number;
    asset_id: number;
    asset_name?: string;
    source: 'state' | 'run_tag';
    run_tag_id?: number;
    min_seconds: number;
    enabled: boolean;
}

export interface ParetoBar {
    key: string;
    label: string;
    count: number;
    seconds: number;
    share: number;
    cumulative: number;
}

export interface ParetoResult {
    group_by: string;
    bars: ParetoBar[];
    stops: number;
    seconds: number;
    unjustified_stops: number;
    unjustified_seconds: number;
}

export interface Reliability {
    failures: number;
    planned_seconds: number;
    uptime_seconds: number;
    repair_seconds: number;
    mtbf_seconds: number;
    mttr_seconds: number;
}

export type ChartKind = 'xbar_r' | 'xbar_s' | 'imr' | 'p' | 'np' | 'c';

export interface Limits {
    chart: ChartKind;
    n: number;
    cl: number;
    ucl: number;
    lcl: number;
    sigma: number;
    disp_cl?: number;
    disp_ucl?: number;
    disp_lcl?: number;
    sigma_within?: number;
    subgroups: number;
}

export interface Characteristic {
    id: number;
    name: string;
    description: string;
    asset_id?: number;
    asset_name?: string;
    chart: ChartKind;
    subgroup_size: number;
    sampling: 'manual' | 'auto';
    tag_id?: number;
    size_tag_id?: number;
    interval_s: number;
    lsl?: number;
    usl?: number;
    target?: number;
    unit: string;
    decimals: number;
    baseline_from?: string;
    baseline_to?: string;
    limits?: Limits;
    rules: number[];
    rule_set?: 'nelson' | 'western_electric';
    alarm_severity: 'info' | 'warning' | 'critical';
    alarm_event_id?: number;
    enabled: boolean;
    last_sampled_at?: string;
}

export interface ChartPoint {
    value: number;
    ucl: number;
    lcl: number;
    disp?: number;
    z: number;
    sample_id: number;
    taken_at: string;
    values?: number[];
    violations: number[];
    source?: string;
    by?: string;
    note?: string;
    custom?: CustomValues;
}

export interface Capability {
    mean: number;
    sigma_within: number;
    sigma_overall: number;
    cp?: number;
    cpk?: number;
    pp?: number;
    ppk?: number;
    n: number;
}

export interface ChartData {
    characteristic: Characteristic;
    limits?: Limits;
    trial: boolean;
    points: ChartPoint[];
    capability?: Capability;
    rule_names: Record<string, string>;
}

export interface SampleInput {
    values?: number[];
    sample_size?: number;
    defects?: number;
    order_id?: number;
    lot_id?: number;
    note?: string;
    custom?: CustomValues;
}

export interface SampleResult {
    violations: number[];
    messages?: string[];
    alarm_event_id?: number;
}

export interface Lot {
    id: number;
    code: string;
    item: string;
    kind: 'raw' | 'intermediate' | 'finished';
    quantity: number;
    uom: string;
    supplier: string;
    status: string;
    notes: string;
    created_at: string;
    /** YYYY-MM-DD: on the GS1 label as AI (11) and (17). On a change, absent keeps it and '' clears it. */
    production_date?: string | null;
    expiry_date?: string | null;
    custom?: CustomValues;
}

export interface TraceNode {
    type: 'lot' | 'order';
    id: number;
    depth: number;
    lot?: Lot;
    order?: ProductionOrder;
    process_values?: ProcessValue[];
}

export interface TraceResponse {
    start: Lot;
    direction: 'forward' | 'backward';
    nodes: TraceNode[];
    links: LotLink[];
    /** The walk stopped before the end of the genealogy (depth or size). */
    truncated?: boolean;
}

export interface ConnectorConfig {
    pull_url?: string;
    push_url?: string;
    items_path?: string;
    auth_header?: string;
    auth_prefix?: string;
    delimiter?: string;
    date_layout?: string;
    time_zone?: string;
    release_on_import?: boolean;
    confirm_on?: 'closed' | 'completed';
    confirm_operations?: boolean;
    partial_confirmations?: boolean;
    confirm_quantities?: '' | 'difference' | 'total';
    reversal_url?: string;
    operation_push_url?: string;
    confirmation_id_path?: string;
    auth?: '' | 'token' | 'basic' | 'oauth2' | 'none';
    username?: string;
    oauth2?: OAuth2Config;
    api_key_header?: string;
    headers?: Record<string, string>;
    pull_method?: '' | 'GET' | 'POST';
    pull_body?: string;
    paging?: { mode?: 'none' | 'next_link' | 'offset' | 'page'; next_path?: string; has_more_path?: string; offset_param?: string;
        limit_param?: string; page_param?: string; limit?: number; max_pages?: number };
    push_encoding?: '' | 'json' | 'query';
    mapped_only?: boolean;
    confirmation_extra?: Record<string, unknown>;
    confirmation_error_path?: string;
    preset?: string;
    sap?: Record<string, unknown>;
    dynamics?: DynamicsConfig;
    odoo?: OdooConfig;
}

export interface OAuth2Config {
    token_url?: string;
    client_id?: string;
    scope?: string;
    grant?: 'client_credentials' | 'password';
    username?: string;
    client_auth?: 'basic' | 'body' | 'private_key_jwt';
    key_id?: string;
    algorithm?: string;
    jwt_scope_claim?: boolean;
}

export interface DynamicsConfig {
    variant?: 'business_central' | 'finance_operations';
    tenant_id?: string;
    client_id?: string;
    environment?: string;
    company_id?: string;
    base_url?: string;
    api_path?: string;
    orders_entity?: string;
    orders_query?: string;
    cross_company?: boolean;
    data_area_id?: string;
    confirmation_api_path?: string;
    confirmation_entity?: string;
    operation_confirmation_entity?: string;
}

export interface OdooConfig {
    url?: string;
    database?: string;
    login?: string;
    uid?: number;
    model?: string;
    domain?: string;
    date_fields?: 'auto' | 'v16' | 'v17';
    workorders?: '' | 'on' | 'off';
    confirm_model?: string;
    confirm_method?: 'write' | 'create';
    operation_confirm_model?: string;
    operation_confirm_method?: 'write' | 'create';
}

export type ConnectorKind = 'rest' | 'csv' | 'sap' | 'dynamics' | 'odoo';

export interface ErpPreset {
    id: string;
    label: string;
    kind: ConnectorKind;
    params: string[] | null;
    secret: string;
    secret2?: string;
    config: ConnectorConfig;
}

export interface Connector {
    id: number;
    name: string;
    kind: ConnectorKind;
    config: ConnectorConfig;
    mapping: { orders?: Record<string, string>; confirmations?: Record<string, string>; operations?: Record<string, string>;
        operation_confirmations?: Record<string, string> };
    interval_s: number;
    enabled: boolean;
    has_secret: boolean;
    has_secret2?: boolean;
    secret2?: string;
    preset_params?: Record<string, string>;
    last_run_at?: string;
    last_status: string;
    last_error?: string;
    /** Messages refused or without an answer, orders not taken. */
    problems?: number;
    secret?: string;
}

export type ErpMessageStatus = 'sending' | 'sent' | 'refused' | 'unknown' | 'queued' | 'handled';

/** A message to the ERP: what it said and what became of it. */
export interface ErpMessage {
    id: number;
    connector_id: number;
    connector: string;
    connector_kind: ConnectorKind;
    order_id: number;
    order_code: string;
    operation_id?: number;
    operation?: string;
    kind: 'partial' | 'final' | 'correction' | 'reversal';
    good: number;
    scrap: number;
    uom?: string;
    status: ErpMessageStatus;
    reversed: boolean;
    external_id?: string;
    error?: string;
    attempts: number;
    created_at: string;
    sent_at: string;
    handled_by?: string;
    note?: string;
    payload: unknown;
}

/** An order of the ERP that could not be taken. */
export interface ErpImportError {
    id: number;
    connector_id: number;
    connector: string;
    external_ref: string;
    order_code: string;
    error: string;
    times: number;
    first_at: string;
    last_at: string;
}

export interface ConnectionTest {
    ok: boolean;
    steps: {
        step: 'orders' | 'confirmations' | 'folder_in' | 'folder_out';
        status: 'ok' | 'failed' | 'skipped';
        detail?: string;
        took_ms: number;
        records?: number;
        sample?: { code: string; item?: string; quantity?: number; machine?: string; error?: string }[];
    }[];
}

export interface RunResult {
    direction: 'import' | 'export';
    created: number;
    updated: number;
    skipped: number;
    errors: number;
    messages?: string[];
    orders?: string[];
}

export interface ErpRun {
    id: number;
    direction: string;
    started_at: string;
    created: number;
    updated: number;
    skipped: number;
    errors: number;
    detail: string;
}

const q = (params: Record<string, string | number | boolean | undefined>) => {
    const out: Record<string, string> = {};
    Object.entries(params).forEach(([k, v]) => {
        if (v !== undefined && v !== '' && v !== 0 && v !== false) out[k] = String(v);
    });
    return out;
};

export const mesApi = {
    machines: async (): Promise<Machine[]> => (await api.get('/uns/machines')).data ?? [],

    orders: async (f: { status?: string; asset_id?: number; q?: string } = {}, custom: CustomQuery = {}): Promise<ProductionOrder[]> =>
        (await api.get('/production-orders', { params: { ...q(f), ...custom } })).data ?? [],
    /** A page of the list (the next with the cursor of the one before). */
    ordersPage: (f: { status?: string; asset_id?: number; q?: string } = {}, custom: CustomQuery = {}, cursor?: string): Promise<Page<ProductionOrder>> =>
        getPage<ProductionOrder>('/production-orders', { ...q(f), ...custom }, cursor),
    order: async (id: number): Promise<OrderSummary> => (await api.get(`/production-orders/${id}`)).data,
    current: async (assetId: number): Promise<OrderSummary | null> => {
        const d = (await api.get('/production-orders/current', { params: { asset_id: assetId } })).data;
        return d && d.order ? (d as OrderSummary) : null;
    },
    createOrder: async (o: OrderInput): Promise<ProductionOrder> => (await api.post('/production-orders', o)).data,
    updateOrder: async (id: number, o: OrderInput): Promise<ProductionOrder> => (await api.put(`/production-orders/${id}`, o)).data,
    deleteOrder: async (id: number) => { await api.delete(`/production-orders/${id}`); },
    action: async (id: number, action: OrderAction, reason = ''): Promise<ProductionOrder> =>
        (await api.post(`/production-orders/${id}/actions`, { action, reason })).data,
    quantity: async (id: number, q: QuantityEntry): Promise<ProductionOrder> =>
        (await api.post(`/production-orders/${id}/quantities`, q)).data,

    downtime: async (f: { asset_id?: number; unjustified?: boolean; open?: boolean; from?: string; to?: string; limit?: number } = {}, custom: CustomQuery = {}): Promise<DowntimeEvent[]> =>
        (await api.get('/downtime/events', { params: { ...q(f), ...custom } })).data ?? [],
    downtimePage: (f: { asset_id?: number; unjustified?: boolean; open?: boolean; from?: string; to?: string } = {}, custom: CustomQuery = {}, cursor?: string): Promise<Page<DowntimeEvent>> =>
        getPage<DowntimeEvent>('/downtime/events', { ...q(f), ...custom }, cursor),
    recordDowntime: async (d: { asset_id: number; start_at: string; end_at: string; reason_id?: number; comment?: string; custom?: CustomValues }): Promise<DowntimeEvent> =>
        (await api.post('/downtime/events', d)).data,
    justify: async (id: number, reasonId: number, comment = '', custom?: CustomValues): Promise<DowntimeEvent> =>
        (await api.put(`/downtime/events/${id}/justify`, { reason_id: reasonId, comment, custom })).data,
    editDowntime: async (id: number, d: { start_at?: string; end_at?: string; reason: string }): Promise<DowntimeEvent> =>
        (await api.put(`/downtime/events/${id}`, d)).data,
    splitDowntime: async (id: number, at: string, reason = ''): Promise<DowntimeEvent[]> =>
        (await api.post(`/downtime/events/${id}/split`, { at, reason })).data,
    voidDowntime: async (id: number, reason: string) => { await api.post(`/downtime/events/${id}/void`, { reason }); },
    downtimeChanges: async (f: { event_id?: number; asset_id?: number; from?: string; limit?: number }): Promise<DowntimeChange[]> =>
        (await api.get('/downtime/changes', { params: q(f) })).data ?? [],
    microStops: async (f: { asset_id?: number; from?: string; to?: string }): Promise<MicroStops[]> =>
        (await api.get('/downtime/micro-stops', { params: q(f) })).data ?? [],
    productionReport: async (f: { group_by: ReportGroup; asset_id?: number; order_id?: number; from?: string; to?: string }): Promise<ProductionReport> =>
        (await api.get('/production-orders/report', { params: q(f) })).data,
    scrapReasons: async (all = false): Promise<ScrapReason[]> => (await api.get('/production-orders/scrap-reasons', { params: all ? { all: '1' } : {} })).data ?? [],
    saveScrapReason: async (r: Partial<ScrapReason>): Promise<ScrapReason> =>
        r.id ? (await api.put(`/production-orders/scrap-reasons/${r.id}`, r)).data : (await api.post('/production-orders/scrap-reasons', r)).data,
    deleteScrapReason: async (id: number) => { await api.delete(`/production-orders/scrap-reasons/${id}`); },
    seedScrapReasons: async () => (await api.post('/production-orders/scrap-reasons/seed')).data,
    productionRoles: async (): Promise<ProductionRoleOf[]> => (await api.get('/production-orders/roles')).data ?? [],
    addProductionRole: async (userId: number, role: ProductionRole, areaId?: number) =>
        (await api.post('/production-orders/roles', { user_id: userId, role, area_id: areaId ?? null })).data,
    removeProductionRole: async (id: number) => { await api.delete(`/production-orders/roles/${id}`); },
    reasons: async (): Promise<{ reasons: Reason[]; oee_losses: string[] }> => (await api.get('/downtime/reasons')).data,
    saveReason: async (r: Partial<Reason>): Promise<Reason> =>
        r.id ? (await api.put(`/downtime/reasons/${r.id}`, r)).data : (await api.post('/downtime/reasons', r)).data,
    deleteReason: async (id: number) => { await api.delete(`/downtime/reasons/${id}`); },
    seedReasons: async () => (await api.post('/downtime/reasons/seed')).data,
    detectors: async (): Promise<Detector[]> => (await api.get('/downtime/detectors')).data ?? [],
    saveDetector: async (d: Partial<Detector>): Promise<Detector> => (await api.put('/downtime/detectors', d)).data,
    deleteDetector: async (id: number) => { await api.delete(`/downtime/detectors/${id}`); },
    pareto: async (f: { group_by?: string; asset_id?: number; shift_id?: number; from?: string; to?: string }): Promise<ParetoResult> =>
        (await api.get('/downtime/pareto', { params: q(f) })).data,
    reliability: async (f: { asset_id?: number; from?: string; to?: string }): Promise<Reliability> =>
        (await api.get('/downtime/reliability', { params: q(f) })).data,

    characteristics: async (): Promise<Characteristic[]> => (await api.get('/quality/characteristics')).data ?? [],
    saveCharacteristic: async (c: Partial<Characteristic>): Promise<Characteristic> =>
        c.id ? (await api.put(`/quality/characteristics/${c.id}`, c)).data : (await api.post('/quality/characteristics', c)).data,
    deleteCharacteristic: async (id: number) => { await api.delete(`/quality/characteristics/${id}`); },
    chart: async (id: number, f: { from?: string; to?: string; limit?: number } = {}): Promise<ChartData> =>
        (await api.get(`/quality/characteristics/${id}/chart`, { params: q(f) })).data,
    addSample: async (id: number, s: SampleInput): Promise<SampleResult> =>
        (await api.post(`/quality/characteristics/${id}/samples`, s)).data,
    setBaseline: async (id: number, from: string, to: string): Promise<Characteristic> =>
        (await api.post(`/quality/characteristics/${id}/baseline`, { from, to })).data,
    due: async (assetId?: number): Promise<Characteristic[]> =>
        (await api.get('/quality/due', { params: q({ asset_id: assetId }) })).data ?? [],

    lotsPage: (f: { q?: string; kind?: string } = {}, custom: CustomQuery = {}, cursor?: string): Promise<Page<Lot>> =>
        getPage<Lot>('/traceability/lots', { ...q(f), ...custom }, cursor),
    lots: async (f: { q?: string; kind?: string } = {}, custom: CustomQuery = {}): Promise<Lot[]> =>
        (await api.get('/traceability/lots', { params: { ...q(f), ...custom } })).data ?? [],
    lot: async (id: number): Promise<{ lot: Lot; links: LotLink[] }> => (await api.get(`/traceability/lots/${id}`)).data,
    /** A change (id) keeps what it leaves out; seen_status: refused (lot_moved) when the lot has another state by now. */
    saveLot: async (l: Partial<Lot> & { seen_status?: string }): Promise<Lot> =>
        l.id ? (await api.put(`/traceability/lots/${l.id}`, l)).data : (await api.post('/traceability/lots', l)).data,
    deleteLot: async (id: number) => { await api.delete(`/traceability/lots/${id}`); },
    /** create_lot: a consumed code nobody received becomes a lot, of lot_quantity when it is known; override: why quality has a refused lot consumed. */
    addLink: async (l: { kind: 'consumed' | 'produced'; order_id: number; lot_id?: number; lot_code?: string; item?: string; quantity: number; uom?: string; create_lot?: boolean; lot_quantity?: number; override?: string }): Promise<LotLink> =>
        (await api.post('/traceability/links', l)).data,
    deleteLink: async (id: number) => { await api.delete(`/traceability/links/${id}`); },
    trace: async (id: number, direction: 'forward' | 'backward'): Promise<TraceResponse> =>
        (await api.get(`/traceability/lots/${id}/trace`, { params: { direction } })).data,

    erpFields: async (): Promise<{
        orders: string[]; confirmations: string[]; directory: string;
        /** The organization's custom fields a mapping can name (custom.<key>). */
        custom_orders?: { field: string; label: string; type: string }[];
        custom_operations?: { field: string; label: string; type: string }[];
    }> => (await api.get('/erp/fields')).data,
    connectors: async (): Promise<Connector[]> => (await api.get('/erp/connectors')).data ?? [],
    testConnector: async (id: number): Promise<ConnectionTest> => (await api.post(`/erp/connectors/${id}/test`, {}, { timeout: 120000 })).data,
    erpMessages: async (f: { status?: string; connector_id?: number; q?: string; before?: number; limit?: number }): Promise<ErpMessage[]> =>
        (await api.get('/erp/messages', { params: q(f) })).data ?? [],
    resendErpMessage: async (id: number): Promise<ErpMessage> => (await api.post(`/erp/messages/${id}/resend`, {}, { timeout: 120000 })).data,
    settleErpMessage: async (id: number, d: { external_id: string; note: string }): Promise<ErpMessage> => (await api.post(`/erp/messages/${id}/settle`, d)).data,
    erpImportErrors: async (connectorId?: number): Promise<ErpImportError[]> =>
        (await api.get('/erp/import-errors', { params: q({ connector_id: connectorId }) })).data ?? [],
    dismissErpImportError: async (id: number) => { await api.delete(`/erp/import-errors/${id}`); },
    erpPresets: async (): Promise<ErpPreset[]> => (await api.get('/erp/presets')).data ?? [],
    saveConnector: async (c: Partial<Connector>): Promise<Connector> =>
        c.id ? (await api.put(`/erp/connectors/${c.id}`, c)).data : (await api.post('/erp/connectors', c)).data,
    deleteConnector: async (id: number) => { await api.delete(`/erp/connectors/${id}`); },
    runConnector: async (id: number): Promise<{ results: RunResult[] }> => (await api.post(`/erp/connectors/${id}/run`, {}, { timeout: 120000 })).data,
    importCSV: async (id: number, file: File): Promise<RunResult> => {
        const form = new FormData();
        form.append('file', file);
        return (await api.post(`/erp/connectors/${id}/import`, form, { headers: { 'Content-Type': 'multipart/form-data' }, timeout: 120000 })).data;
    },
    exportCSV: async (id: number, mark: boolean): Promise<Blob> =>
        (await api.get(`/erp/connectors/${id}/export.csv`, { params: mark ? { mark: 'true' } : {}, responseType: 'blob' })).data,
    runs: async (id: number): Promise<ErpRun[]> => (await api.get(`/erp/connectors/${id}/runs`)).data ?? [],
};
