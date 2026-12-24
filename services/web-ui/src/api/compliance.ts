import api from './client';

// The Compliance pack (docs/modules/COMPLIANCE.md): the audit trail and its hash
// chain (data_integrity), electronic signatures, their settings, the
// account policy and access reviews (esignature), retention, integrity
// proofs, the validation pack, and HACCP (haccp). A switched-off module
// answers 403 module_disabled.
//
// An action that needs a signature answers 428 signature_required: the API
// client opens the signature dialog and sends the request again with the
// signature (lib/signature.ts) — no page has to handle it.

export interface ChainBreak {
    seq: number;
    id: number;
    kind: string;
    expected?: string;
    found?: string;
}

export interface ChainHead {
    org_id: number;
    seq: number;
    hash: string;
    purged_through_seq: number;
}

export interface Verification {
    verified_at: string;
    ok: boolean;
    checked: number;
    head_seq: number;
    first_broken_seq?: number;
    first_broken_id?: number;
    reason?: string;
    trigger: string;
}

export interface AnchorDigest {
    format: string;
    org_id: number;
    seq: number;
    hash: string;
    records: number;
    anchored_at: string;
    public_key: string;
    key_fingerprint: string;
}

export interface Anchor {
    id?: number;
    digest: AnchorDigest;
    signature: string;
    exported_to?: string;
}

export interface AuditStatus {
    head: ChainHead;
    last_verification: Verification | null;
    last_anchor?: Anchor;
    anchor_dir_configured: boolean;
    /** An upgrade is still sealing the records written before the chain. */
    sealing?: boolean;
    signing_key: { public_key: string; fingerprint: string; source: string };
}

export interface VerifyResult {
    result: {
        org_id: number;
        ok: boolean;
        checked: number;
        head_seq: number;
        purged_through_seq: number;
        broken?: ChainBreak;
        verified_at: string;
    };
    anchor?: { ok: boolean; reason?: string };
}

export interface AuditEntry {
    id: number;
    seq: number;
    at: string;
    user_id?: number;
    username: string;
    action: string;
    ip_address: string;
    success: boolean;
    pre_existing: boolean;
    details?: Record<string, unknown>;
    prev_hash: string;
    hash: string;
}

export interface AuditFilter {
    action?: string;
    username?: string;
    from?: string;
    to?: string;
    success?: string;
    q?: string;
    before_seq?: number;
    limit?: number;
}

export interface Signature {
    id: number;
    user_id: number;
    username: string;
    printed_name: string;
    action: string;
    record_type: string;
    record_id: string;
    record_hash: string;
    meaning: string;
    reason?: string;
    signed_at: string;
    time_zone: string;
    local_time: string;
    mfa: boolean;
    manifest_hash: string;
    current?: boolean;
}

export interface ActionDef {
    key: string;
    name_it: string;
    name_en: string;
    record_type: string;
    meanings: string[];
    default_required: boolean;
    default_two_person: boolean;
    two_person_applies: boolean;
    scoped: boolean;
}

export interface ActionSetting {
    action: string;
    required: boolean;
    two_person: boolean;
    meanings: string[];
    tag_ids: number[];
    require_release?: boolean;
    stored: boolean;
    updated_by?: string;
}

export interface AccountPolicy {
    min_password_length: number;
    password_classes: number;
    password_max_age_days: number;
    session_idle_minutes: number;
    reauth_interval_minutes: number;
    access_review_days: number;
    forbid_shared_accounts: boolean;
    stored?: boolean;
    updated_by?: string;
}

export interface UserAccess {
    id: number;
    username: string;
    full_name: string;
    role: string;
    permissions: Record<string, boolean>;
    mfa: boolean;
    shared_account: boolean;
    locked: boolean;
    last_login_at?: string;
    created_at: string;
}

