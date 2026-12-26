import { saveBlob } from '@/lib/download';
import api from './client';

// Shape ritornata da GET /api/dashboard/overview — vedi
// internal/handlers/dashboard.go per il sorgente di verità.

export interface SystemStatus {
    ready: boolean;
    db_ok: boolean;
    api_uptime_sec: number;
}

export interface AlarmSummary {
    id: number;
    severity: string;
    status: string;
    message: string;
    trigger_time: string;
    tag_alias: string;
    gateway_name: string;
}

export interface TrendBucket {
    /** When the day began. */
    bucket: string;
    /** The day of the plant, YYYY-MM-DD. */
    date: string;
    count: number;
}

export interface AlarmsBlock {
    active_by_level: Record<string, number>;
    active_total: number;
    last_24h_fired: number;
    trend_7d: TrendBucket[];
    recent_top5: AlarmSummary[];
}

export interface GatewayBrief {
    id: number;
    name: string;
    driver_type: string;
}

export interface GatewaysBlock {
    online: number;
    offline: number;
    unknown: number;
    offline_list: GatewayBrief[];
}

export interface OperationsBlock {
    notif_email_enabled: boolean;
    notif_telegram_enabled: boolean;
    notif_min_severity: string;
    recipe_loads_24h: number;
    writes_24h: number;
    logins_24h: number;
}

export interface ActivityEvent {
    type: 'alarm' | 'recipe' | 'write' | 'login';
    timestamp: string;
    title: string;
    details: string;
    severity?: string;
}

/** A figure of the strip of KPIs. */
export interface KPIWidget {
    key: string;
    label: string;
    /** null: not known. Of a custom KPI, note says why. */
    value: number | null;
    unit: string;
    /** Left out: as many as it takes. */
    decimals?: number;
    trend: 'up' | 'down' | 'flat';
    /** From the period before; null when there is nothing to compare with. */
    delta_pct: number | null;
    good_when: 'up' | 'down' | 'flat';
    target?: number;
    /** Left out without a target or a value. */
    target_met?: boolean;
    /** Of a custom KPI: its period, and how much of it is known, in percent. */
    from?: string;
    to?: string;
    coverage?: number;
    note?: KPINote;
}

/** Why a KPI has no value: nothing was read, the tag is not readable, the calculation failed. */
export type KPINote = 'no_data' | 'offline' | 'error';

export interface MaintenanceBlock {
    id: number;
    title: string;
    start_at: string;
    ends_at: string;
    reason?: string;
}

export interface ShiftBlock {
    shift_id: number;
    name: string;
    started_at: string;
    ends_at: string;
    time_left_min: number;
    operators: string[];
    alarms_this_shift: number;
}

/**
 * Where a factor comes from: the profile's tags, the usual values of the
 * area's tags, its critical alarms, several lines together. none: nothing is
 * set to measure it with; no-data: something is, and it says nothing.
 */
export type OEESource = 'tag' | 'values' | 'alarms' | 'rollup' | 'none' | 'no-data';

/** What whoever reads the figures has to be told. */
export type OEENote = 'good_exceeds_produced' | 'above_target' | 'run_time_not_measured';

export type OEEFactor = 'availability' | 'performance' | 'quality';

/** The figures of a line, or of several together. What is not known is null. */
export interface OEEFigures {
    oee: number | null;
    availability: number | null;
    performance: number | null;
    quality: number | null;
    /** How much of the planned time it is known for whether the line ran, in percent; null when nothing measures it. */
    coverage: number | null;
    pieces_produced: number | null;
    pieces_good: number | null;
    /** The produced pieces it is known how many were good of: the quality is about these. */
    pieces_checked: number | null;
    notes: OEENote[];
}

