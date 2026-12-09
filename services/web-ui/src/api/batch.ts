import api from './client';

// ISA-88 batch control (docs/modules/BATCH.md): equipment classes, master recipes
// with their versions, batches. A request that needs an electronic
// signature (approval, release, and the commands when the organization
// wants it) opens the signature dialog by itself (api/client.ts).

export type BatchState = 'idle' | 'running' | 'held' | 'paused' | 'stopping' | 'aborting' | 'complete' | 'stopped' | 'aborted';
export type BatchCommand = 'start' | 'hold' | 'restart' | 'pause' | 'resume' | 'stop' | 'abort';
export type VersionStatus = 'draft' | 'review' | 'approved' | 'obsolete';
export type VersionAction = 'submit' | 'reject' | 'approve' | 'obsolete';
export type CompletionMode = 'download' | 'tag' | 'confirm' | 'timer';

export interface Unit {
    asset_id: number;
    asset_name?: string;
    tags: Record<string, number>;
    tag_names?: Record<string, string>;
    busy?: string;
}

export interface EquipmentClass {
    id: number;
    name: string;
    description: string;
    tag_keys: string[];
    units: Unit[];
}

export interface FormulaParam {
    key: string;
    name: string;
    unit?: string;
    type: 'number' | 'text' | 'bool';
    default: string;
    min?: number | null;
    max?: number | null;
    fixed?: boolean;
}

export interface Material {
    key: string;
    name: string;
    article: string;
    direction: 'input' | 'output';
    quantity: number;
    uom: string;
    phase?: string;
    tolerance_pct?: number;
    lot_kind?: string;
}

export interface Write {
    tag?: string;
    tag_id?: number;
    value: string;
}

export interface Condition {
    tag?: string;
    tag_id?: number;
    op: '==' | '!=' | '>' | '>=' | '<' | '<=';
    value: string;
}

export interface RecordField {
    key: string;
    name: string;
    unit?: string;
    min?: number | null;
    max?: number | null;
    required?: boolean;
}

export interface Phase {
    key: string;
    name: string;
    parallel?: boolean;
    after?: string[];
    instructions?: string;
    parameters?: Write[];
    condition?: Condition | null;
    complete: { mode: CompletionMode; condition?: Condition | null; seconds?: number; seconds_param?: string; prompt?: string };
    record?: RecordField[];
    timeout_s?: number;
    on_hold?: Write[];
    on_restart?: Write[];
    on_stop?: Write[];
    on_abort?: Write[];
}

export interface Operation {
    key: string;
    name: string;
    parallel?: boolean;
    phases: Phase[];
}

export interface UnitProcedure {
    key: string;
    name: string;
    equipment_class_id: number;
    parallel?: boolean;
    operations: Operation[];
}

export interface Procedure {
    formula: FormulaParam[];
    materials: Material[];
    unit_procedures: UnitProcedure[];
}

export interface VersionInfo {
    id: number;
    version: number;
    status: VersionStatus;
    updated_at: string;
    approved_at?: string;
    approved_by?: string;
}

export interface Recipe {
    id: number;
    code: string;
    name: string;
    product: string;
    description: string;
    created_by?: string;
    created_at: string;
    updated_at: string;
    approved?: VersionInfo;
    latest?: VersionInfo;
    versions?: VersionInfo[];
}

export interface Version {
    id: number;
    recipe_id: number;
    recipe_code: string;
    recipe_name: string;
    product: string;
    version: number;
    status: VersionStatus;
    procedure: Procedure;
    batch_size: number;
    uom: string;
    notes: string;
    content_hash: string;
    created_by: string;
    created_at: string;
    updated_at: string;
    submitted_by?: string;
    submitted_at?: string;
    approved_by?: string;
    approved_at?: string;
    signature_id?: number;
    obsoleted_at?: string;
    batches: number;
    problems: string[];
}

export interface HistoryEntry {
    id: number;
    version: number;
    action: string;
    from: string;
    to: string;
    comment?: string;
    content_hash?: string;
    signature_id?: number;
    by: string;
    at: string;
}

