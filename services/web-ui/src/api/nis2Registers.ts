import api from './client';
import type { ServiceLevel, Text } from './incidents';

// The NIS2 registers (module nis2_registers of the Sicurezza OT pack,
// docs/modules/NIS2_REGISTERS.md): what the national authority asks an entity
// to show. Like the incidents, every call names the organization it works in.

/** Days are plain dates (YYYY-MM-DD); an empty string is "none". */
export type Day = string;

export interface Ref { source: string; ref: string; uncertain?: boolean; note?: string }
export interface Item { key: string; title: Text; description?: Text; ref?: Ref }
export interface DocType { key: string; title: Text; codes: string[]; review_months?: number; ref: Ref }
export interface MacroArea { key: string; title: Text; categories: Record<string, Category> }
export type Category = 'high' | 'medium' | 'low' | 'minimal';

export interface Catalog {
    version: string; updated: string; disclaimer: Text;
    sources: { key: string; title: string; url?: string; note?: string; uncertain?: boolean }[];
    document_types: DocType[]; review_ref: Ref; relevance: Item[]; clauses: Item[]; role_groups: Item[]; categories: Item[];
    models: { key: number; title: Text; description: Text }[]; macro_ref: Ref; macro_areas: MacroArea[];
}
export interface Person { id: number; username: string; name: string }
export interface Meta {
    catalog: Catalog; people: Person[]; sites: { id: number; name: string }[]; assets: { id: number; name: string }[];
    assets_on: boolean; incidents_on: boolean;
}

export interface Settings {
    listed_on: Day; acn_model: number; reminders: boolean | null; reminders_on: boolean; alert_days: number[]; alert_overdue: boolean;
    entity_type: string; alert_channels: string[]; csirt_name: string; service_levels: ServiceLevel[]; entity_name: string;
}

export interface Summary {
    today: Day; overdue: number; due_30: number; duties: Record<string, number>;
    expected_documents: number; approved_documents: number; missing_documents: string[]; documents: number;
    suppliers: number; relevant_suppliers: number; suppliers_to_assess: number; supplier_reviews_overdue: number;
    trained: number; without_training: number; services: number; listed: boolean; reminders_on: boolean;
}

export type DeadlineKind = 'duty' | 'document' | 'supplier' | 'contract' | 'training';
export interface Deadline {
    kind: DeadlineKind; item: string; title: Text; detail?: string; from?: Day; due: Day; days_left: number; overdue: boolean;
    owner_id: number | null; owner_name: string;
}

export interface FileRef { id: number; filename: string; content_type: string; size: number; sha256: string; uploaded_by: string; uploaded_at: string }

export type DutyState = 'upcoming' | 'open' | 'overdue' | 'done' | 'not_applicable' | 'no_date';
export type DutyStatus = 'todo' | 'done' | 'not_applicable';
export interface Duty {
    key: string; occurrence: string; custom_id?: number; rule: string; title: Text; description: Text; refs: Ref[]; uncertain?: boolean;
    from: Day; due: Day; state: DutyState; days_left?: number; late?: boolean; record_id?: number; status: DutyStatus; reason: string;
    owner_id: number | null; owner_name: string; event_on?: Day; event_note?: string; done_on: Day; done_by: string; note: string; reference: string;
    updated_by?: string; receipts: FileRef[];
}
export type DutyInput = Partial<Pick<Duty, 'status' | 'reason' | 'owner_id' | 'done_on' | 'done_by' | 'note' | 'reference'>>;
export interface CustomDutyInput {
    title: string; description: string; reference: string; recurrence: 'once' | 'yearly'; start_on: Day; due_on: Day; owner_id: number | null; ended: boolean;
}
export type CustomDuty = CustomDutyInput & { id: number };

export interface Version {
    id: number; document_id: number; version: string; state: 'draft' | 'approved' | 'superseded'; title?: string; location: string; change_note: string;
    created_by: string; created_at: string; file: FileRef | null; approver_name?: string; approver_role?: string; approved_on?: Day; approval_note?: string;
    approval_kind?: 'approval' | 'signature'; signature_name?: string; signature_meaning?: string; recorded_by?: string; recorded_at?: string;
}
export interface DocumentInput {
    doc_type: string; type_label: string; title: string; owner_id: number | null; measure_codes: string[]; next_review_on: Day; note: string; retired: boolean;
}
export interface RegDocument extends DocumentInput {
    id: number; owner_name: string; versions: Version[]; state: '' | 'draft' | 'approved' | 'superseded'; review_overdue: boolean; updated_by?: string;
}
export interface VersionInput { version: string; location: string; change_note: string }
export interface ApprovalInput { approver_name: string; approver_role: string; approved_on: Day; note: string; next_review_on: Day | null }