export interface OEESnapshot extends OEEFigures {
    availability_source: OEESource;
    performance_source: OEESource;
    quality_source: OEESource;
    /** The factors that are not in the OEE. */
    missing: OEEFactor[];
    window_minutes: number;
    target?: number;
    planned_minutes: number;
    /** No planned production in the window: off shift. */
    unplanned?: boolean;
    known_minutes: number;
    run_minutes: number;
    downtime_minutes: number;
    target_pieces_per_hour?: number;
}

/** A day of a trend. */
export interface OEEHistoryPoint {
    bucket: string;
    /** Which day, on the plant's clock: YYYY-MM-DD. */
    date: string;
    oee: number | null;
    unplanned?: boolean;
    coverage: number | null;
}

export type OEETagWarning = 'no_data' | 'text' | 'never_running' | 'never_stopped' | 'not_counting';

/** What a tag did in the last days, before it is chosen for a profile. */
export interface OEETagTestResult {
    tag_id: number;
    alias: string;
    code: string;
    data_type: string;
    unit: string;
    from: string;
    to: string;
    samples_count: number;
    /** null: the last reading was bad, or there is none. */
    current_value: number | null;
    current_at: string | null;
    min_value: number | null;
    max_value: number | null;
    /** How much of the time the value was known, in percent. */
    coverage: number | null;
    /** Of a counter: how much it went up. */
    increase?: number | null;
    /** Of a run tag: how much of the time the line ran, in percent. */
    run_percent?: number | null;
    warnings: OEETagWarning[];
    ok: boolean;
}

export interface OEEProfileSnapshot {
    profile_id: number;
    name: string;
    description?: string;
    area_id?: number;
    area_name?: string;
    enabled: boolean;
    snapshot: OEESnapshot;
}

// OEEOverview è la response top-level di /api/oee.
// - mode="legacy": un singolo snapshot (campo "legacy")
// - mode="profiles": lista di profili + rollup (campi "profiles" + "rollup")
export interface OEEOverview {
    mode: 'legacy' | 'profiles';
    profiles?: OEEProfileSnapshot[];
    rollup?: OEESnapshot;
    legacy?: OEESnapshot;
}

// Profilo OEE (modello DB) — usato dalla pagina admin.
export interface OEEProfile {
    id: number;
    org_id: number;
    name: string;
    description?: string;
    area_id?: number;
    area_name?: string;
    gateway_id?: number;
    run_time_tag_id?: number;
    produced_tag_id?: number;
    good_tag_id?: number;
    /** The values of the run tag that mean the line runs; without them, more than zero. */
    run_from?: number;
    run_to?: number;
    target_pieces_per_hour: number;
    window_minutes: number;
    target_oee: number;
    display_order: number;
    enabled: boolean;
    // Quando true (default), Availability divide per Planned Production
    // Time (window - pause turni - manutenzioni) invece di wall clock.
    respect_shifts: boolean;
    respect_maintenance: boolean;
    // Fonte dei fermi: 'values' (bande apprese, default) o 'alarms'.
    availability_mode: string;
}

export interface OEEProfileRequest {
    name: string;
    description?: string;
    area_id?: number | null;
    gateway_id?: number | null;
    run_time_tag_id?: number | null;
    produced_tag_id?: number | null;
    good_tag_id?: number | null;
    run_from?: number | null;
    run_to?: number | null;
    target_pieces_per_hour: number;
    window_minutes: number;
    target_oee: number;
    display_order: number;
    enabled: boolean;
    respect_shifts?: boolean;
    respect_maintenance?: boolean;
    availability_mode?: string;
}

/** The OEE of an hour, a day or a shift. */
export interface OEEHistoryRow extends OEEFigures {
    /** Left out: all the lines together. */
    profile_id?: number;
    profile_name?: string;
    bucket_start: string;
    bucket_end?: string;
    bucket_size: 'hour' | 'day' | 'shift';
    /** The day it began on, on the plant's clock: a night shift is of that day. */
    date: string;
    /** It is not over yet. */
    ongoing?: boolean;
    shift_id?: number;
    shift_name?: string;
    planned_min: number;
    known_min: number;
    run_min: number;
    downtime_min: number;
    availability_source?: OEESource;
    performance_source?: OEESource;
    quality_source?: OEESource;
}

