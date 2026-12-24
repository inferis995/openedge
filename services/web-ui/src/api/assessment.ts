import api from './client';

// OT security assessments (module assessment of the Sicurezza OT pack,
// docs/modules/ASSESSMENT.md). Every call names the organization it works in: an
// assessor runs the assessments of the organizations it is assigned to,
// which need not be its own, so the header is per call and not the
// navigation's selected organization. The sign-off may ask for an
// electronic signature (428): the API client opens the signature dialog.

export interface Text { it: string; en: string }
export type AnswerValue = '' | 'yes' | 'partial' | 'no' | 'na';
export type AssessmentStatus = 'in_progress' | 'review' | 'frozen';
export type Horizon = 'quick_win' | '3_months' | '12_months';
export type ActionStatus = 'open' | 'in_progress' | 'done' | 'cancelled';
export type Level = 'high' | 'medium' | 'low';

export interface Ref { source: string; ref: string; uncertain?: boolean; note?: string }
export interface Source { key: string; title: string; url?: string; note?: Text; uncertain?: boolean }
export interface Domain { key: string; name: Text; description?: Text }
/** Entity types of D.Lgs. 138/2024: a catalog may ask some questions to one only (acn_base). */
export type EntityType = 'important' | 'essential';
export interface Measure { key: string; name: Text }
/** Where in OpenEdge the evidence of a requirement is; module empty: a page that is always there. */
export interface EvidenceLink { module?: string; page: string; label: Text }

export interface Question {
    id: string;
    domain: string;
    refs: Ref[];
    sl?: number;
    weight: number;
    answer: 'ynp' | 'maturity';
    text: Text;
    guidance: Text;
    evidence: Text;
    remediation: Text;
    effort: 'low' | 'medium' | 'high';
    cost: 'low' | 'medium' | 'high';
    uncertain?: boolean;
    custom?: boolean;
    measure?: string;
    applies_to?: EntityType[];
    openedge_evidence?: EvidenceLink[];
}

export interface Framework {
    key: string;
    version: string;
    name: Text;
    description: Text;
    zone_scoped: boolean;
    notes: Text;
    sources: Source[];
    domains: Domain[];
    questions: Question[];
    measures?: Measure[];
    score_note?: Text;
    text_note?: Text;
    entity_type?: EntityType;
}

export interface FrameworkSummary {
    key: string; version: string; name: Text; description: Text; zone_scoped: boolean; notes: Text;
    sources: Source[]; domains: Domain[]; questions: number; uncertain: number; custom: number;
    measures?: number; score_note?: Text;
    /** Questions per entity type, for a catalog whose questions depend on it. */
    by_entity?: Record<EntityType, number>;
}

export interface Scope { site_ids: number[]; area_ids: number[]; lines: string[]; description?: string }
export interface Zone { id: number; name: string; description: string; sl_target: number; scope: Scope; zone_ref?: number }

export interface Answer {
    framework: string;
    question_id: string;
    zone_id: number;
    value: AnswerValue;
    maturity?: number | null;
    notes: string;
    flagged: boolean;
    skipped: boolean;
    carried: boolean;
    answered_by?: string;
    answered_at?: string;
    version: number;
    evidence: number;
    comments: number;
}

export interface Tally {
    compliance: number | null;
    maturity: number | null;
    applicable: number;
    answered: number;
    na: number;
    flagged: number;
    coverage: number;
}

export interface DomainScore extends Tally { key: string; name: Text }
export interface FRLevel extends Tally { fr: string; name: Text; sl_target: number; sl_achieved: number }
export interface ZoneScore extends Tally { zone_id: number; name: string; sl_target: number; frs: FRLevel[] }
/** The requirements of a baseline by their answer (acn_base): met out of 87 or 116. */
export interface Requirements { total: number; met: number; partial: number; not_met: number; na: number; open: number }
export interface FrameworkScore extends Tally { key: string; version: string; name: Text; domains: DomainScore[]; zones?: ZoneScore[]; requirements?: Requirements }

