import api from './client';

// NIS2 incidents (module nis2_incidents of the Sicurezza OT pack,
// docs/modules/NIS2_INCIDENTS.md). Every call names the organization it works in:
// a consultant in an organization's incident team works there without
// being one of its users (like the assessment pages).

export interface Text { it: string; en: string }
/** The reports to the CSIRT, then the two notices that go to somebody else. */
export type Stage = 'early_warning' | 'notification' | 'intermediate' | 'progress' | 'final' | 'gdpr' | 'recipients';
export type IncidentStatus = 'open' | 'investigating' | 'contained' | 'recovered' | 'closed' | 'dismissed';
export type Severity = 'low' | 'medium' | 'high' | 'critical';
export type DeadlineState = 'pending' | 'overdue' | 'met' | 'late' | 'waiting' | 'condition' | 'to_send';
export type Answer = 'yes' | 'no' | 'unknown';
export type Phase = 'containment' | 'eradication' | 'recovery' | 'lessons';

export interface Deadline {
    stage: Stage;
    due_at?: string;
    provisional?: boolean;
    state: DeadlineState;
    submitted_at?: string;
    remaining_seconds?: number;
    basis: string;
    required: boolean;
}

export interface Impact {
    services_disrupted?: string;
    users_affected?: number;
    duration_minutes?: number;
    geographic_spread?: '' | 'local' | 'regional' | 'national' | 'cross_border';
    financial_eur?: number;
    cross_border?: boolean;
    cross_border_states?: string[];
    safety?: '' | 'none' | 'potential' | 'actual';
    safety_note?: string;
    malicious?: '' | Answer;
    notes?: string;
    /** The incident's class in ACN's own taxonomy (TC-ACN), free text. */
    acn_class?: string;
    /** A personal data breach (GDPR Art. 33); no_risk: documented, not notified. */
    personal_data?: '' | Answer | 'no_risk';
    personal_data_aware_at?: string;
    personal_data_note?: string;
    personal_data_consequences?: string;
    personal_data_delay?: string;
    /** The notice to the recipients of the services. */
    recipients_notice?: '' | Answer;
    recipients_who?: string;
    recipients_advice?: string;
}

/** A threshold set in advance to say when an incident is significant. */
export interface ServiceLevel { kind: 'service' | 'access'; name: string; measure: string; threshold: string }

export interface IOC { type: string; value: string; note?: string }
export interface Asset { id?: number; kind: 'service' | 'site' | 'asset' | 'system'; label: string; site_id?: number; asset_id?: number; note?: string }
export interface Lessons {
    summary?: string; root_cause?: string; what_worked?: string; improve?: string;
    gaps?: { framework?: string; question_id?: string; note: string }[];
}
export interface Suggestion { verdict: 'significant' | 'not_significant' | 'to_assess'; reasons: string[]; unknown: string[] }

export interface ReportRef {
    id: number; stage: Stage; language: string; sha256: string; submitted_at: string; submitted_by: string; channel: string;
    protocol: string; recipient: string; note: string; drill: boolean; audit_seq?: number; audit_hash?: string; created_at: string;
}

export interface Incident {
    id: number;
    org_id: number;
    number: string;
    title: string;
    description: string;
    status: IncidentStatus;
    severity: Severity;
    category: string;
    subcategory: string;
    root_cause: string;
    significant: boolean | null;
    significance: { answers?: Record<string, Answer>; rationale?: string; suggestion?: Suggestion };
    significance_by?: string;
    significance_at?: string;
    drill: boolean;
    occurred_at?: string;
    detected_at: string;
    aware_at: string;
    resolved_at?: string;
    closed_at?: string;
    intermediate_requested_at?: string;
    intermediate_due_at?: string;
    reporter: string;
    reporter_contact: string;
    handler_user_id?: number;
    handler?: string;
    affected: { services?: string; description?: string };
    impact: Impact;
    iocs: IOC[];
    lessons: Lessons;
    source: string;
    source_ref: Record<string, unknown>;
    alarm_event_id?: number;
    assessment_id?: number;
    assessment_number?: string;
    created_by: string;
    created_at: string;
    updated_at: string;
    assets: Asset[];
    deadlines: Deadline[];
    next_deadline?: Deadline;
    reports?: ReportRef[];
    timezone?: string;
}

export interface TimelineEvent { id: number; at: string; kind: string; text: string; details: Record<string, unknown>; by: string }
export interface Evidence { id: number; filename: string; content_type: string; size: number; sha256: string; note: string; uploaded_by: string; uploaded_at: string }
export interface Action {
    id: number; phase: Phase; title: string; description: string; owner_id?: number; owner: string; due_at?: string;
    status: 'open' | 'in_progress' | 'done' | 'cancelled'; notes: string; overdue: boolean; created_by: string; created_at: string; done_at?: string;
}