export interface OEEHistoryAnswer {
    /** The plant's time zone. */
    tz: string;
    from: string;
    to: string;
    rows: OEEHistoryRow[];
}

/**
 * A period: instants, local times of the plant (2026-12-24, 2026-12-24 06:00),
 * or now, today, today-7d, now-24h. Left out: from a week ago to now.
 */
export interface OEEPeriod {
    from?: string;
    to?: string;
}

export interface DashboardOverview {
    generated_at: string;
    /** The clock of the plant's times. */
    tz: string;
    system: SystemStatus;
    alarms: AlarmsBlock;
    gateways: GatewaysBlock;
    operations: OperationsBlock;
    activity: ActivityEvent[];
    kpi: KPIWidget[];
    shift?: ShiftBlock | null;
    maintenance?: MaintenanceBlock | null;
    oee?: OEEOverview | null;
    /** The OEE could not be worked out. */
    oee_error?: string;
}

export const dashboardApi = {
    overview: async (signal?: AbortSignal): Promise<DashboardOverview> =>
        (await api.get('/dashboard/overview', { signal })).data,
};

export const oeeApi = {
    snapshot: async (signal?: AbortSignal): Promise<OEEOverview> => (await api.get('/oee', { signal })).data,
    /** The last seven days, all the lines together. */
    history: async (signal?: AbortSignal): Promise<OEEHistoryPoint[]> => (await api.get('/oee/history', { signal })).data ?? [],
    testTag: async (
        tagId: number, role: 'running' | 'counter', band?: { from?: number | null; to?: number | null }, signal?: AbortSignal,
    ): Promise<OEETagTestResult> =>
        (await api.get(`/oee/test-tag/${tagId}`, {
            params: { role, run_from: band?.from ?? undefined, run_to: band?.to ?? undefined }, signal,
        })).data,
    // Profiles CRUD
    listProfiles: async (): Promise<OEEProfile[]> => {
        const r = await api.get('/oee/profiles');
        return r.data ?? [];
    },
    createProfile: async (data: OEEProfileRequest): Promise<OEEProfile> => {
        const r = await api.post('/oee/profiles', data);
        return r.data;
    },
    updateProfile: async (id: number, data: OEEProfileRequest): Promise<OEEProfile> => {
        const r = await api.put(`/oee/profiles/${id}`, data);
        return r.data;
    },
    deleteProfile: async (id: number): Promise<void> => {
        await api.delete(`/oee/profiles/${id}`);
    },
    /** Downloads a file whose headings and times are in the language given, on the plant's clock. */
    exportCSV: async (type: 'history' | 'by-shift' | 'losses' | 'profiles', params: OEEPeriod & { profile_id?: number; lang?: string }): Promise<void> => {
        const file = `${type}.csv`;
        const r = await api.get<Blob>(`/oee/export/${file}`, { params, responseType: 'blob', timeout: 60_000 });
        const name = /filename="?([^";]+)"?/.exec(String(r.headers['content-disposition'] ?? ''))?.[1];
        saveBlob(r.data, name ?? `oee_${type}.csv`);
    },
    profileHistory: async (id: number, signal?: AbortSignal): Promise<OEEHistoryPoint[]> =>
        (await api.get(`/oee/profiles/${id}/history`, { signal })).data ?? [],
    /** The hours, the days or the shifts of a period, of a line or of all of them together. */
    historyV2: async (params: OEEPeriod & { profile_id?: number | null; bucket: 'hour' | 'day' | 'shift' }, signal?: AbortSignal): Promise<OEEHistoryAnswer> =>
        (await api.get('/oee/history-v2', { params, signal })).data,
    byShift: async (params: OEEPeriod & { profile_id?: number | null }, signal?: AbortSignal): Promise<OEEHistoryAnswer> =>
        (await api.get('/oee/by-shift', { params, signal })).data,
    /** Works the history of a period out again: the readings arrived late, or the profile was changed. */
    recompute: async (period: { from: string; to?: string }): Promise<{ tz: string; from: string; to: string; rows: number }> =>
        (await api.post('/oee/recompute', period, { timeout: 30 * 60_000 })).data,
    /** Where the time of a line went, by category of loss. */
    lossTree: async (params: OEEPeriod & { profile_id: number }, signal?: AbortSignal): Promise<OEELossTree> =>
        (await api.get('/oee/loss-tree', { params, signal })).data,
    reliability: async (id: number, period: OEEPeriod, signal?: AbortSignal): Promise<OEEReliability> =>
        (await api.get(`/oee/profiles/${id}/reliability`, { params: period, signal })).data,
    // Alert rules CRUD
    listAlertRules: async (): Promise<OEEAlertRule[]> => {
        const r = await api.get('/oee/alert-rules');
        return r.data ?? [];
    },
    createAlertRule: async (data: OEEAlertRuleRequest): Promise<OEEAlertRule> => {
        const r = await api.post('/oee/alert-rules', data);
        return r.data;
    },
    updateAlertRule: async (id: number, data: OEEAlertRuleRequest): Promise<OEEAlertRule> => {
        const r = await api.put(`/oee/alert-rules/${id}`, data);
        return r.data;
    },
    deleteAlertRule: async (id: number): Promise<void> => {
        await api.delete(`/oee/alert-rules/${id}`);
    },
    // Gerarchia Site → Area → Profile con rollup multi-livello.
    hierarchy: async (signal?: AbortSignal): Promise<OEEHierarchyResponse> => (await api.get('/oee/hierarchy', { signal })).data,
};

