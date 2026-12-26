import api from './client';

// The module Risorse e prenotazioni (docs/modules/RESOURCES.md): what is
// booked, made ready before each booking and shut down after it, the
// services charged to the customers, the figures. Changes to the
// configuration are the administrators'; any member books and overrides.

export type OnOff = 'on' | 'off';
export type Mode = 'auto' | OnOff;

/** Where a service is metered at a resource. */
export interface ServicePoint {
    service_id: number;
    code: string;
    name: string;
    run_tag_id: number | null;
    power_tag_id: number | null;
}

/** What an administrator writes of a resource. */
export interface ResourceInput {
    code: string;
    name: string;
    /** The organization's own word (room, bay, berth…). */
    kind: string;
    site_id: number | null;
    command_tag_id: number | null;
    on_value: number;
    off_value: number;
    /** release: at the end of a booking a BACnet point goes back to its schedule. */
    off_mode: 'write' | 'release';
    /** null: the settings'. */
    lead_min: number | null;
    lag_min: number | null;
    power_kw: number;
    /** HH:MM, the hours it would keep without bookings. */
    fixed_start: string;
    fixed_end: string;
    /** The days of those hours, 0 Sunday … 6 Saturday; none: every day. */
    fixed_days: number[];
    avail_tag_id: number | null;
    services: Pick<ServicePoint, 'service_id' | 'run_tag_id' | 'power_tag_id'>[];
    enabled: boolean;
}

export interface Resource extends Omit<ResourceInput, 'services'> {
    id: number;
    services: ServicePoint[];
    mode: Mode;
    mode_until: string | null;
    mode_by: string;
    /** The last command sent, '' before any. */
    state: '' | OnOff;
    state_changed_at: string | null;
}

/** A stretch of time a resource must run in, and the bookings that call for it. */
export interface RunWindow { start: string; end: string; bookings: number[] }

export interface ResourceStatus extends Resource {
    desired: OnOff;
    window?: RunWindow;
    /** Within a day. */
    next?: RunWindow;
}

export interface ResourceAction {
    id: number;
    resource_id: number;
    resource: string;
    action: OnOff;
    /** "booking" or "manual:<user>". */
    reason: string;
    booking_id?: number;
    ok: boolean;
    detail: string;
    attempts: number;
    at: string;
}

export interface Booking {
    id: number;
    external_id: string;
    title: string;
    /** The resource's code, perhaps of one not configured yet. */
    resource: string;
    customer: string;
    people?: number;
    status: string;
    cancelled: boolean;
    start?: string;
    end?: string;
    estimated_start?: string;
    estimated_end?: string;
    actual_start?: string;
    actual_end?: string;
    /** When it takes the resource, worked out by the server. */
    from: string;
    to: string;
    /** "manual", "api" or "connector:<name>". */
    source: string;
    updated_at: string;
}

/** The fields of a booking to write: null empties one, one left out stays. */
export interface BookingInput {
    resource?: string | null;
    title?: string | null;
    customer?: string | null;
    people?: number | null;
    start?: string | null;
    end?: string | null;
    cancelled?: boolean;
}

export interface SavedBooking extends Booking { new: boolean; overlaps: Booking[]; unknown_resource?: boolean }

export interface ResourcePlan {
    resource: Resource;
    bookings: Booking[];
    windows: RunWindow[];
    actions: ResourceAction[];
    /** The last command that went through before the period, '' for none. */
    before: '' | OnOff;
    desired: OnOff;
    next?: RunWindow;
}

export interface ResourceSettings {
    timezone: string;
    lead_min: number;
    lag_min: number;
    default_min: number;
    merge_gap_min: number;
    price_kwh: number;
    energy_tag_id: number | null;
    currency: string;
}

/** price_kwh null: the organization's price. */
export interface ServiceInput {
    code: string;
    name: string;
    rate_per_hour: number;
    price_kwh: number | null;
    /** The power over which it counts as running where only its power is metered. */
    run_threshold_kw: number;
}
export interface Service extends ServiceInput { id: number }

export interface ConnectorFormat {
    time_layout: string;
    date_layout: string;
    start_values: string[] | null;
    end_values: string[] | null;
    cancel_values: string[] | null;
}

export interface ConnectorConfig {
    url?: string;
    items_path?: string;
    interval_min?: number;
    delimiter?: string;
    auth_header?: string;
    auth_prefix?: string;
    format: ConnectorFormat;
}

export interface ConnectorInput {
    name: string;
    kind: 'rest' | 'csv';
    config: ConnectorConfig;
    mapping: Record<string, string>;
    enabled: boolean;
    /** Left out: the stored one stays; '' removes it. */
    secret?: string;
}

export interface Connector extends Omit<ConnectorInput, 'secret'> {
    id: number;
    has_secret: boolean;
    last_run_at?: string;
    last_status: string;
}

export interface ImportResult {
    records: number;
    created: number;
    updated: number;
    unchanged: number;
    errors: number;
    notes?: string[];
    /** The codes read that no resource has, the first 20. */
    unknown_resources?: string[];
}

export interface Usage { sessions: number; hours: number; kwh: number; energy_cost: number; time_cost: number; total: number }
export interface ChargeLine extends Usage { service: string; name: string }

