import api from './client';

// Space occupancy (module occupancy, docs/modules/OCCUPANCY.md): spaces with
// their live state, bookings, changes of state, utilization analytics.

export type SourceKind = 'people_counter' | 'presence' | 'access_count' | 'wifi_count';

export interface OccSource { id?: number; kind: SourceKind; tag_id: number; alias?: string; invert: boolean; scale: number }

export interface OccState {
    occupied: boolean;
    count: number;
    booked: boolean;
    raw: boolean;
    raw_since: string;
    since: string;
    stale: boolean;
    updated_at: string;
}

export interface Space {
    id?: number;
    site_id: number;
    name: string;
    floor: string;
    capacity: number;
    area_m2: number;
    on_delay_s: number;
    off_delay_s: number;
    count_mode: 'max' | 'sum';
    sources: OccSource[];
    scene_occupied_id: number | null;
    scene_vacant_id: number | null;
    schedule_id: number | null;
    override_value?: unknown;
    override_max_min: number;
    energy_meter_id: number | null;
    underused_pct: number;
    enabled: boolean;
    notes: string;
    state?: OccState;
}

export interface OccEvent { id: number; space_id: number; space: string; at: string; occupied: boolean; count: number; detail: string }

export interface Booking {
    id?: number;
    space_id: number;
    external_id?: string;
    title: string;
    organizer?: string;
    starts_at: string;
    ends_at: string;
    attendees: number;
    cancelled?: boolean;
    source?: string;
}

export interface Utilization {
    space_id: number;
    name: string;
    capacity: number;
    observed_h: number;
    occupied_h: number;
    occupancy_pct: number;
    work_occupancy_pct: number;
    avg_count: number;
    peak_count: number;
    peak_util_pct: number | null;
    avg_util_pct: number | null;
    person_hours: number;
    booked_h: number;
    no_show_h: number;
    underused: boolean;
    /** Monday first, 24 hours, null where never observed. */
    heatmap: (number | null)[][];
    kwh?: number;
    kwh_per_occupant?: number;
    kwh_per_person_hour?: number;
}

export const occupancyApi = {
    spaces: async (siteId?: number): Promise<Space[]> => (await api.get('/occupancy/spaces', { params: { site_id: siteId } })).data ?? [],
    saveSpace: async (s: Space): Promise<Space> => (s.id ? await api.put(`/occupancy/spaces/${s.id}`, s) : await api.post('/occupancy/spaces', s)).data,
    deleteSpace: async (id: number) => api.delete(`/occupancy/spaces/${id}`),
    events: async (spaceId?: number): Promise<OccEvent[]> => (await api.get('/occupancy/events', { params: { space_id: spaceId, limit: 200 } })).data ?? [],
    bookings: async (spaceId?: number): Promise<Booking[]> => (await api.get('/occupancy/bookings', { params: { space_id: spaceId } })).data ?? [],
    saveBooking: async (b: Booking): Promise<Booking> => (await api.post('/occupancy/bookings', b)).data,
    deleteBooking: async (id: number) => api.delete(`/occupancy/bookings/${id}`),
    analytics: async (q: { site_id?: number; space_id?: number; from?: string; to?: string }): Promise<{ from: string; to: string; zone: string; spaces: Utilization[] }> =>
        (await api.get('/occupancy/analytics', { params: q })).data,
};