export interface Category { key: string; name: Text; description?: Text; types: { key: string; name: Text }[] }
export interface Taxonomy { key: string; name: Text; source: string; source_url?: string; note: Text; categories: Category[]; root_causes: Category[] }
export interface Criterion {
    key: string; group: 'directive' | 'acn' | 'ir2690'; text: Text; ref: string; uncertain?: boolean; binding: boolean; essential_only?: boolean; note?: Text;
}
export interface StageInfo { key: Stage; name: Text; ref: string; what: Text }
export interface Meta {
    taxonomy: Taxonomy; default_taxonomy: Taxonomy; criteria: Criterion[]; stages: StageInfo[]; statuses: IncidentStatus[]; severities: Severity[];
    phases: Phase[]; ioc_types: string[]; event_kinds: string[]; channels: string[]; alert_channels: string[]; entity_type: string;
    service_levels?: ServiceLevel[];
}

export interface DraftField { key: string; label: string; value: string; required: boolean; missing: boolean; hint?: string }
export interface Draft {
    format: string; stage: Stage; stage_name: string; reference: string; purpose: string; language: 'it' | 'en'; number: string; drill: boolean;
    due_at?: string; timezone: string; recipient: string; entity: DraftField[]; fields: DraftField[]; missing: string[]; complete: boolean;
    generated_at: string; evidence: { filename: string; sha256: string; size: number }[]; disclaimer: string;
}

export interface Settings {
    org_id: number; org_name: string; legal_name: string; entity_type: '' | 'essential' | 'important' | 'not_in_scope'; sector: string; subsector: string;
    acn_code: string; vat_number: string; contact_name: string; contact_email: string; contact_phone: string; language: 'it' | 'en';
    csirt_name: string; csirt_email: string; csirt_phone: string; csirt_substitutes: string; dpo_contact: string; service_levels: ServiceLevel[];
    alert_hours: number[]; alert_channels: string[]; alert_overdue: boolean; taxonomy: Taxonomy; taxonomy_custom: boolean; updated_by?: string; updated_at?: string;
}

export interface TeamMember { user_id: number; username: string; full_name: string; email: string; role: string; external: boolean; officer: boolean; contact: boolean }

export interface Durations { n: number; mean_minutes: number; median_minutes: number; max_minutes: number }
export interface KPIs {
    from: string; to: string; total: number; open: number; significant: number; drills: number;
    by_category: Record<string, number>; by_severity: Record<string, number>; by_status: Record<string, number>; by_root_cause: Record<string, number>;
    time_to_detect?: Durations; time_to_awareness?: Durations; time_to_notify: Record<string, Durations>;
    deadlines: Record<string, { met: number; late: number; overdue: number; met_rate?: number }>;
}

export interface StoredReport extends ReportRef {
    snapshot: { format: string; draft: Draft; submission: { at: string; by: string; channel: string; protocol: string; recipient: string; note?: string } };
    valid: boolean; in_audit: boolean;
}

export type IncidentInput = Partial<Omit<Incident, 'id' | 'org_id' | 'number' | 'deadlines' | 'next_deadline' | 'reports'>> & { note?: string };

const h = (org: number | null | undefined) => (org ? { headers: { 'X-Organization-ID': String(org) } } : {});
const base = '/incidents';

