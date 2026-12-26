import api from './client';

// Special systems (module special_systems, docs/modules/SPECIAL_SYSTEMS.md):
// fire, intrusion, access, CCTV, elevators, emergency lighting, any other
// system. Read-only supervision; a command exists only when an administrator
// enables it.

export type SystemKind = 'fire' | 'intrusion' | 'access' | 'cctv' | 'elevator' | 'emergency_lighting' | 'other';
export type PointState = 'normal' | 'alarm' | 'fault' | 'disabled' | 'test' | 'isolated' | 'unknown';

export interface StateRule { match: string; state: PointState; text?: string }

export interface EventMapping { point_path: string; state_path: string; text_path?: string; time_path?: string; state_map: StateRule[] }

export interface Command { key: string; label: string; tag_id: number; value: unknown }

export interface SpecialSystem {
    id?: number;
    site_id: number;
    kind: SystemKind;
    name: string;
    vendor: string;
    model: string;
    notes: string;
    ingest_key: string;
    mapping: EventMapping;
    auto_create: boolean;
    commands_enabled: boolean;
    commands: Command[];
    enabled: boolean;
    alarm_tag_id?: number | null;
    counts?: Record<string, number>;
}

export interface Camera { id?: number; site_id: number; name: string; snapshot_url: string; stream_url: string; vms_url: string; notes: string }

export interface Point {
    id?: number;
    system_id: number;
    kind: string;
    code: string;
    name: string;
    location: string;
    tag_id: number | null;
    state_map: StateRule[];
    camera_id: number | null;
    state?: PointState;
    state_text?: string;
    since?: string | null;
    alarm_event_id?: number | null;
    last_value?: string;
}

export interface PointView extends Point { system: string; system_kind: SystemKind; severity: string; camera?: Camera }

export interface SpecialEvent {
    id: number;
    system_id: number;
    system: string;
    kind: SystemKind;
    point_id: number;
    point: string;
    code: string;
    state: PointState;
    prev: PointState;
    text: string;
    at: string;
    source: string;
    severity: string;
    alarm_event_id: number | null;
    camera?: Camera;
}

export interface Dashboard {
    systems: (SpecialSystem & { worst: PointState })[];
    active: PointView[];
    excluded: PointView[];
    recent: SpecialEvent[];
    counts: Record<string, number>;
}

const save = async <T extends { id?: number }>(path: string, body: T): Promise<T> =>
    (body.id ? await api.put(`${path}/${body.id}`, body) : await api.post(path, body)).data;

export const specialSystemsApi = {
    dashboard: async (siteId?: number): Promise<Dashboard> => (await api.get('/special-systems/dashboard', { params: { site_id: siteId } })).data,
    systems: async (siteId?: number): Promise<SpecialSystem[]> => (await api.get('/special-systems/systems', { params: { site_id: siteId } })).data ?? [],
    system: async (id: number): Promise<{ system: SpecialSystem; points: Point[] }> => (await api.get(`/special-systems/systems/${id}`)).data,
    saveSystem: (s: SpecialSystem) => save('/special-systems/systems', s),
    deleteSystem: async (id: number) => api.delete(`/special-systems/systems/${id}`),
    pushEvents: async (id: number, doc: unknown) => (await api.post(`/special-systems/systems/${id}/events`, doc)).data,
    command: async (id: number, key: string) => (await api.post(`/special-systems/systems/${id}/commands/${key}`)).data,
    savePoint: (p: Point) => save('/special-systems/points', p),
    deletePoint: async (id: number) => api.delete(`/special-systems/points/${id}`),
    cameras: async (siteId?: number): Promise<Camera[]> => (await api.get('/special-systems/cameras', { params: { site_id: siteId } })).data ?? [],
    saveCamera: (c: Camera) => save('/special-systems/cameras', c),
    deleteCamera: async (id: number) => api.delete(`/special-systems/cameras/${id}`),
    events: async (q: { site_id?: number; system_id?: number; state?: string; limit?: number } = {}): Promise<SpecialEvent[]> =>
        (await api.get('/special-systems/events', { params: q })).data ?? [],
};
