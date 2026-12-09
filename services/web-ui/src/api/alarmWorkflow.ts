import api from './client';

// The alarm workflow of ISA-18.2 (docs/modules/ALARMS.md): the console by state,
// acknowledgement with a comment, shelving, escalation, on-call, KPIs.

export type AlarmState = 'UNACK' | 'ACKED' | 'RTNUN' | 'NORM' | 'SHLVD' | 'DSUPR' | 'OOSRV';

export const ALARM_STATES: AlarmState[] = ['UNACK', 'RTNUN', 'ACKED', 'SHLVD', 'DSUPR', 'OOSRV'];
export const HIDDEN_STATES: AlarmState[] = ['SHLVD', 'DSUPR', 'OOSRV'];

export interface ShelfInfo {
    id: number;
    kind: 'shelved' | 'out_of_service';
    reason: string;
    by: string;
    since: string;
    until?: string;
}

export interface EscalationInfo {
    policy_id?: number;
    policy?: string;
    level: number;
    cycle: number;
    next_at?: string;
    stopped_at?: string;
    stop_reason?: string;
}

export interface ConsoleAlarm {
    id: number;
    tag_id: number;
    definition_id?: number;
    point: string;
    tag: string;
    site_id: number;
    site: string;
    area_id: number;
    area: string;
    asset_id?: number;
    machine?: string;
    alarm_type: string;
    severity: string;
    message: string;
    priority: number;
    state: AlarmState;
    core_state: AlarmState;
    status: string;
    value?: number;
    raised_at: string;
    cleared_at?: string;
    acked_at?: string;
    acked_by?: string;
    ack_comment?: string;
    cleared_by?: string;
    clear_note?: string;
    response_target_s: number;
    overdue: boolean;
    comment_required: boolean;
    suppressed_reason?: string;
    shelf?: ShelfInfo;
    escalation?: EscalationInfo;
    cause?: string;
    consequence?: string;
    corrective_action?: string;
}

export interface AlarmTransition {
    id: number;
    action: string;
    from: string;
    to: string;
    by: string;
    comment?: string;
    detail?: Record<string, unknown>;
    at: string;
}

export interface AlarmDetail extends ConsoleAlarm {
    transitions: AlarmTransition[];
}

export interface ConsoleFilter {
    state?: AlarmState[];
    priority?: number[];
    area_id?: number;
    asset_id?: number;
    tag_id?: number;
    q?: string;
    include_hidden?: boolean;
}

export interface ItemResult {
    id?: number;
    event_id?: number;
    ok: boolean;
    state?: string;
    code?: string;
    error?: string;
}

export interface AlarmSettings {
    ack_comment_priorities: number[];
    rtn_ack_required: boolean;
    response_targets_s: Record<string, number>;
    max_shelve_minutes: Record<string, number>;
    flood_threshold: number;
    stale_hours: number;
    chatter_count: number;
    chatter_window_s: number;
    fleeting_seconds: number;
    operator_positions: number;
}

export interface EscalationLevel {
    delay_s: number;
    user_ids?: number[];
    schedule_ids?: number[];
    channels?: string[];
    emails?: string[];
}

export interface EscalationPolicy {
    id: number;
    name: string;
    description: string;
    priorities: number[];
    levels: EscalationLevel[];
    repeat_count: number;
    repeat_interval_s: number;
    stop_on_clear: boolean;
    enabled: boolean;
}

export interface OnCallOverride {
    id: number;
    schedule_id: number;
    user_id: number;
    username: string;
    starts_at: string;
    ends_at: string;
    reason: string;
    created_by: string;
}

export interface OnCallSchedule {
    id: number;
    name: string;
    description: string;
    enabled: boolean;
    timezone: string;
    rotation: 'daily' | 'weekly';
    handoff_time: string;
    handoff_weekday: number;
    start_date: string;
    participants: number[];
    overrides: OnCallOverride[];
}

export interface OnCallNow {
    schedule_id: number;
    schedule: string;
    timezone: string;
    on_call: boolean;
    user_id?: number;
    username?: string;
    full_name?: string;
    email?: string;
    from?: string;
    until?: string;
    override: boolean;
}

export interface KPIPoint {
    point: string;
    tag_id: number;
    tag: string;
    message: string;
    count: number;
    percent?: number;
    max_in_window?: number;
    since?: string;
}

export interface AlarmKPI {
    from: string;
    to: string;
    total: number;
    by_priority: Record<string, number>;
    avg_per_10min: number;
    avg_per_hour: number;
    avg_per_day: number;
    max_per_10min: number;
    max_per_hour: number;
    intervals_10min: number;
    flood_intervals: number;
    percent_time_in_flood: number;
    flood_threshold: number;
    top: KPIPoint[];
    top10_percent: number;
    chattering: KPIPoint[];
    fleeting_count: number;
    fleeting: KPIPoint[];
    stale_count: number;
    stale: KPIPoint[];
    standing_count: number;
    shelved_count: number;
    suppressed_count: number;
    out_of_service_count: number;
    mtta_s: number | null;
    mttr_s: number | null;
    acked_within_target_pct: number | null;
    acked: number;
    isa_targets: Record<string, number>;
}

/** An alarm transition as the realtime WebSocket carries it ({kind: "alarm"}). */
export interface AlarmRealtimeEvent {
    kind: 'alarm';
    event_id?: number;
    tag_id: number;
    status: string;
    state?: AlarmState;
    previous_state?: AlarmState;
    transition?: string;
    priority?: number;
    by?: string;
    comment?: string;
    ts: number;
}