export interface Gap {
    framework: string; question_id: string; zone_id: number; zone?: string; domain: string; domain_name: Text; text: Text; refs: Ref[];
    value: AnswerValue; maturity?: number; score: number; gap: number; weight: number; risk: number; level: Level;
    effort: string; cost: string; effort_days: number; horizon: Horizon; remediation: Text; notes?: string; sl?: number;
}

export interface Score {
    overall: Tally;
    frameworks: FrameworkScore[];
    gaps: Gap[] | null;
    roadmap: { key: Horizon; gaps: number; effort_days: number; risk: number }[];
    effort_days: number;
    unanswered: number;
}

export interface SummaryFigures {
    compliance: number | null; maturity: number | null; coverage: number; answered: number; applicable: number;
    unanswered: number; gaps: number; high_gaps: number; effort_days: number; frameworks: Record<string, number | null>;
}

export interface Approval { kind: 'signature' | 'approval'; signature_id?: number; by: string; name: string; meaning?: string; note?: string }

export interface Assessment {
    id: number;
    org_id: number;
    organization: string;
    number: string;
    title: string;
    status: AssessmentStatus;
    scope: Scope;
    method: string;
    language: 'it' | 'en';
    lead_user_id?: number;
    lead: string;
    assessors: string[];
    previous_id?: number;
    previous_number?: string;
    started_at: string;
    submitted_at?: string;
    submitted_by?: string;
    frozen_at?: string;
    frozen_by?: string;
    approval?: Approval;
    snapshot_id?: number;
    snapshot_hash?: string;
    summary: SummaryFigures;
    frameworks: {
        key: string; version: string; name: Text; zone_scoped: boolean; questions: number; latest: string;
        entity_type?: EntityType; measures?: number; score_note?: Text;
    }[];
    zones: Zone[];
    created_by: string;
    created_at: string;
    updated_at: string;
    can_write: boolean;
}

export interface Interview {
    assessment: Assessment;
    frameworks: Framework[];
    zones: Zone[];
    answers: Answer[];
    score: Score;
    /** The modules named by the evidence links that are on for the organization (missing in a copy kept by an older version). */
    evidence_modules?: string[];
}

export interface AnswerInput {
    framework: string;
    question_id: string;
    zone_id: number;
    value?: AnswerValue;
    maturity?: number;
    notes?: string;
    flagged?: boolean;
    skipped?: boolean;
    client_at?: string;
}

export interface SaveResult {
    saved: Answer[];
    conflicts: { key: string; stored: Answer }[];
    summary: SummaryFigures;
}

export interface Evidence {
    id: number; framework: string; question_id: string; zone_id: number; filename: string; content_type: string;
    size: number; sha256: string; note: string; client_id?: string; uploaded_by: string; uploaded_at: string;
}

export interface Comment { id: number; framework: string; question_id: string; zone_id: number; body: string; by: string; at: string }

export interface RemediationAction {
    id: number; source: string; assessment_id?: number; assessment_number?: string; framework?: string; question_id?: string; zone?: string;
    title: string; description: string; owner_id?: number; owner: string; due_at?: string; status: ActionStatus; horizon: Horizon | '';
    risk: number; effort_days: number; notes: string; overdue: boolean; created_by: string; created_at: string; done_at?: string;
}

export interface GapRow extends Gap { key: string; action?: RemediationAction }

export interface Delta {
    previous_id: number; previous_number: string; before: number | null; after: number | null; change: number | null;
    gaps_before: number; gaps_after: number;
    domains: { framework: string; domain: string; name: Text; before: number | null; after: number | null; change: number | null }[];
    improved: { framework: string; question_id: string; zone?: string; text: Text; before: string; after: string; change: number }[];
    worsened: { framework: string; question_id: string; zone?: string; text: Text; before: string; after: string; change: number }[];
    sl?: { zone: string; fr: string; before: number; after: number }[];
}

