import api from './client';

// Building automation (module building_automation, docs/modules/AUTOMATION.md):
// time programs, holiday calendars, scenes and overrides run by the server
// on points of any protocol. A switched-off module answers 403 module_disabled.

export type ProgramValue = number | boolean | string;
export type ValueType = 'number' | 'bool' | 'enum' | 'text';

export interface ProgramEvent { time: string; value: ProgramValue }

export interface ProgramException {
    name: string;
    calendar_id?: number;
    date?: string;
    to?: string;
    priority: number;
    events: ProgramEvent[];
}

export interface EnumOption { value: number; label: string }

export interface Program {
    value_type: ValueType;
    options?: EnumOption[];
    /** Monday first. */
    weekly: ProgramEvent[][];
    exceptions: ProgramException[];
    default_value?: ProgramValue | null;
    effective_from?: string;
    effective_to?: string;
}

export interface Override {
    value: ProgramValue;
    until: string;
    by: string;
    at: string;
    reason?: string;
}

export interface ProgramState {
    in_force: boolean;
    value: ProgramValue | null;
    since?: string;
    source?: string;
}

export interface Transition { at: string; value: ProgramValue; source: string; day: string }

export interface Schedule extends Program {
    id: number;
    org_id: number;
    name: string;
    description: string;
    enabled: boolean;
    site_id?: number | null;
    timezone?: string;
    tag_ids: number[];
    scene_id?: number | null;
    resync_on_start: boolean;
    override?: Override | null;
    last_value?: ProgramValue | null;
    last_run_at?: string;
    last_status?: string;
    zone: string;
    now: ProgramState;
    next?: Transition | null;
}

export type ScheduleInput = Omit<Schedule, 'id' | 'org_id' | 'zone' | 'now' | 'next' | 'override' | 'last_value' | 'last_run_at' | 'last_status'>;

export interface Preview {
    zone: string;
    from: string;
    to: string;
    start: ProgramState;
    transitions: Transition[];
}

export type EntryKind = 'date' | 'range' | 'yearly' | 'easter';

export interface CalendarEntry { kind: EntryKind; name?: string; date?: string; to?: string; offset?: number }

export interface AutomationCalendar {
    id: number;
    name: string;
    description: string;
    entries: CalendarEntry[];
    used_by: number;
    updated_at: string;
}

export interface CalendarPreset { key: string; name: string; entries: CalendarEntry[] }

export interface CalendarDays { calendar: AutomationCalendar; year: number; days: { date: string; name?: string }[] }

export interface SceneStep { tag_id: number; value: ProgramValue; delay_ms?: number; alias?: string; data_type?: string }

export interface Scene {
    id: number;
    name: string;
    description: string;
    steps: SceneStep[];
    restore_on_deactivate: boolean;
    active: boolean;
    activated_at?: string;
    activated_by?: string;
    updated_at: string;
}

export interface WriteResult { tag_id: number; alias?: string; value: ProgramValue; ok: boolean; error?: string }

export interface Run {
    id: number;
    kind: 'schedule' | 'scene';
    ref_id: number;
    ref_name: string;
    trigger: string;
    actor: string;
    at: string;
    scheduled_at?: string;
    status: 'ok' | 'partial' | 'failed' | 'skipped' | 'missed' | 'running';
    value?: ProgramValue;
    results: WriteResult[];
    detail?: string;
}

export interface OverrideRequest {
    value: ProgramValue;
    minutes?: number;
    until_next_event?: boolean;
    until?: string;
    reason?: string;
}

// Writing to the plant waits for the drivers' acknowledgements.
const slow = { timeout: 30_000 };

export const automationApi = {
    schedules: async (): Promise<Schedule[]> => (await api.get('/automation/schedules')).data,
    schedule: async (id: number): Promise<Schedule> => (await api.get(`/automation/schedules/${id}`)).data,
    saveSchedule: async (s: Partial<ScheduleInput> & { id?: number }): Promise<Schedule> =>
        s.id ? (await api.put(`/automation/schedules/${s.id}`, s)).data : (await api.post('/automation/schedules', s)).data,
    deleteSchedule: async (id: number) => { await api.delete(`/automation/schedules/${id}`); },
    preview: async (id: number, from?: string, to?: string): Promise<Preview> =>
        (await api.get(`/automation/schedules/${id}/preview`, { params: { from, to } })).data,
    override: async (id: number, req: OverrideRequest): Promise<{ override: Override; run: Run }> =>
        (await api.post(`/automation/schedules/${id}/override`, req, slow)).data,
    cancelOverride: async (id: number): Promise<{ run: Run | null }> => (await api.delete(`/automation/schedules/${id}/override`, slow)).data,
    apply: async (id: number): Promise<Run> => (await api.post(`/automation/schedules/${id}/apply`, {}, slow)).data,

    calendars: async (): Promise<AutomationCalendar[]> => (await api.get('/automation/calendars')).data,
    calendar: async (id: number, year?: number): Promise<CalendarDays> => (await api.get(`/automation/calendars/${id}`, { params: { year } })).data,
    presets: async (): Promise<CalendarPreset[]> => (await api.get('/automation/calendar-presets')).data,
    saveCalendar: async (c: Partial<AutomationCalendar> & { preset?: string }): Promise<AutomationCalendar> =>
        c.id ? (await api.put(`/automation/calendars/${c.id}`, c)).data : (await api.post('/automation/calendars', c)).data,
    deleteCalendar: async (id: number) => { await api.delete(`/automation/calendars/${id}`); },

    scenes: async (): Promise<Scene[]> => (await api.get('/automation/scenes')).data,
    saveScene: async (s: Partial<Scene>): Promise<Scene> =>
        s.id ? (await api.put(`/automation/scenes/${s.id}`, s)).data : (await api.post('/automation/scenes', s)).data,
    deleteScene: async (id: number) => { await api.delete(`/automation/scenes/${id}`); },
    activate: async (id: number): Promise<Run> => (await api.post(`/automation/scenes/${id}/activate`, {}, slow)).data,
    deactivate: async (id: number): Promise<Run> => (await api.post(`/automation/scenes/${id}/deactivate`, {}, slow)).data,

    runs: async (params: { kind?: string; ref_id?: number; limit?: number } = {}): Promise<Run[]> =>
        (await api.get('/automation/runs', { params })).data,
};
