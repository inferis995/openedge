import api from './client';
import { getPage, type Page } from './page';
import type { CustomQuery, CustomValues } from './customFields';

// Non-conformities and CAPA (module quality_nc, docs/modules/QUALITY_NC.md). A
// switched-off module answers 403 module_disabled. Approving a disposition
// and closing a CAPA may ask for an electronic signature (428): the API
// client opens the signature dialog and sends the request again.

export type NcStatus = 'open' | 'investigating' | 'disposition' | 'approved' | 'closed' | 'cancelled';
export type NcSource = 'spc' | 'sample_failed' | 'lot_quarantine' | 'operator' | 'customer' | 'supplier' | 'audit' | 'internal';
export type Severity = 'minor' | 'major' | 'critical';
export type Decision = 'use_as_is' | 'rework' | 'repair' | 'scrap' | 'return_to_supplier';
export type NcAction = 'assign' | 'investigate' | 'approve' | 'reject' | 'close' | 'cancel';
export type SixM = 'man' | 'machine' | 'method' | 'material' | 'measurement' | 'environment';

export const NC_STATUSES: NcStatus[] = ['open', 'investigating', 'disposition', 'approved', 'closed', 'cancelled'];
export const MANUAL_SOURCES: NcSource[] = ['operator', 'customer', 'supplier', 'audit', 'internal'];
export const ALL_SOURCES: NcSource[] = ['spc', 'sample_failed', 'lot_quarantine', ...MANUAL_SOURCES];
export const SEVERITIES: Severity[] = ['minor', 'major', 'critical'];
export const DECISIONS: Decision[] = ['use_as_is', 'rework', 'repair', 'scrap', 'return_to_supplier'];
export const SIX_M: SixM[] = ['man', 'machine', 'method', 'material', 'measurement', 'environment'];

export interface Cost { scrap: number; rework: number; return: number; other: number; total: number }

export interface NcDefect { defect_id: number; code?: string; name?: string; category?: SixM; qty: number }

export interface DispositionLine { id?: number; decision: Decision; qty: number; cost: number; notes?: string }

export interface Attachment { id: number; filename: string; content_type: string; size: number; uploaded_by: string; uploaded_at: string }

export interface NcEvent { at: string; by: string; action: string; from?: string; to?: string; note?: string; details?: Record<string, unknown> }

export interface Ref { id: number; number: string; title: string; status: string }

export interface LotEffect {
    lot_id: number; lot_code: string; qty_before: number; qty_after: number; scrapped: number; returned: number;
    status_before: string; status_after: string; held: boolean;
}

export interface NonConformity {
    id: number;
    number: string;
    title: string;
    description: string;
    source: NcSource;
    source_ref?: string;
    severity: Severity;
    status: NcStatus;
    order_id?: number; order_code?: string;
    operation_id?: number; operation_name?: string;
    lot_id?: number; lot_code?: string; lot_status?: string; lot_qty?: number;
    asset_id?: number; asset?: string;
    characteristic_id?: number; characteristic?: string;
    sample_id?: number;
    article: string; supplier: string; customer: string;
    qty_affected: number; uom: string; unit_cost: number; other_cost: number;
    cost: Cost;
    containment: string;
    owner_id?: number; owner?: string;
    due_at?: string; overdue: boolean;
    occurrences: number; last_occurred_at: string;
    proposed_by_id?: number;
    approved_by?: string; approved_at?: string; approval_signature_id?: number;
    lot_effect?: LotEffect;
    closed_by?: string; closed_at?: string;
    created_by: string; created_at: string; updated_at: string;
    custom: CustomValues;
    defects: NcDefect[];
    dispositions?: DispositionLine[];
    attachments?: Attachment[];
    events?: NcEvent[];
    capas?: Ref[];
}

export interface NcInput {
    title?: string; description?: string; source?: NcSource; severity?: Severity;
    order_id?: number | null; operation_id?: number | null; lot_id?: number | null; lot_code?: string; asset_id?: number | null;
    article?: string; supplier?: string; customer?: string; qty_affected?: number; uom?: string; unit_cost?: number; other_cost?: number;
    containment?: string; owner_id?: number | null; due_at?: string | null;
    defects?: { defect_id?: number; code?: string; qty: number }[];
    custom?: CustomValues;
}

export interface Defect { id: number; code: string; name: string; category: SixM; severity: Severity; active: boolean }

export interface Person { id: number; username: string; name: string }

