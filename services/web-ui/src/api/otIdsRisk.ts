import api from './client';

// The passive IDS (module ot_ids, docs/modules/OT_IDS.md) and the risk assessment
// (module ot_risk, docs/modules/OT_RISK.md) of the Sicurezza OT pack. Like the
// inventory, every call names its organization.

export type Severity = 'info' | 'warning' | 'high' | 'critical';
export type DetectionStatus = 'open' | 'acknowledged' | 'whitelisted' | 'closed';
export type DetectionAction = 'acknowledge' | 'whitelist' | 'close' | 'reopen';

export interface Sensor {
    id: number; name: string; description: string; area_id: number | null; area_name: string; zone_id: number | null; zone_name: string;
    token_hint: string; cert_sha256: string; enabled: boolean; last_seen_at: string | null; last_batch_to: string | null; last_ip: string;
    version: string; stats: Record<string, unknown>; batches: number; health: 'online' | 'stale' | 'offline' | 'never' | 'disabled';
    created_by: string; created_at: string; token?: string;
}

export interface IdsSettings {
    learning_days: number; learning_started_at: string | null; learning_until: string | null; learning: boolean; off_hours: boolean;
    scan_targets: number; scan_hosts: number; alarm_min_severity: Severity | 'none'; incident_min_severity: Severity | 'none';
    offline_minutes: number; retention_days: number; incidents_available: boolean; updated_by: string; updated_at: string;
}

export interface ZoneCoverage { zone_id: number; zone_name: string; assets: number; seen: number; last_seen: string | null; covered: boolean }

export interface IdsSummary {
    settings: IdsSettings; sensors: Sensor[]; open: number; by_severity: Record<string, number>; by_kind: Record<string, number>;
    baseline: Record<string, number>; hosts: number; coverage: ZoneCoverage[]; zones_learning_until?: Record<string, number>;
}

export interface Detection {
    id: number; sensor_id: number | null; sensor_name: string; kind: string; severity: Severity; status: DetectionStatus; title: string;
    src_ip: string; dst_ip: string; src_asset_id: number | null; src_asset_name: string; dst_asset_id: number | null; dst_asset_name: string;
    src_zone_id: number | null; src_zone_name: string; dst_zone_id: number | null; dst_zone_name: string; protocol: string; port: number;
    transport: string; code: string; evidence: Record<string, unknown>; occurrences: number; first_seen: string; last_seen: string;
    alarm_event_id: number | null; incident_id: number | null; acknowledged_by: string; acknowledged_at: string | null; resolved_by: string;
    resolved_at: string | null; note: string;
}

export interface BaselineEntry {
    id: number; kind: string; key: string; zone_id: number | null; zone_name: string; src_ip: string; src_name: string; dst_ip: string; dst_name: string;
    protocol: string; port: number; transport: string; code: string; name: string; category: string; hours: number[]; count: number;
    origin: 'learned' | 'accepted'; note: string; created_by: string; first_seen: string; last_seen: string;
}

const h = (org: number) => ({ headers: { 'X-Organization-ID': String(org) } });
const ids = '/ot-ids';
const risk = '/ot-risk';

function clean(p: object): Record<string, string | number | boolean> {
    const out: Record<string, string | number | boolean> = {};
    for (const [k, v] of Object.entries(p)) if (v !== undefined && v !== '' && v !== false && v !== null && v !== 0) out[k] = v as string | number | boolean;
    return out;
}