export interface AccessReview {
    id: number;
    created_at: string;
    due_at: string;
    status: 'open' | 'completed';
    snapshot?: UserAccess[];
    snapshot_hash: string;
    notes?: string;
    completed_at?: string;
    completed_by?: string;
    signature_id?: number;
}

export type DataClass = 'history' | 'audit' | 'reports';

export interface RetentionPolicy {
    id: number;
    name: string;
    data_class: DataClass;
    tag_group_id?: number | null;
    retain_days: number;
    enabled: boolean;
    last_run_at?: string;
    last_result?: { archived?: number; deleted?: number; archive_id?: number; note?: string; cutoff?: string };
    created_by?: string;
}

export interface LegalHold {
    id: number;
    name: string;
    data_class: DataClass | 'all';
    tag_ids: number[];
    from?: string | null;
    to?: string | null;
    reason?: string;
    created_by?: string;
    created_at: string;
    released_at?: string;
    released_by?: string;
}

export interface TagGroup {
    id: number;
    name: string;
    tag_ids: number[];
}

export interface Archive {
    id: number;
    policy_id?: number;
    data_class: string;
    created_at: string;
    range_to?: string;
    rows: number;
    deleted_rows: number;
    sha256: string;
    size_bytes: number;
    path?: string;
}

export interface ArchiveCheck {
    ok: boolean;
    signature_valid: boolean;
    current_key: boolean;
    files: number;
    rows: number;
    problems?: string[];
}

export interface Proof {
    id: number;
    group_key: string;
    day: string;
    tags: number;
    rows: number;
    digest: string;
    computed_at: string;
}

export interface ProofCheck {
    ok: boolean;
    signature_valid: boolean;
    changed_tags: number[];
    details?: string[];
}

/** The query parameters that have a value. */
const clean = (o: object): Record<string, string | number> => {
    const out: Record<string, string | number> = {};
    for (const [k, v] of Object.entries(o)) {
        if (v !== undefined && v !== '' && v !== null) out[k] = v as string | number;
    }
    return out;
};

const blob = (path: string, params: object = {}) =>
    api.get(path, { params: clean(params), responseType: 'blob', timeout: 120_000 }).then((r) => r.data as Blob);