export interface QualitySettings {
    auto_spc: boolean; auto_sample_failed: boolean; auto_lot_quarantine: boolean; quarantine_on_open: boolean;
    auto_severity: Severity; due_days: Record<string, number>; escalate_after_days: number; two_person: boolean;
    effectiveness_days: number; currency: string; attachment_max_kb: number;
}

export interface RoleAssignment { id: number; user_id: number; username: string; name: string; role: string; area_id?: number; area?: string }

export type CapaStatus = 'open' | 'analysis' | 'actions' | 'verification' | 'closed' | 'cancelled';
export type CapaTransition = 'analyze' | 'plan' | 'verify' | 'effectiveness' | 'close' | 'cancel';
export type ActionKind = 'containment' | 'corrective' | 'preventive';

export const CAPA_STATUSES: CapaStatus[] = ['open', 'analysis', 'actions', 'verification', 'closed', 'cancelled'];

export interface Why { question: string; answer: string }

export interface CapaAction {
    id: number; capa_id: number; kind: ActionKind; description: string; owner_id?: number; owner?: string; due_at?: string; overdue: boolean;
    status: 'open' | 'done' | 'cancelled'; evidence: string; done_by?: string; done_at?: string; created_at: string; attachments?: Attachment[];
}

export interface Capa {
    id: number; number: string; title: string; kind: 'corrective' | 'preventive'; status: CapaStatus;
    problem: string; team: string[]; containment: string; whys: Why[]; ishikawa: Partial<Record<SixM, string[]>>; root_cause: string;
    owner_id?: number; owner?: string; due_at?: string; overdue: boolean;
    effectiveness_days: number; effectiveness_due_at?: string; effectiveness_result: '' | 'effective' | 'not_effective';
    effectiveness_notes: string; effectiveness_by?: string; effectiveness_at?: string;
    recognition: string; close_signature_id?: number; closed_by?: string; closed_at?: string;
    created_by: string; created_at: string; updated_at: string; custom: CustomValues;
    actions_open: number; actions_done: number; ncs: Ref[]; actions?: CapaAction[]; attachments?: Attachment[];
}

export interface CapaInput {
    title?: string; kind?: 'corrective' | 'preventive'; problem?: string; team?: string[]; containment?: string; whys?: Why[];
    ishikawa?: Partial<Record<SixM, string[]>>; root_cause?: string; owner_id?: number | null; due_at?: string | null;
    effectiveness_days?: number; recognition?: string; nc_ids?: number[]; custom?: CustomValues;
}

export interface ParetoBar { key: string; label: string; count: number; qty: number; cost: number; share: number; cumulative: number }

export interface QualityKpis {
    from: string; to: string; currency: string;
    opened: number; closed: number; open_now: number; overdue_now: number;
    by_source: Record<string, number>; by_severity: Record<string, number>;
    avg_days_to_close: number | null; qty_affected: number;
    copq: Cost; copq_by_month: { month: string; cost: Cost; ncs: number; qty: number }[];
    capa_opened: number; capa_closed: number; capa_open_now: number; capa_overdue_now: number;
    capa_on_time: number; capa_on_time_rate: number | null;
    actions_done: number; actions_on_time: number; actions_on_time_rate: number | null;
    effective: number; checked: number; effectiveness_rate: number | null;
}

export interface NcFilter {
    status?: string; source?: string; severity?: string; asset_id?: number; lot_id?: number; order_id?: number;
    mine?: boolean; overdue?: boolean; q?: string; from?: string; to?: string;
}

function params(f: Record<string, string | number | boolean | undefined>) {
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(f)) {
        if (v === undefined || v === '' || v === false || v === 0) continue;
        out[k] = v === true ? '1' : String(v);
    }
    return out;
}