export const idsApi = {
    summary: (org: number) => api.get<{ summary: IdsSummary; writer: boolean }>(`${ids}/summary`, h(org)).then((r) => r.data),
    settings: (org: number) => api.get<IdsSettings>(`${ids}/settings`, h(org)).then((r) => r.data),
    saveSettings: (org: number, body: Partial<IdsSettings>) => api.put<IdsSettings>(`${ids}/settings`, body, h(org)).then((r) => r.data),
    learn: (org: number, body: { zone_id?: number; days: number; forget?: boolean }) => api.post<IdsSettings>(`${ids}/learn`, body, h(org)).then((r) => r.data),
    sensors: (org: number) => api.get<Sensor[]>(`${ids}/sensors`, h(org)).then((r) => r.data),
    createSensor: (org: number, body: { name: string; description?: string; area_id?: number; zone_id?: number; cert_sha256?: string }) =>
        api.post<Sensor>(`${ids}/sensors`, body, h(org)).then((r) => r.data),
    updateSensor: (org: number, id: number, body: Partial<{ name: string; description: string; area_id: number; zone_id: number; enabled: boolean; cert_sha256: string }>) =>
        api.put<Sensor>(`${ids}/sensors/${id}`, body, h(org)).then((r) => r.data),
    rotateToken: (org: number, id: number) => api.post<Sensor>(`${ids}/sensors/${id}/token`, {}, h(org)).then((r) => r.data),
    removeSensor: (org: number, id: number) => api.delete(`${ids}/sensors/${id}`, h(org)),
    detections: (org: number, p: { status?: string; kind?: string; severity?: string; zone_id?: number; q?: string; limit?: number; offset?: number } = {}) =>
        api.get<{ detections: Detection[]; total: number }>(`${ids}/detections`, { ...h(org), params: clean(p) }).then((r) => r.data),
    act: (org: number, id: number, action: DetectionAction, note = '') =>
        api.post<Detection>(`${ids}/detections/${id}/action`, { action, note }, h(org)).then((r) => r.data),
    bulk: (org: number, idList: number[], action: DetectionAction, note = '') =>
        api.post<{ done: number; results: { id: number; ok: boolean; error?: string }[] }>(`${ids}/detections/bulk`, { ids: idList, action, note }, h(org)).then((r) => r.data),
    incident: (org: number, id: number) => api.post<Detection>(`${ids}/detections/${id}/incident`, {}, h(org)).then((r) => r.data),
    baseline: (org: number, p: { kind?: string; zone_id?: number; origin?: string; q?: string; limit?: number } = {}) =>
        api.get<{ entries: BaselineEntry[]; total: number }>(`${ids}/baseline`, { ...h(org), params: clean(p) }).then((r) => r.data),
    removeBaseline: (org: number, id: number) => api.delete(`${ids}/baseline/${id}`, h(org)),
};

// ---- risk ----------------------------------------------------------------------

export interface Text { it: string; en: string }
export interface Level { level: number; name: Text; description: Text }
export interface ImpactCategory { key: string; name: Text; levels: Level[] }
export interface Band { key: string; max: number; name: Text }
export interface Scales { likelihood: Level[]; impacts: ImpactCategory[]; bands: Band[]; tolerable: number; review_months: number }

export interface Threat {
    id?: number; key: string; name: Text; description: Text; category: string; likelihood: number; impacts: Record<string, number>;
    attacker_sl: number; frs: string[]; countermeasures: Text[]; detectable: boolean; custom: boolean;
}

export type CmKind = 'manual' | 'assessment' | 'vulnerability' | 'ids';
export interface Countermeasure {
    id?: string; kind: CmKind; ref?: number; label: string; reduces: 'likelihood' | 'impact'; levels: number; note?: string;
    effective?: boolean; credit?: number; reason?: string; reason_code?: string; reason_args?: Record<string, string>;
}

export interface Factor { kind: string; reason: string; delta: number; open: number; kev: number; critical: number }
export interface RiskResult {
    impact: number; impact_category: string; inherent: number; inherent_band: string; residual_likelihood: number; residual_impact: number;
    residual: number; residual_band: string; tolerable: boolean; suggested_likelihood: number; factors: Factor[] | null; explanation: string[];
}
export interface Approval { kind: 'signature' | 'approval'; signature_id?: number; by: string; name: string; meaning?: string; note?: string; at: string }
export interface ActionRef { id: number; title: string; status: string; owner_name: string; due_at: string | null }

export interface Risk {
    id: number; number: string; zone_id: number | null; zone_name: string; zone_sl_target: number; conduit_id: number | null; conduit_name: string;
    threat_key: string; threat_name: Text; attacker_sl: number; title: string; scenario: string; consequences: string; likelihood: number;
    impacts: Record<string, number>; countermeasures: Countermeasure[]; treatment: '' | 'reduce' | 'accept' | 'transfer' | 'avoid';
    owner_id: number | null; owner_name: string; status: 'draft' | 'assessed' | 'accepted'; acceptance: Approval | null;
    accepted_residual: number | null; accept_until: string | null; acceptance_valid: boolean; needs_decision: boolean; result: RiskResult;
    actions: ActionRef[]; created_by: string; created_at: string; updated_by: string; updated_at: string;
}

export interface RiskSummary {
    risks: number; inherent_bands: Record<string, number>; residual_bands: Record<string, number>; inherent_total: number; residual_total: number;
    above_tolerable: number; accepted: number; needs_decision: number;
}

