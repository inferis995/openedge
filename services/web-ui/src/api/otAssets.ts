import api from './client';

// The OT asset inventory, its vulnerabilities, and the IEC 62443-3-2 zones
// and conduits (modules ot_assets and ot_zones of the Sicurezza OT pack,
// docs/modules/OT_ASSETS.md). Like the assessments, every call names its
// organization: an assessor works in the organizations it is assigned to.

export type Lifecycle = 'in_service' | 'spare' | 'decommissioned';
export type MatchStatus = 'suggested' | 'confirmed' | 'dismissed';
export type Direction = 'a_to_b' | 'b_to_a' | 'both';

export interface Port { port: number; transport: string; service?: string }
export interface FieldSource { source: string; confidence: number; at: string }
export interface Pending { source: string; value: string; at: string }

export interface OtAsset {
    id: number;
    name: string;
    vendor: string;
    model: string;
    product_family: string;
    order_number: string;
    firmware_version: string;
    hardware_version: string;
    serial: string;
    cpe: string;
    ip: string;
    mac: string;
    hostname: string;
    protocols: string[];
    ports: Port[];
    role: string;
    criticality: number;
    site_id: number | null;
    site_name?: string;
    area_id: number | null;
    area_name?: string;
    line: string;
    owner_id: number | null;
    owner_name: string;
    zone_id: number | null;
    zone_name?: string;
    lifecycle: Lifecycle;
    end_of_support: string | null;
    notes: string;
    gateway_id: number | null;
    gateway_name?: string;
    device_key: string;
    cmms_asset_id: number | null;
    cmms_asset_name?: string;
    machine_id: number | null;
    machine_name?: string;
    field_sources: Record<string, FieldSource>;
    locked: string[];
    pending: Record<string, Pending[]>;
    custom: Record<string, unknown>;
    confidence: number;
    first_seen: string | null;
    last_seen: string | null;
    created_at: string;
    updated_at: string;
    sources: string[];
    vulnerabilities: number;
    suggested_vulnerabilities: number;
    kev: boolean;
    max_cvss: number | null;
    exposure: number;
}

export interface SourceRecord {
    source: string;
    source_ref: string;
    confidence: number;
    data: Record<string, unknown>;
    first_seen: string;
    last_seen: string;
}

export interface AssetFile {
    id: number; filename: string; content_type: string; size: number; sha256: string; note: string; uploaded_by: string; uploaded_at: string;
}

export interface Flow {
    id: number;
    src_ip: string;
    dst_ip: string;
    port: number;
    transport: string;
    service: string;
    src_asset_id: number | null;
    src_name: string;
    src_zone_id: number | null;
    src_zone: string;
    dst_asset_id: number | null;
    dst_name: string;
    dst_zone_id: number | null;
    dst_zone: string;
    connections: number;
    bytes: number;
    first_seen: string;
    last_seen: string;
}

export interface Reason { code: string; detail?: string; points: number }
export interface Remediation { category: string; details: string; url?: string }

export interface VulnMatch {
    id: number;
    asset_id: number;
    asset_name: string;
    asset_ip: string;
    vendor: string;
    model: string;
    firmware_version: string;
    criticality: number;
    zone_id: number | null;
    zone_name: string;
    vuln_id: number;
    cve: string;
    title: string;
    cvss3: number | null;
    cvss4: number | null;
    score: number | null;
    severity: 'critical' | 'high' | 'medium' | 'low' | 'none' | 'unknown';
    kev: boolean;
    advisory_id: number;
    tracking_id: string;
    publisher: string;
    product_id: string;
    product_name: string;
    confidence: number;
    reasons: Reason[];
    status: MatchStatus;
    note: string;
    decided_by: string;
    decided_at: string | null;
    remediations: Remediation[];
    action_id: number | null;
    action_status: string;
    exposure: number;
}

export interface AssetDetail {
    asset: OtAsset;
    sources: SourceRecord[];
    files: AssetFile[];
    flows: Flow[];
    vulnerabilities: VulnMatch[];
}

export type AssetInput = Partial<Omit<OtAsset, 'id' | 'field_sources' | 'locked' | 'pending' | 'sources' | 'created_at' | 'updated_at'>>;

export interface ApplyStats {
    seen: number; created: number; updated: number; unchanged: number; conflicts: number; zones_created?: number;
    errors?: { row: number; error: string }[];
}

export interface Target { key: string; it: string; en: string }
export interface Preview {
    import_id: number; kind: string; filename: string; headers: string[]; rows: string[][]; total: number; mapping: Record<string, string>; targets: Target[];
}