export interface Change {
    path: string;
    kind: 'added' | 'removed' | 'changed';
    from?: unknown;
    to?: unknown;
}

export interface PhaseRun {
    id: number;
    key: string;
    name: string;
    up_key: string;
    up_name: string;
    op_key: string;
    op_name: string;
    seq: number;
    asset_id?: number;
    asset_name?: string;
    predecessors: string[];
    state: BatchState;
    download: 'none' | 'pending' | 'sending' | 'done' | 'failed';
    started_at?: string;
    ended_at?: string;
    run_seconds: number;
    /** How long it has run so far, held time left out. */
    elapsed: number;
    timed_out: boolean;
    records: Record<string, string>;
    confirmed_by?: string;
    definition: Phase;
    waiting: boolean;
}

export interface Parameter {
    key: string;
    name: string;
    unit: string;
    type: string;
    value: string;
    default: string;
    min?: number;
    max?: number;
    fixed: boolean;
    source: 'default' | 'override';
}

export interface MaterialRecord {
    id: number;
    lot_id?: number;
    lot_code: string;
    quantity: number;
    uom: string;
    phase_key?: string;
    by: string;
    at: string;
}

export interface MaterialLine {
    key: string;
    name: string;
    article: string;
    direction: 'input' | 'output';
    phase?: string;
    uom: string;
    planned: number;
    actual: number;
    tolerance_pct: number;
    records: MaterialRecord[];
}

export interface Deviation {
    id: number;
    batch_id: number;
    phase_key?: string;
    kind: string;
    severity: 'minor' | 'major' | 'critical';
    description: string;
    status: 'open' | 'closed';
    opened_by: string;
    opened_at: string;
    closed_by?: string;
    closed_at?: string;
    resolution?: string;
}

export interface Batch {
    id: number;
    code: string;
    recipe_id: number;
    recipe_code: string;
    recipe_name: string;
    product: string;
    version_id: number;
    version: number;
    order_id?: number;
    order_code?: string;
    status: BatchState;
    size: number;
    uom: string;
    units: Record<string, number>;
    unit_names: Record<string, string>;
    planned_start?: string;
    created_by: string;
    created_at: string;
    started_by?: string;
    started_at?: string;
    ended_at?: string;
    released_by?: string;
    released_at?: string;
    release_signature_id?: number;
    ebr_seq: number;
    ebr_hash: string;
    allowed: BatchCommand[];
    phases_done: number;
    phases_total: number;
    progress: number;
    open_deviations: number;
    prompts: number;
    phases?: PhaseRun[];
    parameters?: Parameter[];
    materials?: MaterialLine[];
    deviations?: Deviation[];
    procedure?: Procedure;
}

export interface BatchEvent {
    id: number;
    seq: number;
    kind: string;
    phase_key?: string;
    by: string;
    at: string;
    data: Record<string, unknown>;
    prev_hash: string;
    hash: string;
}

export interface Verification {
    ok: boolean;
    events: number;
    head: string;
    broken_at?: number;
    reason?: string;
}

export interface BatchInput {
    recipe_id: number;
    version?: number;
    code?: string;
    order_id?: number;
    size?: number;
    units?: Record<string, number>;
    parameters?: Record<string, string>;
    planned_start?: string;
}