export interface OrgOverview {
    org_id: number; name: string; assessments: number; in_progress: number; latest?: Assessment;
    trend: { id: number; number: string; at: string; compliance: number | null; frameworks: Record<string, number | null> }[];
    open_actions: number; overdue_actions: number; open_gaps: number; high_gaps: number;
}

export interface Me {
    role: string; global_admin: boolean; home_org_id?: number; org_id?: number; writer?: boolean;
    organizations: { id: number; name: string }[]; assigned: { id: number; name: string }[];
    /** The organization's entity type in its NIS2 profile; empty when nobody recorded it. */
    entity_type?: EntityType | '';
}

export interface Assignment { user_id: number; username: string; full_name: string; role: string; home_org?: string; created_by: string; created_at: string }
export interface CustomQuestion { id: number; framework: string; active: boolean; question: Question; created_by: string; updated_at: string }

export interface CreateInput {
    title: string;
    frameworks: string[];
    zones?: { name: string; sl_target: number; description?: string }[];
    sl_target?: number;
    scope?: Partial<Scope>;
    method?: string;
    language?: 'it' | 'en';
    assessors?: string[];
    entity_type?: EntityType;
}

const h = (org: number | null | undefined) => (org ? { headers: { 'X-Organization-ID': String(org) } } : {});
const base = '/assessments';