export interface HeatCell { likelihood: number; impact: number; score: number; band: string; count: number; risks: string[] }
export interface ZoneSL { zone_id: number; zone_name: string; current: number; suggested: number; status: 'no_risks' | 'raise' | 'ok' | 'above'; driver: string; risks: number; explanation: string[] }
export interface Review { id: number; title: string; note: string; summary: RiskSummary; created_by: string; created_at: string }
export interface CmOption { kind: CmKind; ref: number; label: string; detail: string; status: string }

export type RiskInput = Partial<Pick<Risk, 'zone_id' | 'conduit_id' | 'threat_key' | 'title' | 'scenario' | 'consequences' | 'likelihood' | 'impacts' |
    'countermeasures' | 'treatment' | 'owner_id'>>;

export const riskApi = {
    settings: (org: number) => api.get<Scales>(`${risk}/settings`, h(org)).then((r) => r.data),
    saveSettings: (org: number, s: Scales) => api.put<Scales>(`${risk}/settings`, s, h(org)).then((r) => r.data),
    threats: (org: number) => api.get<Threat[]>(`${risk}/threats`, h(org)).then((r) => r.data),
    saveThreat: (org: number, id: number | null, body: { name: string; description: string; category?: string; likelihood: number; impacts: Record<string, number>; attacker_sl: number; countermeasures: string[]; detectable: boolean }) =>
        (id ? api.put<Threat>(`${risk}/threats/${id}`, body, h(org)) : api.post<Threat>(`${risk}/threats`, body, h(org))).then((r) => r.data),
    removeThreat: (org: number, id: number) => api.delete(`${risk}/threats/${id}`, h(org)),
    list: (org: number, p: { zone_id?: number; band?: string; status?: string; q?: string } = {}) =>
        api.get<{ risks: Risk[]; summary: RiskSummary; writer: boolean }>(`${risk}/risks`, { ...h(org), params: clean(p) }).then((r) => r.data),
    get: (org: number, id: number) => api.get<Risk>(`${risk}/risks/${id}`, h(org)).then((r) => r.data),
    save: (org: number, id: number | null, body: RiskInput) =>
        (id ? api.put<Risk>(`${risk}/risks/${id}`, body, h(org)) : api.post<Risk>(`${risk}/risks`, body, h(org))).then((r) => r.data),
    remove: (org: number, id: number) => api.delete(`${risk}/risks/${id}`, h(org)),
    accept: (org: number, id: number, note: string, until?: string) =>
        api.post<Risk>(`${risk}/risks/${id}/accept`, { note, until }, { ...h(org), timeout: 60000 }).then((r) => r.data),
    revoke: (org: number, id: number) => api.post<Risk>(`${risk}/risks/${id}/revoke`, {}, h(org)).then((r) => r.data),
    action: (org: number, id: number, body: { title?: string; owner_id?: number; due_at?: string } = {}) =>
        api.post<{ id: number }>(`${risk}/risks/${id}/actions`, body, h(org)).then((r) => r.data),
    options: (org: number, p: { zone_id?: number; conduit_id?: number; lang?: string }) =>
        api.get<CmOption[]>(`${risk}/countermeasure-options`, { ...h(org), params: clean(p) }).then((r) => r.data),
    heatmap: (org: number, zone_id?: number) =>
        api.get<{ inherent: HeatCell[][]; residual: HeatCell[][]; bands: Band[]; tolerable: number }>(`${risk}/heatmap`, { ...h(org), params: clean({ zone_id }) }).then((r) => r.data),
    sl: (org: number, lang: string) => api.get<ZoneSL[]>(`${risk}/sl`, { ...h(org), params: { lang } }).then((r) => r.data),
    applySL: (org: number, zone: number) => api.post(`${risk}/sl/${zone}/apply`, {}, h(org)).then((r) => r.data),
    reviews: (org: number) => api.get<{ reviews: Review[]; current: RiskSummary }>(`${risk}/reviews`, h(org)).then((r) => r.data),
    createReview: (org: number, title: string, note = '') => api.post<Review>(`${risk}/reviews`, { title, note }, h(org)).then((r) => r.data),
    report: (org: number, lang: string, format: 'pdf' | 'xlsx') =>
        api.get<Blob>(`${risk}/report.pdf`, { ...h(org), params: { lang, format }, responseType: 'blob', timeout: 120000 }).then((r) => r.data),
};