export const qualityApi = {
    me: async (): Promise<{ user_id: number; manager: boolean; admin: boolean }> => (await api.get('/nc/me')).data,
    settings: async (): Promise<QualitySettings> => (await api.get('/nc/settings')).data,
    saveSettings: async (s: QualitySettings): Promise<QualitySettings> => (await api.put('/nc/settings', s)).data,
    people: async (): Promise<Person[]> => (await api.get('/nc/people')).data,
    managers: async (): Promise<RoleAssignment[]> => (await api.get('/nc/managers')).data,
    addManager: async (userId: number) => (await api.post('/nc/managers', { user_id: userId })).data,
    removeManager: async (id: number) => { await api.delete(`/nc/managers/${id}`); },
    defects: async (all = false): Promise<Defect[]> => (await api.get('/nc/defects', { params: all ? { all: '1' } : {} })).data,
    saveDefect: async (d: Partial<Defect>): Promise<Defect> =>
        d.id ? (await api.put(`/nc/defects/${d.id}`, d)).data : (await api.post('/nc/defects', d)).data,
    deleteDefect: async (id: number): Promise<{ deactivated: boolean }> => (await api.delete(`/nc/defects/${id}`)).data,
    seedDefects: async (): Promise<{ added: number }> => (await api.post('/nc/defects/seed')).data,
    listPage: (f: NcFilter = {}, custom: CustomQuery = {}, cursor?: string): Promise<Page<NonConformity>> =>
        getPage<NonConformity>('/nc', { ...params(f as Record<string, string | number | boolean | undefined>), ...custom }, cursor),
    list: async (f: NcFilter = {}, custom: CustomQuery = {}): Promise<NonConformity[]> =>
        (await api.get('/nc', { params: { ...params(f as Record<string, string | number | boolean | undefined>), ...custom } })).data,
    get: async (id: number): Promise<NonConformity> => (await api.get(`/nc/${id}`)).data,
    create: async (n: NcInput): Promise<NonConformity> => (await api.post('/nc', n)).data,
    update: async (id: number, n: NcInput): Promise<NonConformity> => (await api.put(`/nc/${id}`, n)).data,
    remove: async (id: number) => { await api.delete(`/nc/${id}`); },
    propose: async (id: number, lines: DispositionLine[], note = ''): Promise<NonConformity> =>
        (await api.put(`/nc/${id}/disposition`, { lines, note })).data,
    act: async (id: number, action: NcAction, extra: { note?: string; owner_id?: number; due_at?: string } = {}): Promise<NonConformity> =>
        (await api.post(`/nc/${id}/actions`, { action, ...extra })).data,
    attach: async (path: string, file: File): Promise<Attachment> => {
        const fd = new FormData();
        fd.append('file', file);
        return (await api.post(`${path}/attachments`, fd, { headers: { 'Content-Type': 'multipart/form-data' }, timeout: 60_000 })).data;
    },
    attachmentBlob: async (path: string, att: number): Promise<Blob> =>
        (await api.get(`${path}/attachments/${att}`, { responseType: 'blob' })).data,
    removeAttachment: async (path: string, att: number) => { await api.delete(`${path}/attachments/${att}`); },
    kpis: async (from?: string, to?: string): Promise<QualityKpis> => (await api.get('/nc/kpis', { params: params({ from, to }) })).data,
    pareto: async (groupBy: string, metric: string, from?: string, to?: string): Promise<{ bars: ParetoBar[] }> =>
        (await api.get('/nc/pareto', { params: params({ group_by: groupBy, metric, from, to }) })).data,
    capasPage: (f: { status?: string; mine?: boolean; overdue?: boolean; nc_id?: number; q?: string } = {}, cursor?: string): Promise<Page<Capa>> =>
        getPage<Capa>('/capa', params(f), cursor),
    capas: async (f: { status?: string; mine?: boolean; overdue?: boolean; nc_id?: number; q?: string } = {}): Promise<Capa[]> =>
        (await api.get('/capa', { params: params(f) })).data,
    capa: async (id: number): Promise<Capa> => (await api.get(`/capa/${id}`)).data,
    createCapa: async (c: CapaInput): Promise<Capa> => (await api.post('/capa', c)).data,
    updateCapa: async (id: number, c: CapaInput): Promise<Capa> => (await api.put(`/capa/${id}`, c)).data,
    transition: async (id: number, action: CapaTransition, extra: { result?: string; notes?: string } = {}): Promise<Capa> =>
        (await api.post(`/capa/${id}/transition`, { action, ...extra })).data,
    saveAction: async (capa: number, a: Partial<CapaAction>): Promise<CapaAction> =>
        a.id ? (await api.put(`/capa/${capa}/actions/${a.id}`, a)).data : (await api.post(`/capa/${capa}/actions`, a)).data,
    removeAction: async (capa: number, id: number) => { await api.delete(`/capa/${capa}/actions/${id}`); },
    report8D: async (id: number, lang: string): Promise<Blob> =>
        (await api.get(`/capa/${id}/8d.pdf`, { params: { lang }, responseType: 'blob', timeout: 60_000 })).data,
};