export const assessmentApi = {
    me: (org?: number | null) => api.get<Me>(`${base}/me`, h(org)).then((r) => r.data),
    frameworks: (org: number) => api.get<FrameworkSummary[]>(`${base}/frameworks`, h(org)).then((r) => r.data),
    framework: (org: number, key: string) => api.get<Framework>(`${base}/frameworks/${key}`, h(org)).then((r) => r.data),
    dashboard: (org: number | null, all: boolean) =>
        api.get<OrgOverview[]>(`${base}/dashboard`, { ...h(org), params: all ? { scope: 'all' } : {} }).then((r) => r.data),
    list: (org: number, status?: string) => api.get<Assessment[]>(base, { ...h(org), params: status ? { status } : {} }).then((r) => r.data),
    create: (org: number, body: CreateInput) => api.post<Assessment>(base, body, h(org)).then((r) => r.data),
    get: (org: number, id: number) => api.get<Assessment>(`${base}/${id}`, h(org)).then((r) => r.data),
    update: (org: number, id: number, body: Record<string, unknown>) => api.put<Assessment>(`${base}/${id}`, body, h(org)).then((r) => r.data),
    remove: (org: number, id: number) => api.delete(`${base}/${id}`, h(org)),
    interview: (org: number, id: number) => api.get<Interview>(`${base}/${id}/interview`, h(org)).then((r) => r.data),
    saveAnswers: (org: number, id: number, answers: AnswerInput[]) =>
        api.put<SaveResult>(`${base}/${id}/answers`, { answers }, { ...h(org), timeout: 20000 }).then((r) => r.data),
    score: (org: number, id: number) => api.get<Score>(`${base}/${id}/score`, h(org)).then((r) => r.data),
    gaps: (org: number, id: number) =>
        api.get<{ gaps: GapRow[]; roadmap: Score['roadmap']; effort_days: number }>(`${base}/${id}/gaps`, h(org)).then((r) => r.data),
    delta: (org: number, id: number) => api.get<Delta>(`${base}/${id}/delta`, h(org)).then((r) => r.data),
    comments: (org: number, id: number, key?: { framework: string; question_id: string; zone_id: number }) =>
        api.get<Comment[]>(`${base}/${id}/comments`, { ...h(org), params: key ?? {} }).then((r) => r.data),
    addComment: (org: number, id: number, c: { framework: string; question_id: string; zone_id: number; body: string }) =>
        api.post<Comment>(`${base}/${id}/comments`, c, h(org)).then((r) => r.data),
    evidence: (org: number, id: number) => api.get<Evidence[]>(`${base}/${id}/evidence`, h(org)).then((r) => r.data),
    uploadEvidence: (org: number, id: number, form: FormData) =>
        api.post<Evidence>(`${base}/${id}/evidence`, form, { headers: { 'X-Organization-ID': String(org), 'Content-Type': 'multipart/form-data' }, timeout: 120000 })
            .then((r) => r.data),
    evidenceBlob: (org: number, id: number, eid: number) =>
        api.get<Blob>(`${base}/${id}/evidence/${eid}`, { ...h(org), responseType: 'blob' }).then((r) => r.data),
    deleteEvidence: (org: number, id: number, eid: number) => api.delete(`${base}/${id}/evidence/${eid}`, h(org)),
    submit: (org: number, id: number) => api.post<Assessment>(`${base}/${id}/submit`, {}, h(org)).then((r) => r.data),
    reopen: (org: number, id: number) => api.post<Assessment>(`${base}/${id}/reopen`, {}, h(org)).then((r) => r.data),
    freeze: (org: number, id: number, note: string) => api.post<Assessment>(`${base}/${id}/freeze`, { note }, { ...h(org), timeout: 60000 }).then((r) => r.data),
    reassess: (org: number, id: number) => api.post<Assessment>(`${base}/${id}/reassess`, {}, h(org)).then((r) => r.data),
    report: (org: number, id: number, params: { kind: 'executive' | 'technical'; lang: 'it' | 'en'; format?: 'pdf' | 'xlsx' }) =>
        api.get<Blob>(`${base}/${id}/report.pdf`, { ...h(org), params, responseType: 'blob', timeout: 120000 }).then((r) => r.data),
    exportFile: (org: number, id: number, format: 'csv' | 'xlsx' | 'json', params: { what?: 'answers' | 'gaps'; lang?: string }) =>
        api.get<Blob>(`${base}/${id}/export.${format}`, { ...h(org), params, responseType: 'blob', timeout: 120000 }).then((r) => r.data),
    actionsFromGaps: (org: number, id: number, body: { keys?: string[]; owner_id?: number; min_risk?: number }) =>
        api.post<RemediationAction[]>(`${base}/${id}/actions`, body, h(org)).then((r) => r.data),
    actions: (org: number, params: { assessment_id?: number; status?: string; mine?: boolean; overdue?: boolean }) =>
        api.get<RemediationAction[]>(`${base}/actions`, { ...h(org), params }).then((r) => r.data),
    updateAction: (org: number, aid: number, body: Partial<{ title: string; description: string; owner_id: number; due_at: string; status: ActionStatus; notes: string }>) =>
        api.put<RemediationAction>(`${base}/actions/${aid}`, body, h(org)).then((r) => r.data),
    createAction: (org: number, body: { title: string; owner_id?: number; due_at?: string; description?: string }) =>
        api.post<RemediationAction>(`${base}/actions`, body, h(org)).then((r) => r.data),
    deleteAction: (org: number, aid: number) => api.delete(`${base}/actions/${aid}`, h(org)),
    people: (org: number) => api.get<{ id: number; name: string; role: string }[]>(`${base}/people`, h(org)).then((r) => r.data),
    assignments: (org: number) => api.get<Assignment[]>(`${base}/assignments`, h(org)).then((r) => r.data),
    assign: (org: number, userId: number) => api.post(`${base}/assignments`, { user_id: userId }, h(org)),
    unassign: (org: number, userId: number) => api.delete(`${base}/assignments/${userId}`, h(org)),
    customQuestions: (org: number) => api.get<CustomQuestion[]>(`${base}/custom-questions`, h(org)).then((r) => r.data),
    saveCustom: (org: number, body: { framework: string; active: boolean; question: Partial<Question> }, id?: number) =>
        (id ? api.put<CustomQuestion>(`${base}/custom-questions/${id}`, body, h(org)) : api.post<CustomQuestion>(`${base}/custom-questions`, body, h(org))).then((r) => r.data),
    deleteCustom: (org: number, id: number) => api.delete(`${base}/custom-questions/${id}`, h(org)),
    verify: (org: number) => api.get<{ snapshots: number; head: string; valid: boolean; break?: { snapshot_id: number; kind: string; detail: string } }>(`${base}/snapshots/verify`, h(org)).then((r) => r.data),
};