export type Relevance = '' | 'ict' | 'non_fungible' | 'none';
export interface SupplierInput {
    name: string; tax_code: string; vat_number: string; country: string; cpv_codes: string[]; relevance: Relevance; relevance_reason: string;
    services: string; remote_access: boolean; remote_note: string; contact_name: string; contact_email: string; contact_phone: string;
    contract_ref: string; contract_end: Day; clauses: Record<string, string>; owner_id: number | null; next_review_on: Day; note: string; ended: boolean;
    asset_ids?: number[];
}
export type Outcome = 'acceptable' | 'actions' | 'not_acceptable';
export interface Review { id: number; reviewed_on: Day; outcome: Outcome; note: string; reviewed_by: string; created_at: string }
export interface Supplier extends Omit<SupplierInput, 'asset_ids'> {
    id: number; owner_name: string; assets: { id: number; name: string }[]; last_review: Review | null; clauses_done: number; review_overdue: boolean; reviews?: Review[];
}
export interface ImportResult {
    dry_run: boolean; rows: number; created: number; updated: number; columns: string[]; ignored: string[] | null; errors: { row: number; name: string; error: string }[] | null;
}

export type RoleGroup = 'management' | 'staff' | 'specialist';
export interface TrainingInput {
    user_id: number | null; person_name: string; role_group: RoleGroup; course: string; provider: string; held_on: Day; expires_on: Day;
    hours: number | null; verified: string; note: string; left: boolean;
}
export interface Training extends TrainingInput { id: number; files: FileRef[]; valid: boolean }
export interface Coverage {
    groups: { group: RoleGroup; title: Text; people: number; valid: number; expired: string[] | null }[]; users: number; without: string[] | null;
}

export interface ServiceInput {
    name: string; description: string; macro_area: string; category: '' | Category; category_reason: string; rto_hours: number | null; rpo_hours: number | null;
    level_name: string; new_level?: { measure: string; threshold: string }; note: string; site_ids: number[];
}
export interface Service extends Omit<ServiceInput, 'site_ids' | 'new_level'> {
    id: number; preassigned: '' | Category; level: ServiceLevel | null; sites: { id: number; name: string }[];
}

const h = (org: number | null | undefined) => (org ? { headers: { 'X-Organization-ID': String(org) } } : {});
const base = '/nis2-registers';
const blob = (org: number, path: string, params?: Record<string, string>) =>
    api.get<Blob>(`${base}${path}`, { ...h(org), params, responseType: 'blob' }).then((r) => r.data);
const upload = <T>(org: number, path: string, file: File, params?: Record<string, string | boolean>) => {
    const form = new FormData();
    form.append('file', file);
    return api.post<T>(`${base}${path}`, form, { headers: { 'X-Organization-ID': String(org), 'Content-Type': 'multipart/form-data' }, params, timeout: 180000 }).then((r) => r.data);
};
/** Creates a record, or changes the one with this id: only the fields sent change. */
const save = <T>(org: number, path: string, body: unknown, id?: number) =>
    (id ? api.put<T>(`${base}${path}/${id}`, body, h(org)) : api.post<T>(`${base}${path}`, body, h(org))).then((r) => r.data);
const get = <T>(org: number, path: string, params?: Record<string, unknown>) => api.get<T>(`${base}${path}`, { ...h(org), params }).then((r) => r.data);
const dutyPath = (d: Pick<Duty, 'key' | 'occurrence'>) => `/duties/${encodeURIComponent(d.key)}/${encodeURIComponent(d.occurrence)}`;