export const complianceApi = {
    // audit trail
    auditStatus: (): Promise<AuditStatus> => api.get('/compliance/audit/status').then((r) => r.data),
    auditRecords: (f: AuditFilter): Promise<AuditEntry[]> => api.get('/compliance/audit/records', { params: clean(f) }).then((r) => r.data),
    verify: (anchor?: Anchor): Promise<VerifyResult> =>
        api.post('/compliance/audit/verify', anchor ? { anchor } : {}, { timeout: 300_000 }).then((r) => r.data),
    anchors: (): Promise<Anchor[]> => api.get('/compliance/audit/anchors').then((r) => r.data),
    anchorNow: (): Promise<Anchor> => api.post('/compliance/audit/anchors', {}).then((r) => r.data),
    exportAudit: (f: AuditFilter, format: 'csv' | 'jsonl') => blob('/compliance/audit/export', { ...f, format }),

    // signatures
    signatures: (f: { record_type?: string; record_id?: string; action?: string } = {}): Promise<Signature[]> =>
        api.get('/compliance/signatures', { params: clean(f) }).then((r) => r.data),
    signature: (id: number): Promise<{ signature: Signature; manifest: string }> => api.get(`/compliance/signatures/${id}`).then((r) => r.data),
    exportSignatures: () => blob('/compliance/signatures/export.csv'),
    approve: (record_type: string, record_id: string): Promise<Signature> =>
        api.post('/compliance/signatures', { record_type, record_id }).then((r) => r.data),
    actions: (): Promise<{ actions: ActionDef[]; settings: ActionSetting[]; meanings: string[] }> =>
        api.get('/compliance/signature-actions').then((r) => r.data),
    saveAction: (s: ActionSetting): Promise<ActionSetting> => api.put(`/compliance/signature-actions/${s.action}`, s).then((r) => r.data),

    // account policy and access reviews
    accountPolicy: (): Promise<{ policy: AccountPolicy; shared_accounts: { id: number; username: string }[] }> =>
        api.get('/compliance/account-policy').then((r) => r.data),
    saveAccountPolicy: (p: AccountPolicy): Promise<AccountPolicy> => api.put('/compliance/account-policy', p).then((r) => r.data),
    setShared: (userId: number, shared: boolean) => api.put(`/compliance/account-policy/shared-accounts/${userId}`, { shared }).then((r) => r.data),
    reviews: (): Promise<AccessReview[]> => api.get('/compliance/access-reviews').then((r) => r.data),
    review: (id: number): Promise<AccessReview> => api.get(`/compliance/access-reviews/${id}`).then((r) => r.data),
    openReview: (): Promise<AccessReview> => api.post('/compliance/access-reviews', {}).then((r) => r.data),
    signReview: (id: number, notes: string) => api.post(`/compliance/access-reviews/${id}/sign`, { notes }).then((r) => r.data),

    // retention
    policies: (): Promise<{ policies: RetentionPolicy[]; historian_retention_days: string }> =>
        api.get('/compliance/retention/policies').then((r) => r.data),
    savePolicy: (p: Partial<RetentionPolicy>): Promise<RetentionPolicy> =>
        (p.id ? api.put(`/compliance/retention/policies/${p.id}`, p) : api.post('/compliance/retention/policies', p)).then((r) => r.data),
    deletePolicy: (id: number) => api.delete(`/compliance/retention/policies/${id}`),
    runPolicy: (id: number) => api.post(`/compliance/retention/policies/${id}/run`, {}, { timeout: 600_000 }).then((r) => r.data),
    holds: (all = false): Promise<LegalHold[]> => api.get('/compliance/retention/holds', { params: all ? { all: 'true' } : {} }).then((r) => r.data),
    createHold: (h: Partial<LegalHold>): Promise<LegalHold> => api.post('/compliance/retention/holds', h).then((r) => r.data),
    releaseHold: (id: number) => api.post(`/compliance/retention/holds/${id}/release`, {}).then((r) => r.data),
    tagGroups: (): Promise<TagGroup[]> => api.get('/compliance/retention/tag-groups').then((r) => r.data),
    saveTagGroup: (g: Partial<TagGroup>): Promise<TagGroup> =>
        (g.id ? api.put(`/compliance/retention/tag-groups/${g.id}`, g) : api.post('/compliance/retention/tag-groups', g)).then((r) => r.data),
    deleteTagGroup: (id: number) => api.delete(`/compliance/retention/tag-groups/${id}`),
    archives: (): Promise<Archive[]> => api.get('/compliance/retention/archives').then((r) => r.data),
    downloadArchive: (id: number) => blob(`/compliance/retention/archives/${id}/download`),
    verifyArchive: (id: number): Promise<ArchiveCheck> => api.get(`/compliance/retention/archives/${id}/verify`).then((r) => r.data),
    proofs: (): Promise<Proof[]> => api.get('/compliance/integrity/proofs').then((r) => r.data),
    computeProofs: (day: string): Promise<Proof[]> => api.post('/compliance/integrity/proofs', { day }).then((r) => r.data),
    verifyProof: (id: number): Promise<ProofCheck> => api.post(`/compliance/integrity/proofs/${id}/verify`, {}).then((r) => r.data),

    // validation pack
    validationPack: (format: 'md' | 'pdf') => blob('/compliance/validation-pack', { format }),
};

// ── HACCP ──────────────────────────────────────────────────────────────────

export type CCPKind = 'cold_room' | 'freezer' | 'blast_chiller' | 'cooking' | 'hot_holding' | 'other';
export const CCP_KINDS: CCPKind[] = ['cold_room', 'freezer', 'blast_chiller', 'cooking', 'hot_holding', 'other'];
export const DISPOSITIONS = ['released', 'reworked', 'discarded', 'held', 'not_applicable'] as const;