export interface ZeekFileStat { name: string; kind: string; format: string; records: number; used: number; skipped: number; error?: string }
export interface ZeekStats extends ApplyStats { import_id: number; hosts: number; flows: number; files: ZeekFileStat[] }

export interface ImportRecord { id: number; kind: string; status: string; filename: string; sha256: string; stats: Record<string, unknown>; created_by: string; created_at: string }

export interface Advisory {
    id: number;
    tracking_id: string;
    title: string;
    publisher: string;
    version: string;
    release_date?: string;
    current_release?: string;
    source: string;
    url: string;
    imported_by: string;
    imported_at: string;
    vulnerability_count: number;
    max_score?: number;
    matches: number;
    confirmed: number;
}

export interface AdvisoryImport { kind: string; advisory_id?: number; tracking_id?: string; title?: string; vulnerabilities: number; products: number; updated: boolean; kev?: number; matches: number; new_matches: number }

export interface Feed { id: number; name: string; url: string; enabled: boolean; last_fetch_at: string | null; last_status: string; created_by: string }

export interface IdentifyGateway {
    gateway_id: number; name: string; driver_type: string; supported: boolean; enabled: boolean; interval_hours: number;
    last_requested_at: string | null; last_read_at: string | null; last_error: string; devices_read: number; site: string; area: string;
}

export interface Layout { x: number; y: number; w: number; h: number }
export interface AssessmentLink { assessment_id: number; assessment_number: string; assessment_title: string; status: string; zone_id: number; zone_name: string; sl_target: number }

export interface Zone {
    id: number;
    name: string;
    description: string;
    sl_target: number;
    site_id: number | null;
    site_name: string;
    area_id: number | null;
    area_name: string;
    color: string;
    layout: Layout | null;
    assets: number;
    vulnerabilities: number;
    kev: number;
    max_exposure: number;
    findings: number;
    assessments: AssessmentLink[];
}

export interface Rule { service: string; port: number; transport: string }
export interface Conduit {
    id: number;
    name: string;
    zone_a: number;
    zone_a_name: string;
    zone_b: number;
    zone_b_name: string;
    direction: Direction;
    rules: Rule[];
    enforced_by_asset_id: number | null;
    enforced_by_name: string;
    sl_target: number | null;
    description: string;
    findings: number;
}

export interface Finding {
    kind: 'no_conduit' | 'direction' | 'protocol_not_allowed';
    flow_id: number;
    src_ip: string;
    dst_ip: string;
    port: number;
    transport: string;
    service: string;
    src_asset_id: number | null;
    src_name: string;
    dst_asset_id: number | null;
    dst_name: string;
    src_zone_id: number;
    src_zone: string;
    dst_zone_id: number;
    dst_zone: string;
    conduit_id: number | null;
    conduit: string;
    connections: number;
    last_seen: string;
}

export interface DiagramAsset { id: number; site_id: number | null; area_id: number | null; name: string; role: string; ip: string; zone_id: number | null; vulnerabilities: number; kev: boolean; exposure: number }
export interface DiagramEdge { src_zone_id: number; dst_zone_id: number; kinds: Record<string, number>; services: string[]; count: number }
export interface Diagram { zones: Zone[]; conduits: Conduit[]; assets: DiagramAsset[]; findings: DiagramEdge[] }

export interface AssessmentZone { id: number; name: string; sl_target: number; zone_ref: number | null; assessment_id: number; assessment_number: string; assessment_title: string; status: string }

export interface Option { id: number; name: string; parent?: number; kind?: string }
export interface Options {
    sites: Option[]; areas: Option[]; gateways: Option[]; cmms_assets: Option[]; machines: Option[]; zones: Option[];
    people: { id: number; name: string; role: string }[]; roles: string[];
}

export interface AssetFilter {
    q?: string; role?: string; zone_id?: number; no_zone?: boolean; lifecycle?: string; source?: string; vulnerable?: boolean; pending?: boolean;
    min_criticality?: number; limit?: number; offset?: number;
}

const h = (org: number) => ({ headers: { 'X-Organization-ID': String(org) } });
const base = '/ot-assets';
const zbase = '/ot-zones';

function clean(p: object): Record<string, string | number | boolean> {
    const out: Record<string, string | number | boolean> = {};
    for (const [k, v] of Object.entries(p)) if (v !== undefined && v !== '' && v !== false && v !== null) out[k] = v as string | number | boolean;
    return out;
}