export const nis2RegistersApi = {
    me: (org: number) => get<{ manager: boolean; member: boolean; user_id: number; name: string }>(org, '/me'),
    meta: (org: number) => get<Meta>(org, '/meta'),
    summary: (org: number) => get<Summary>(org, '/summary'),
    deadlines: (org: number, days: number) => get<Deadline[]>(org, '/deadlines', { days }),
    settings: (org: number) => get<Settings>(org, '/settings'),
    saveSettings: (org: number, body: Partial<Pick<Settings, 'listed_on' | 'acn_model' | 'reminders' | 'alert_days' | 'alert_overdue'>>) =>
        api.put<Settings>(`${base}/settings`, body, h(org)).then((r) => r.data),

    duties: (org: number) => get<Duty[]>(org, '/duties'),
    saveDuty: (org: number, d: Pick<Duty, 'key' | 'occurrence'>, body: DutyInput) => api.put<Duty>(`${base}${dutyPath(d)}`, body, h(org)).then((r) => r.data),
    addReceipt: (org: number, d: Pick<Duty, 'key' | 'occurrence'>, file: File) => upload<FileRef>(org, `${dutyPath(d)}/receipts`, file),
    receipt: (org: number, d: Pick<Duty, 'key' | 'occurrence'>, id: number) => blob(org, `${dutyPath(d)}/receipts/${id}`),
    removeReceipt: (org: number, d: Pick<Duty, 'key' | 'occurrence'>, id: number) => api.delete(`${base}${dutyPath(d)}/receipts/${id}`, h(org)),
    addChange: (org: number, body: { happened_on: Day; note: string; owner_id: number | null }) =>
        api.post(`${base}/changes`, { duty: 'change_14d', ...body }, h(org)).then((r) => r.data),
    removeChange: (org: number, d: Pick<Duty, 'key' | 'occurrence'>) =>
        api.delete(`${base}/changes/${encodeURIComponent(d.key)}/${encodeURIComponent(d.occurrence)}`, h(org)),
    customDuties: (org: number) => get<CustomDuty[]>(org, '/custom-duties'),
    saveCustomDuty: (org: number, body: CustomDutyInput, id?: number) => save<{ id: number }>(org, '/custom-duties', body, id),
    removeCustomDuty: (org: number, id: number) => api.delete(`${base}/custom-duties/${id}`, h(org)),

    documents: (org: number) => get<RegDocument[]>(org, '/documents'),
    saveDocument: (org: number, body: DocumentInput, id?: number) => save<RegDocument>(org, '/documents', body, id),
    removeDocument: (org: number, id: number) => api.delete(`${base}/documents/${id}`, h(org)),
    saveVersion: (org: number, doc: number, body: VersionInput, id?: number) => save<{ id: number }>(org, `/documents/${doc}/versions`, body, id),
    removeVersion: (org: number, doc: number, id: number) => api.delete(`${base}/documents/${doc}/versions/${id}`, h(org)),
    putVersionFile: (org: number, doc: number, id: number, file: File) => upload<FileRef>(org, `/documents/${doc}/versions/${id}/file`, file),
    versionFile: (org: number, doc: number, id: number) => blob(org, `/documents/${doc}/versions/${id}/file`),
    // The client asks for the electronic signature itself when the server wants one.
    approve: (org: number, doc: number, id: number, body: ApprovalInput) =>
        api.post(`${base}/documents/${doc}/versions/${id}/approve`, body, h(org)).then((r) => r.data),

    suppliers: (org: number) => get<Supplier[]>(org, '/suppliers'),
    supplier: (org: number, id: number) => get<Supplier>(org, `/suppliers/${id}`),
    saveSupplier: (org: number, body: SupplierInput, id?: number) => save<Supplier>(org, '/suppliers', body, id),
    removeSupplier: (org: number, id: number) => api.delete(`${base}/suppliers/${id}`, h(org)),
    addReview: (org: number, id: number, body: { reviewed_on: Day; outcome: Outcome; note: string; reviewed_by: string; next_review_on: Day }) =>
        api.post(`${base}/suppliers/${id}/reviews`, body, h(org)).then((r) => r.data),
    exportSuppliers: (org: number, columns: 'acn' | 'full', lang: string) => blob(org, '/suppliers/export', { columns, lang }),
    importSuppliers: (org: number, file: File, dryRun: boolean) => upload<ImportResult>(org, '/suppliers/import', file, { dry_run: dryRun }),

    training: (org: number) => get<Training[]>(org, '/training'),
    coverage: (org: number) => get<Coverage>(org, '/training/coverage'),
    saveTraining: (org: number, body: TrainingInput, id?: number) => save<Training>(org, '/training', body, id),
    removeTraining: (org: number, id: number) => api.delete(`${base}/training/${id}`, h(org)),
    addTrainingFile: (org: number, id: number, file: File) => upload<FileRef>(org, `/training/${id}/files`, file),
    trainingFile: (org: number, id: number, fid: number) => blob(org, `/training/${id}/files/${fid}`),
    removeTrainingFile: (org: number, id: number, fid: number) => api.delete(`${base}/training/${id}/files/${fid}`, h(org)),

    services: (org: number) => get<Service[]>(org, '/services'),
    saveService: (org: number, body: ServiceInput, id?: number) => save<Service>(org, '/services', body, id),
    removeService: (org: number, id: number) => api.delete(`${base}/services/${id}`, h(org)),
    exportServices: (org: number, columns: 'acn' | 'full', lang: string) => blob(org, '/services/export', { columns, lang }),

    report: (org: number, lang: string, format: 'pdf' | 'xlsx') => blob(org, '/report.pdf', { lang, format }),
};