/** What a customer, or one booking, owes. */
export interface Charge extends Usage {
    /** '' for a booking without one, and for what nobody had booked. */
    customer: string;
    /** Left out for what nobody had booked: one of these for each resource. */
    booking_id?: number;
    booking?: string;
    resource?: string;
    lines: ChargeLine[];
}

export interface ServiceSession {
    resource: string;
    service: string;
    start: string;
    end: string;
    hours: number;
    kwh: number;
    booking_id?: number;
    booking?: string;
    customer?: string;
}

export interface ChargesReport {
    from: string;
    to: string;
    price_kwh: number;
    price_source: 'energy' | 'configured';
    currency: string;
    services: Service[];
    by_customer: Charge[];
    by_booking: Charge[];
    sessions: ServiceSession[];
    total: number;
}

export interface Savings { run_hours: number; fixed_hours: number; saved_hours: number; saved_kwh: number; saved_cost: number; saved_pct: number }

export interface SavingsReport {
    price_kwh: number;
    price_source: 'energy' | 'configured';
    currency: string;
    /** basis: from the commands sent, or from the plan before any. */
    resources: (Savings & { resource: string; basis: 'commands' | 'plan' })[];
    total: Savings;
}

export interface ResourceKpis {
    bookings: number;
    cancelled: number;
    people: number;
    energy_kwh: number | null;
    energy_source: string;
    /** The part of the period gone by, 0 to 1, over which the energy is known. */
    energy_coverage: number | null;
    kwh_per_person: number | null;
    /** % by resource code. */
    utilization: Record<string, number>;
    utilization_mean: number | null;
    availability: Record<string, number>;
    /** The part of the period gone by, 0 to 1, over which each availability is known. */
    availability_coverage: Record<string, number>;
    availability_mean: number | null;
}

export interface Period { from: string; to: string }

const BASE = '/resources';
// A pull waits for the other system, the figures read the whole period's history.
const slow = { timeout: 60_000 };

export const resourcesApi = {
    list: async (): Promise<ResourceStatus[]> => (await api.get(BASE)).data,
    save: async (r: ResourceInput, id?: number): Promise<Resource> =>
        (id ? await api.put(`${BASE}/${id}`, r) : await api.post(BASE, r)).data,
    remove: async (id: number) => { await api.delete(`${BASE}/${id}`); },
    setMode: async (id: number, mode: Mode, until?: string): Promise<Resource> => (await api.put(`${BASE}/${id}/mode`, { mode, until })).data,
    plan: async (id: number, p: Period): Promise<ResourcePlan> => (await api.get(`${BASE}/${id}/plan`, { params: p })).data,
    actions: async (): Promise<ResourceAction[]> => (await api.get(`${BASE}/actions`)).data,

    settings: async (): Promise<ResourceSettings> => (await api.get(`${BASE}/settings`)).data,
    saveSettings: async (s: ResourceSettings): Promise<ResourceSettings> => (await api.put(`${BASE}/settings`, s)).data,

    services: async (): Promise<Service[]> => (await api.get(`${BASE}/services`)).data,
    saveService: async (s: ServiceInput, id?: number): Promise<Service> =>
        (id ? await api.put(`${BASE}/services/${id}`, s) : await api.post(`${BASE}/services`, s)).data,
    removeService: async (id: number) => { await api.delete(`${BASE}/services/${id}`); },

    bookings: async (p?: Period): Promise<Booking[]> => (await api.get(`${BASE}/bookings`, { params: p })).data,
    /** The customers of a period's bookings, the last to book first. */
    customers: async (p: Period): Promise<string[]> => (await api.get(`${BASE}/customers`, { params: p })).data,
    saveBooking: async (b: BookingInput, id?: number): Promise<SavedBooking> =>
        (id ? await api.put(`${BASE}/bookings/${id}`, b) : await api.post(`${BASE}/bookings`, b)).data,
    removeBooking: async (id: number) => { await api.delete(`${BASE}/bookings/${id}`); },

    fields: async (): Promise<string[]> => (await api.get(`${BASE}/fields`)).data,
    connectors: async (): Promise<Connector[]> => (await api.get(`${BASE}/connectors`)).data,
    saveConnector: async (c: ConnectorInput, id?: number): Promise<Connector> =>
        (id ? await api.put(`${BASE}/connectors/${id}`, c) : await api.post(`${BASE}/connectors`, c)).data,
    removeConnector: async (id: number) => { await api.delete(`${BASE}/connectors/${id}`); },
    runConnector: async (id: number): Promise<ImportResult> => (await api.post(`${BASE}/connectors/${id}/run`, {}, slow)).data,
    importFile: async (id: number, file: File): Promise<ImportResult> => {
        const form = new FormData();
        form.append('file', file);
        return (await api.post(`${BASE}/connectors/${id}/import`, form, { headers: { 'Content-Type': 'multipart/form-data' }, timeout: 120_000 })).data;
    },

    charges: async (p: Period): Promise<ChargesReport> => (await api.get(`${BASE}/charges`, { params: p, ...slow })).data,
    savings: async (p: Period): Promise<SavingsReport> => (await api.get(`${BASE}/savings`, { params: p, ...slow })).data,
    kpis: async (p: Period): Promise<ResourceKpis> => (await api.get(`${BASE}/kpis`, { params: p, ...slow })).data,
};