export const incidentsApi = {
    me: (org: number) => api.get<{ manager: boolean; member: boolean; user_id: number; name: string }>(`${base}/me`, h(org)).then((r) => r.data),
    meta: (org: number) => api.get<Meta>(`${base}/meta`, h(org)).then((r) => r.data),
    settings: (org: number) => api.get<Settings>(`${base}/settings`, h(org)).then((r) => r.data),
    saveSettings: (org: number, body: Partial<Settings> & { reset_taxonomy?: boolean }) => api.put<Settings>(`${base}/settings`, body, h(org)).then((r) => r.data),
    team: (org: number) => api.get<TeamMember[]>(`${base}/team`, h(org)).then((r) => r.data),
    setTeam: (org: number, userId: number, body: { officer: boolean; contact: boolean }) =>
        api.put<TeamMember[]>(`${base}/team/${userId}`, body, h(org)).then((r) => r.data),
    removeTeam: (org: number, userId: number) => api.delete(`${base}/team/${userId}`, h(org)),
    people: (org: number) => api.get<{ id: number; username: string; name: string }[]>(`${base}/people`, h(org)).then((r) => r.data),
    kpis: (org: number, params?: { from?: string; to?: string }) => api.get<KPIs>(`${base}/kpis`, { ...h(org), params }).then((r) => r.data),
    suggest: (org: number, answers: Record<string, Answer>) => api.post<Suggestion>(`${base}/significance/suggest`, { answers }, h(org)).then((r) => r.data),
    list: (org: number, params?: { status?: string; drill?: boolean; q?: string }) => api.get<Incident[]>(base, { ...h(org), params }).then((r) => r.data),
    create: (org: number, body: IncidentInput) => api.post<Incident>(base, body, h(org)).then((r) => r.data),
    fromAlarm: (org: number, alarmEventId: number, body: IncidentInput = {}) =>
        api.post<Incident>(`${base}/from-alarm`, { ...body, alarm_event_id: alarmEventId }, h(org)).then((r) => r.data),
    get: (org: number, id: number) => api.get<Incident>(`${base}/${id}`, h(org)).then((r) => r.data),
    update: (org: number, id: number, body: IncidentInput) => api.put<Incident>(`${base}/${id}`, body, h(org)).then((r) => r.data),
    remove: (org: number, id: number) => api.delete(`${base}/${id}`, h(org)),
    significance: (org: number, id: number, body: { answers: Record<string, Answer>; significant?: boolean; rationale?: string }) =>
        api.put<Incident>(`${base}/${id}/significance`, body, h(org)).then((r) => r.data),
    requestIntermediate: (org: number, id: number, body: { requested_at?: string; due_at: string; note?: string }) =>
        api.post<Incident>(`${base}/${id}/intermediate-request`, body, h(org)).then((r) => r.data),
    timeline: (org: number, id: number) => api.get<TimelineEvent[]>(`${base}/${id}/timeline`, h(org)).then((r) => r.data),
    addEvent: (org: number, id: number, body: { kind: string; text: string; at?: string }) =>
        api.post<TimelineEvent>(`${base}/${id}/timeline`, body, h(org)).then((r) => r.data),
    evidence: (org: number, id: number) => api.get<Evidence[]>(`${base}/${id}/evidence`, h(org)).then((r) => r.data),
    uploadEvidence: (org: number, id: number, form: FormData) =>
        api.post<Evidence>(`${base}/${id}/evidence`, form, { headers: { 'X-Organization-ID': String(org), 'Content-Type': 'multipart/form-data' }, timeout: 180000 })
            .then((r) => r.data),
    evidenceBlob: (org: number, id: number, eid: number) =>
        api.get<Blob>(`${base}/${id}/evidence/${eid}`, { ...h(org), responseType: 'blob' }).then((r) => r.data),
    deleteEvidence: (org: number, id: number, eid: number) => api.delete(`${base}/${id}/evidence/${eid}`, h(org)),
    actions: (org: number, id: number) => api.get<Action[]>(`${base}/${id}/actions`, h(org)).then((r) => r.data),
    saveAction: (org: number, id: number, body: Partial<Omit<Action, 'id' | 'owner' | 'overdue' | 'created_by' | 'created_at'>>, aid?: number) =>
        (aid ? api.put<Action>(`${base}/${id}/actions/${aid}`, body, h(org)) : api.post<Action>(`${base}/${id}/actions`, body, h(org))).then((r) => r.data),
    deleteAction: (org: number, id: number, aid: number) => api.delete(`${base}/${id}/actions/${aid}`, h(org)),
    draft: (org: number, id: number, stage: Stage, lang?: string) =>
        api.get<Draft>(`${base}/${id}/drafts/${stage}`, { ...h(org), params: lang ? { lang } : {} }).then((r) => r.data),
    draftPdf: (org: number, id: number, stage: Stage, lang?: string) =>
        api.get<Blob>(`${base}/${id}/drafts/${stage}/report.pdf`, { ...h(org), params: lang ? { lang } : {}, responseType: 'blob', timeout: 120000 }).then((r) => r.data),
    reports: (org: number, id: number) => api.get<ReportRef[]>(`${base}/${id}/reports`, h(org)).then((r) => r.data),
    submit: (org: number, id: number, body: { stage: Stage; language?: string; submitted_at?: string; protocol?: string; channel?: string; recipient?: string; note?: string }) =>
        api.post<ReportRef>(`${base}/${id}/reports`, body, { ...h(org), timeout: 60000 }).then((r) => r.data),
    report: (org: number, id: number, rid: number) => api.get<StoredReport>(`${base}/${id}/reports/${rid}`, h(org)).then((r) => r.data),
    reportPdf: (org: number, id: number, rid: number) =>
        api.get<Blob>(`${base}/${id}/reports/${rid}/report.pdf`, { ...h(org), responseType: 'blob', timeout: 120000 }).then((r) => r.data),
    exportJson: (org: number, id: number) => api.get<Blob>(`${base}/${id}/export.json`, { ...h(org), responseType: 'blob' }).then((r) => r.data),
};