export interface OEEHierarchyNode {
    node_type: 'site' | 'area' | 'profile';
    id: number;
    name: string;
    snapshot: OEESnapshot;
    children?: OEEHierarchyNode[];
}

export interface OEEHierarchyResponse {
    sites: OEEHierarchyNode[];
    unassigned: OEEHierarchyNode | null;
}

export interface OEEAlertRule {
    id: number;
    profile_id?: number | null;
    name: string;
    metric: 'oee' | 'availability' | 'performance' | 'quality';
    op: '<' | '>';
    threshold: number;
    sustained_minutes: number;
    severity: 'info' | 'warning' | 'critical';
    enabled: boolean;
    last_notified_at?: string;
    last_state: 'normal' | 'violating';
    created_at: string;
    updated_at: string;
}

export interface OEEAlertRuleRequest {
    profile_id?: number | null;
    name: string;
    metric: 'oee' | 'availability' | 'performance' | 'quality';
    op: '<' | '>';
    threshold: number;
    sustained_minutes: number;
    severity: 'info' | 'warning' | 'critical';
    enabled: boolean;
}

export interface OEELossCategoryAgg {
    category_id: number;
    code: string;
    pillar: 'availability' | 'performance' | 'quality';
    display_label: string;
    color: string;
    events_count: number;
    total_minutes: number;
    percent_of_total: number;
}

export interface OEELossTree {
    tz: string;
    from: string;
    to: string;
    categories: OEELossCategoryAgg[];
    total_minutes: number;
}

/** How often a line breaks down and how long it takes to put it right. */
export interface OEEReliability {
    profile_id: number;
    tz: string;
    from: string;
    to: string;
    breakdown_count: number;
    /** null: the running time is not measured. */
    total_run_min: number | null;
    total_repair_min: number;
    /** null without a breakdown, or a running time. */
    mtbf_minutes: number | null;
    mtbf_hours: number | null;
    mttr_minutes: number | null;
    coverage: number | null;
}