export const otApi = {
    me: (org: number) => api.get<{ org_id: number; writer: boolean; role: string }>(`${base}/me`, h(org)).then((r) => r.data),
    options: (org: number) => api.get<Options>(`${base}/options`, h(org)).then((r) => r.data),
    list: (org: number, f: AssetFilter = {}) =>
        api.get<{ assets: OtAsset[]; total: number }>(base, { ...h(org), params: clean(f) }).then((r) => r.data),
    get: (org: number, id: number) => api.get<AssetDetail>(`${base}/${id}`, h(org)).then((r) => r.data),
    create: (org: number, body: AssetInput) => api.post<OtAsset>(base, body, h(org)).then((r) => r.data),
    update: (org: number, id: number, body: AssetInput) => api.put<OtAsset>(`${base}/${id}`, body, h(org)).then((r) => r.data),
    remove: (org: number, id: number) => api.delete(`${base}/${id}`, h(org)),
    resolve: (org: number, id: number, field: string, source: string, action: 'accept' | 'dismiss' | 'unlock') =>
        api.post<OtAsset>(`${base}/${id}/resolve`, { field, source, action }, h(org)).then((r) => r.data),
    addFile: (org: number, id: number, file: File, note = '') => {
        const form = new FormData();
        form.append('file', file);
        form.append('note', note);
        return api.post<AssetFile>(`${base}/${id}/files`, form, { headers: { 'X-Organization-ID': String(org), 'Content-Type': 'multipart/form-data' }, timeout: 120000 })
            .then((r) => r.data);
    },
    fileUrl: (id: number, fid: number) => `/api${base}/${id}/files/${fid}`,
    fileBlob: (org: number, id: number, fid: number) => api.get<Blob>(`${base}/${id}/files/${fid}`, { ...h(org), responseType: 'blob' }).then((r) => r.data),
    removeFile: (org: number, id: number, fid: number) => api.delete(`${base}/${id}/files/${fid}`, h(org)),
    sync: (org: number) => api.post<ApplyStats>(`${base}/sync`, {}, h(org)).then((r) => r.data),
    preview: (org: number, file: File) => {
        const form = new FormData();
        form.append('file', file);
        return api.post<Preview>(`${base}/import/preview`, form, { headers: { 'X-Organization-ID': String(org), 'Content-Type': 'multipart/form-data' }, timeout: 120000 })
            .then((r) => r.data);
    },
    commit: (org: number, id: number, mapping: Record<string, string>, overwrite_locked: boolean) =>
        api.post<ApplyStats>(`${base}/import/${id}/commit`, { mapping, overwrite_locked }, h(org)).then((r) => r.data),
    zeek: (org: number, files: File[], includePublic: boolean) => {
        const form = new FormData();
        files.forEach((f) => form.append('files', f));
        form.append('include_public', String(includePublic));
        return api.post<ZeekStats>(`${base}/import/zeek`, form, { headers: { 'X-Organization-ID': String(org), 'Content-Type': 'multipart/form-data' }, timeout: 600000 })
            .then((r) => r.data);
    },
    imports: (org: number) => api.get<ImportRecord[]>(`${base}/imports`, h(org)).then((r) => r.data),
    flows: (org: number, p: { asset_id?: number; zone_id?: number; service?: string; limit?: number } = {}) =>
        api.get<Flow[]>(`${base}/flows`, { ...h(org), params: clean(p) }).then((r) => r.data),
    identify: (org: number) => api.get<IdentifyGateway[]>(`${base}/identify`, h(org)).then((r) => r.data),
    setIdentify: (org: number, gw: number, enabled: boolean, interval_hours: number) =>
        api.put(`${base}/identify/${gw}`, { enabled, interval_hours }, h(org)).then((r) => r.data),
    runIdentify: (org: number, gw: number) => api.post(`${base}/identify/${gw}/run`, {}, h(org)).then((r) => r.data),
    advisories: (org: number) => api.get<{ advisories: Advisory[]; kev: number }>(`${base}/advisories`, h(org)).then((r) => r.data),
    importAdvisories: (org: number, files: File[]) => {
        const form = new FormData();
        files.forEach((f) => form.append('files', f));
        return api.post<{ imported: AdvisoryImport[]; errors: string[] }>(`${base}/advisories`, form,
            { headers: { 'X-Organization-ID': String(org), 'Content-Type': 'multipart/form-data' }, timeout: 300000 }).then((r) => r.data);
    },
    removeAdvisory: (org: number, id: number) => api.delete(`${base}/advisories/${id}`, h(org)),
    vulnerabilities: (org: number, p: { status?: string; asset_id?: number; zone_id?: number; advisory_id?: number; min_confidence?: number; kev?: boolean } = {}) =>
        api.get<VulnMatch[]>(`${base}/vulnerabilities`, { ...h(org), params: clean(p) }).then((r) => r.data),
    match: (org: number) => api.post<{ matches: number; new: number; removed: number }>(`${base}/vulnerabilities/match`, {}, h(org)).then((r) => r.data),
    decide: (org: number, id: number, status: MatchStatus, note = '') =>
        api.put<VulnMatch>(`${base}/vulnerabilities/${id}`, { status, note }, h(org)).then((r) => r.data),
    action: (org: number, id: number, owner_id?: number) =>
        api.post<{ id: number }>(`${base}/vulnerabilities/${id}/action`, owner_id ? { owner_id } : {}, h(org)).then((r) => r.data),
    feeds: (org: number) => api.get<Feed[]>(`${base}/feeds`, h(org)).then((r) => r.data),
    createFeed: (org: number, body: { name: string; url: string; enabled: boolean }) => api.post<Feed>(`${base}/feeds`, body, h(org)).then((r) => r.data),
    updateFeed: (org: number, id: number, body: Partial<{ name: string; url: string; enabled: boolean }>) =>
        api.put<Feed>(`${base}/feeds/${id}`, body, h(org)).then((r) => r.data),
    removeFeed: (org: number, id: number) => api.delete(`${base}/feeds/${id}`, h(org)),
    fetchFeed: (org: number, id: number) =>
        api.post<{ documents: number; imported: AdvisoryImport[]; errors?: string[] }>(`${base}/feeds/${id}/fetch`, {}, { ...h(org), timeout: 300000 }).then((r) => r.data),
    report: (org: number, lang: string, format: 'pdf' | 'xlsx') =>
        api.get<Blob>(`${base}/report.pdf`, { ...h(org), params: { lang, format }, responseType: 'blob', timeout: 120000 }).then((r) => r.data),
    exportCsv: (org: number, lang: string) => api.get<Blob>(`${base}/export.csv`, { ...h(org), params: { lang }, responseType: 'blob' }).then((r) => r.data),

    zones: (org: number) => api.get<Zone[]>(zbase, h(org)).then((r) => r.data),
    saveZone: (org: number, id: number | null, body: Partial<Pick<Zone, 'name' | 'description' | 'sl_target' | 'site_id' | 'area_id' | 'color' | 'layout'>>) =>
        (id ? api.put<Zone>(`${zbase}/${id}`, body, h(org)) : api.post<Zone>(zbase, body, h(org))).then((r) => r.data),
    removeZone: (org: number, id: number) => api.delete(`${zbase}/${id}`, h(org)),
    moveAssets: (org: number, asset_ids: number[], zone_id: number) => api.post<{ moved: number }>(`${zbase}/assets`, { asset_ids, zone_id }, h(org)).then((r) => r.data),
    conduits: (org: number) => api.get<Conduit[]>(`${zbase}/conduits`, h(org)).then((r) => r.data),
    saveConduit: (org: number, id: number | null, body: Partial<Omit<Conduit, 'id' | 'zone_a_name' | 'zone_b_name' | 'enforced_by_name' | 'findings'>>) =>
        (id ? api.put<Conduit>(`${zbase}/conduits/${id}`, body, h(org)) : api.post<Conduit>(`${zbase}/conduits`, body, h(org))).then((r) => r.data),
    removeConduit: (org: number, id: number) => api.delete(`${zbase}/conduits/${id}`, h(org)),
    diagram: (org: number) => api.get<Diagram>(`${zbase}/diagram`, h(org)).then((r) => r.data),
    saveLayout: (org: number, zones: Record<string, Layout>) => api.put(`${zbase}/layout`, { zones }, h(org)),
    findings: (org: number) => api.get<Finding[]>(`${zbase}/findings`, h(org)).then((r) => r.data),
    assessmentZones: (org: number) => api.get<AssessmentZone[]>(`${zbase}/assessment-zones`, h(org)).then((r) => r.data),
    link: (org: number, zone: number, assessment_zone_id: number, unlink = false) =>
        api.post<Zone>(`${zbase}/${zone}/link`, { assessment_zone_id, unlink }, h(org)).then((r) => r.data),
    syncSL: (org: number, zone: number, assessment_zone_id: number, direction: 'to_assessment' | 'from_assessment') =>
        api.post<Zone>(`${zbase}/${zone}/sync-sl`, { assessment_zone_id, direction }, h(org)).then((r) => r.data),
};