export const batchApi = {
    // Equipment
    classes: async (): Promise<EquipmentClass[]> => (await api.get('/batch-equipment/classes')).data ?? [],
    saveClass: async (c: Partial<EquipmentClass> & { id?: number }): Promise<EquipmentClass> => {
        const body = { name: c.name, description: c.description, tag_keys: c.tag_keys, units: c.units };
        return c.id ? (await api.put(`/batch-equipment/classes/${c.id}`, body)).data : (await api.post('/batch-equipment/classes', body)).data;
    },
    deleteClass: async (id: number) => { await api.delete(`/batch-equipment/classes/${id}`); },

    // Recipes
    recipes: async (q = ''): Promise<Recipe[]> => (await api.get('/batch-recipes', { params: q ? { q } : {} })).data ?? [],
    recipe: async (id: number): Promise<{ recipe: Recipe; history: HistoryEntry[] }> => (await api.get(`/batch-recipes/${id}`)).data,
    createRecipe: async (r: { code: string; name: string; product?: string; description?: string; batch_size?: number; uom?: string }): Promise<{ recipe: Recipe; version: Version }> =>
        (await api.post('/batch-recipes', r)).data,
    updateRecipe: async (id: number, r: { name: string; product?: string; description?: string }): Promise<Recipe> =>
        (await api.put(`/batch-recipes/${id}`, r)).data,
    deleteRecipe: async (id: number) => { await api.delete(`/batch-recipes/${id}`); },
    version: async (id: number, v: number): Promise<Version> => (await api.get(`/batch-recipes/${id}/versions/${v}`)).data,
    saveVersion: async (id: number, v: number, body: { procedure?: Procedure; batch_size?: number; uom?: string; notes?: string }): Promise<Version> =>
        (await api.put(`/batch-recipes/${id}/versions/${v}`, body)).data,
    newVersion: async (id: number, from?: number): Promise<Version> => (await api.post(`/batch-recipes/${id}/versions`, from ? { from } : {})).data,
    deleteVersion: async (id: number, v: number) => { await api.delete(`/batch-recipes/${id}/versions/${v}`); },
    versionAction: async (id: number, v: number, action: VersionAction, comment = ''): Promise<Version> =>
        (await api.post(`/batch-recipes/${id}/versions/${v}/actions`, { action, comment })).data,
    compare: async (id: number, a: number, b: number): Promise<{ changes: Change[] }> =>
        (await api.get(`/batch-recipes/${id}/compare`, { params: { a, b } })).data,
    validate: async (procedure: Procedure): Promise<string[]> => (await api.post('/batch-recipes/validate', { procedure })).data?.problems ?? [],

    // Batches
    batches: async (p: { status?: string; recipe_id?: number; asset_id?: number; q?: string } = {}): Promise<Batch[]> =>
        (await api.get('/batches', { params: p })).data ?? [],
    active: async (asset: number): Promise<Batch[]> => (await api.get('/batches/active', { params: { asset_id: asset } })).data ?? [],
    batch: async (id: number): Promise<Batch> => (await api.get(`/batches/${id}`)).data,
    create: async (b: BatchInput): Promise<Batch> => (await api.post('/batches', b)).data,
    command: async (id: number, command: BatchCommand, reason = ''): Promise<Batch> =>
        (await api.post(`/batches/${id}/commands`, { command, reason })).data,
    setParameters: async (id: number, values: Record<string, string>, reason: string): Promise<Batch> =>
        (await api.put(`/batches/${id}/parameters`, { values, reason })).data,
    confirm: async (id: number, phase: string, values: Record<string, string>, comment = ''): Promise<Batch> =>
        (await api.post(`/batches/${id}/phases/${encodeURIComponent(phase)}/confirm`, { values, comment })).data,
    material: async (id: number, m: { material: string; lot_code?: string; lot_id?: number; quantity: number; phase?: string }): Promise<Batch> =>
        (await api.post(`/batches/${id}/materials`, m)).data,
    addDeviation: async (id: number, d: { description: string; severity: string; phase?: string }): Promise<Deviation> =>
        (await api.post(`/batches/${id}/deviations`, d)).data,
    closeDeviation: async (id: number, dev: number, resolution: string): Promise<Deviation> =>
        (await api.post(`/batches/${id}/deviations/${dev}/close`, { resolution })).data,
    comment: async (id: number, text: string, phase = '') => (await api.post(`/batches/${id}/comments`, { text, phase })).data,
    record: async (id: number): Promise<{ events: BatchEvent[]; verification: Verification }> => (await api.get(`/batches/${id}/record`)).data,
    release: async (id: number, comment = ''): Promise<Batch> => (await api.post(`/batches/${id}/release`, { comment })).data,
    reportPdf: async (id: number, lang: string): Promise<Blob> =>
        (await api.get(`/batches/${id}/report.pdf`, { params: { lang }, responseType: 'blob', timeout: 60_000 })).data,
};