export interface CCP {
    id: number;
    name: string;
    kind: CCPKind;
    hazard: string;
    location: string;
    tag_id?: number | null;
    tag_alias?: string;
    unit: string;
    limit_min?: number | null;
    limit_max?: number | null;
    interval_minutes: number;
    deviation_delay_s: number;
    monitoring: string;
    corrective_plan: string;
    enabled: boolean;
    out_since?: string;
}

export interface HACCPRecord {
    id: number;
    ccp_id: number;
    ccp_name?: string;
    at: string;
    value: number;
    limit_min?: number;
    limit_max?: number;
    within: boolean;
    source: 'auto' | 'manual';
    recorded_by: string;
    note?: string;
}

export interface CorrectiveAction {
    id: number;
    deviation_id: number;
    action_taken: string;
    product_disposition: string;
    disposition_note?: string;
    performed_by: string;
    performed_by_name?: string;
    performed_at: string;
    signature_id?: number;
}

export interface Deviation {
    id: number;
    ccp_id: number;
    ccp_name?: string;
    started_at: string;
    ended_at?: string;
    first_value: number;
    peak_value: number;
    limit_min?: number;
    limit_max?: number;
    source: string;
    alarm_event_id?: number;
    status: 'open' | 'action_recorded' | 'closed';
    corrective_actions?: CorrectiveAction[];
}

export interface PointStatus {
    ccp: CCP;
    last_record?: HACCPRecord;
    due: boolean;
    next_due?: string;
    state: 'within' | 'out' | 'deviation' | 'no_data';
    open_deviations: number;
    actions_required: number;
}

export interface HACCPVerification {
    id: number;
    ccp_id: number;
    ccp_name?: string;
    kind: string;
    result: 'ok' | 'not_ok';
    note?: string;
    verified_by: string;
    verified_at: string;
}

export const haccpApi = {
    status: (): Promise<{ points: PointStatus[]; actions_required: Deviation[]; esignature: boolean }> =>
        api.get('/haccp/status').then((r) => r.data),
    ccps: (): Promise<CCP[]> => api.get('/haccp/ccps').then((r) => r.data),
    saveCCP: (c: Partial<CCP>): Promise<CCP> => (c.id ? api.put(`/haccp/ccps/${c.id}`, c) : api.post('/haccp/ccps', c)).then((r) => r.data),
    deleteCCP: (id: number) => api.delete(`/haccp/ccps/${id}`),
    reading: (id: number, value: number, note: string): Promise<{ record: HACCPRecord; deviation?: Deviation }> =>
        api.post(`/haccp/ccps/${id}/readings`, { value, note }).then((r) => r.data),
    records: (f: { ccp_id?: number; from?: string; to?: string } = {}): Promise<HACCPRecord[]> =>
        api.get('/haccp/records', { params: clean(f) }).then((r) => r.data),
    deviations: (status?: string): Promise<Deviation[]> => api.get('/haccp/deviations', { params: clean({ status }) }).then((r) => r.data),
    deviation: (id: number): Promise<Deviation> => api.get(`/haccp/deviations/${id}`).then((r) => r.data),
    correctiveAction: (id: number, a: { action_taken: string; product_disposition: string; disposition_note: string }) =>
        api.post(`/haccp/deviations/${id}/corrective-action`, a).then((r) => r.data),
    verifications: (): Promise<HACCPVerification[]> => api.get('/haccp/verifications').then((r) => r.data),
    addVerification: (v: { ccp_id: number; kind: string; result: string; note: string }) => api.post('/haccp/verifications', v).then((r) => r.data),
    gaps: (): Promise<{ ccp_id: number; from: string; to: string; minutes: number }[]> => api.get('/haccp/gaps').then((r) => r.data),
};