export const alarmWorkflowApi = {
    console: async (f: ConsoleFilter = {}): Promise<ConsoleAlarm[]> => {
        const params: Record<string, string> = {};
        if (f.state?.length) params.state = f.state.join(',');
        if (f.priority?.length) params.priority = f.priority.join(',');
        if (f.area_id) params.area_id = String(f.area_id);
        if (f.asset_id) params.asset_id = String(f.asset_id);
        if (f.tag_id) params.tag_id = String(f.tag_id);
        if (f.q) params.q = f.q;
        if (f.include_hidden) params.include_hidden = 'true';
        const r = await api.get('/alarms/console', { params });
        return r.data ?? [];
    },
    get: async (id: number): Promise<AlarmDetail> => (await api.get(`/alarms/${id}`)).data,
    ack: async (ids: number[], comment: string): Promise<{ acknowledged: number; results: ItemResult[] }> =>
        (await api.post('/alarms/ack', { ids, comment })).data,
    note: async (id: number, note: string): Promise<void> => {
        await api.post(`/alarms/${id}/notes`, { note });
    },
    close: async (id: number, note: string): Promise<void> => {
        await api.post(`/alarms/${id}/close`, { note });
    },
    shelve: async (ids: number[], minutes: number, reason: string): Promise<{ done: number; results: ItemResult[] }> =>
        (await api.post('/alarms/shelve', { ids, minutes, reason })).data,
    unshelve: async (ids: number[]): Promise<{ done: number; results: ItemResult[] }> =>
        (await api.post('/alarms/unshelve', { ids })).data,
    outOfService: async (ids: number[], reason: string): Promise<{ done: number; results: ItemResult[] }> =>
        (await api.post('/alarms/out-of-service', { ids, reason })).data,
    returnToService: async (ids: number[]): Promise<{ done: number; results: ItemResult[] }> =>
        (await api.post('/alarms/return-to-service', { ids })).data,
    kpi: async (from: Date, to: Date, areaId?: number): Promise<AlarmKPI> => {
        const params: Record<string, string> = { from: from.toISOString(), to: to.toISOString() };
        if (areaId) params.area_id = String(areaId);
        return (await api.get('/alarms/kpi', { params })).data;
    },
    settings: async (): Promise<AlarmSettings> => (await api.get('/alarms/settings')).data,
    saveSettings: async (s: Partial<AlarmSettings>): Promise<AlarmSettings> => (await api.put('/alarms/settings', s)).data,
    policies: async (): Promise<EscalationPolicy[]> => (await api.get('/alarms/escalation-policies')).data ?? [],
    savePolicy: async (p: Omit<EscalationPolicy, 'id'> & { id?: number }): Promise<EscalationPolicy> =>
        p.id ? (await api.put(`/alarms/escalation-policies/${p.id}`, p)).data : (await api.post('/alarms/escalation-policies', p)).data,
    deletePolicy: async (id: number): Promise<void> => {
        await api.delete(`/alarms/escalation-policies/${id}`);
    },
    schedules: async (): Promise<OnCallSchedule[]> => (await api.get('/alarms/oncall/schedules')).data ?? [],
    saveSchedule: async (s: Omit<OnCallSchedule, 'id' | 'overrides'> & { id?: number }): Promise<OnCallSchedule> =>
        s.id ? (await api.put(`/alarms/oncall/schedules/${s.id}`, s)).data : (await api.post('/alarms/oncall/schedules', s)).data,
    deleteSchedule: async (id: number): Promise<void> => {
        await api.delete(`/alarms/oncall/schedules/${id}`);
    },
    addOverride: async (scheduleId: number, o: { user_id: number; starts_at: string; ends_at: string; reason: string }): Promise<OnCallOverride> =>
        (await api.post(`/alarms/oncall/schedules/${scheduleId}/overrides`, o)).data,
    deleteOverride: async (scheduleId: number, id: number): Promise<void> => {
        await api.delete(`/alarms/oncall/schedules/${scheduleId}/overrides/${id}`);
    },
    onCallNow: async (): Promise<OnCallNow[]> => (await api.get('/alarms/oncall/now')).data ?? [],
};

/** Seconds as "1 h 05 min", "4 min", "12 s". */
export function formatSeconds(s: number | null | undefined): string {
    if (s === null || s === undefined || Number.isNaN(s)) return '—';
    const v = Math.round(s);
    if (v < 60) return `${v} s`;
    if (v < 3600) return `${Math.floor(v / 60)} min${v % 60 ? ` ${String(v % 60).padStart(2, '0')} s` : ''}`;
    const h = Math.floor(v / 3600);
    const m = Math.floor((v % 3600) / 60);
    return `${h} h${m ? ` ${String(m).padStart(2, '0')} min` : ''}`;
}

/** The order a console sorts states in: what needs the operator first. */
export function stateRank(s: AlarmState): number {
    return ['UNACK', 'RTNUN', 'ACKED', 'SHLVD', 'DSUPR', 'OOSRV', 'NORM'].indexOf(s);
}

/** Whether a realtime message is an alarm transition (tag values carry no kind). */
export function isAlarmEvent(msg: unknown): msg is AlarmRealtimeEvent {
    return typeof msg === 'object' && msg !== null && (msg as { kind?: unknown }).kind === 'alarm';
}

/** Green within ISA-18.2's acceptable figure, amber within manageable, red beyond. */
export function kpiTone(value: number, acceptable: number, manageable: number): 'good' | 'warn' | 'bad' {
    if (value <= acceptable) return 'good';
    if (value <= manageable) return 'warn';
    return 'bad';
}
