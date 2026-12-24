import api from './client';

// Scheduled reports (internal/reports, docs/modules/REPORTS.md): templates of
// sections rendered to PDF and Excel over a period, optionally split into
// time bands (F1/F2/F3), schedules that run and email them, the archive.

/** Sections of the Energia pack (internal/energy): their settings are in params. */
export type EnergySectionType = 'energy_cost' | 'energy_balance' | 'energy_co2' | 'enpi' | 'energy_yoy' | 'energy_peaks';
export const ENERGY_SECTION_TYPES: EnergySectionType[] = ['energy_cost', 'energy_balance', 'energy_co2', 'enpi', 'energy_yoy', 'energy_peaks'];
/** Sections of the MES (docs/modules/MES.md): they read the orders, stops, SPC and machines themselves;
 * params {machines, characteristics} narrow them, mes_energy_savings takes the Energia params. */
export type MesSectionType = 'mes_oee' | 'mes_orders' | 'mes_downtime' | 'mes_spc' | 'mes_interconnection' | 'mes_energy_savings';
export const MES_SECTIONS: MesSectionType[] = ['mes_oee', 'mes_orders', 'mes_downtime', 'mes_spc', 'mes_interconnection', 'mes_energy_savings'];
/** Sections of the advanced buildings (docs/modules/BUILDINGS.md, AIRPORT.md, CMMS.md), each of its module. */
export type BuildingsSectionType = 'fdd_faults' | 'airport_kpis' | 'airport_chargeback' | 'airport_hvac_savings' | 'cmms_summary';
export const BUILDINGS_SECTIONS: { type: BuildingsSectionType; module: string }[] = [
    { type: 'fdd_faults', module: 'fdd' }, { type: 'airport_kpis', module: 'airport' }, { type: 'airport_chargeback', module: 'airport' },
    { type: 'airport_hvac_savings', module: 'airport' }, { type: 'cmms_summary', module: 'cmms' },
];
/** The list of an entity's records with their custom fields as columns (docs/modules/CUSTOM_FIELDS.md). */
export type CustomSectionType = 'custom_records';
export type SectionType = 'table' | 'chart' | 'kpi' | 'alarms' | 'alarm_kpi' | 'text' | EnergySectionType | MesSectionType | BuildingsSectionType | CustomSectionType;
export type Aggregate = 'avg' | 'min' | 'max' | 'last' | 'sum' | 'count' | 'delta' | 'integral';
export type PeriodKind = 'day' | 'week' | 'month' | 'custom';
export type ReportFormat = 'pdf' | 'xlsx';

export interface Tile {
    label: string;
    tag_id: number;
    aggregate: Aggregate;
    band?: string;
    unit?: string;
    decimals?: number;
}

export interface Section {
    type: SectionType;
    title?: string;
    tags?: number[];
    aggregates?: Aggregate[];
    by_band?: boolean;
    decimals?: number;
    chart?: 'line' | 'bar';
    aggregate?: Aggregate;
    interval?: 'auto' | 'hour' | 'day';
    stacked?: boolean;
    tiles?: Tile[];
    severities?: string[];
    top?: number;
    list?: boolean;
    limit?: number;
    text?: string;
    /** Settings of a pack's section: {site_id, carrier, enpi_id, baseline_id, meter_id, top} or {machines, characteristics}. */
    params?: Record<string, unknown>;
}

export interface Definition {
    title: string;
    language?: 'it' | 'en';
    orientation?: 'portrait' | 'landscape';
    header: { show_organization: boolean; show_logo: boolean; site_id?: number; subtitle?: string };
    sections: Section[];
    calendar?: string;
    vertical?: string;
}

export interface ReportTemplate {
    id: number;
    name: string;
    description: string;
    definition: Definition;
    created_by: string;
    created_at: string;
    updated_at: string;
}

export interface PeriodSpec {
    kind: PeriodKind;
    offset: number;
    from?: string;
    to?: string;
}

export interface Recipients {
    user_ids: number[];
    emails: string[];
}

export interface ReportSchedule {
    id: number;
    template_id: number;
    template_name?: string;
    name: string;
    cron: string;
    timezone: string;
    period: PeriodSpec;
    formats: ReportFormat[];
    recipients: Recipients;
    enabled: boolean;
    next_run_at: string | null;
    last_run_at: string | null;
    last_status: string;
}

export type ScheduleInput = Omit<ReportSchedule, 'id' | 'next_run_at' | 'last_run_at' | 'last_status' | 'template_name'>;

export interface Band { key: string; name?: string; color?: string }
export interface BandRule { days?: number[]; months?: number[]; from: string; to: string; band: string }
export interface Calendar {
    bands: Band[];
    rules: BandRule[];
    default_band: string;
    holiday_band?: string;
    holiday_as?: number;
    holidays: { fixed?: string[]; dates?: string[]; easter?: boolean; easter_monday?: boolean };
}
export interface CalendarRow { id: number; name: string; definition: Calendar }
export interface PresetCalendar { name: string; calendar: Calendar }

export interface ReportSettings {
    timezone: string;
    site_timezones: Record<string, string>;
    retention_days: number;
    link_threshold_kb: number;
    link_ttl_hours: number;
}

export interface ArchiveEntry {
    id: number;
    schedule_id: number | null;
    template_id: number | null;
    title: string;
    period_kind: string;
    period_from: string;
    period_to: string;
    timezone: string;
    created_at: string;
    expires_at: string | null;
    delivery_status: string;
    delivery: { mode?: string; recipients?: string[]; error?: string; note?: string; sent_at?: string };
    files: { format: ReportFormat; size: number }[];
}

export interface ReportJob {
    id: number;
    schedule_id: number | null;
    template_id: number;
    status: 'queued' | 'running' | 'done' | 'failed';
    attempts: number;
    last_error: string;
    archive_id: number | null;
    created_at: string;
}

export interface ReportsMeta {
    aggregates: Aggregate[];
    preset_calendars: Record<string, PresetCalendar>;
    shipped_templates: Record<string, Definition>;
    server_timezone: string;
}

/** Saves a file the browser received as a blob. */
export function saveBlob(data: Blob, filename: string) {
    const url = window.URL.createObjectURL(data);
    const a = document.createElement('a');
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    a.remove();
    window.URL.revokeObjectURL(url);
}

/** The file name the server gave in Content-Disposition, or a fallback. */
export function dispositionName(header: string | undefined, fallback: string): string {
    const m = /filename="?([^";]+)"?/.exec(header ?? '');
    return m ? m[1] : fallback;
}

/** Splits "a@x.it, b@y.it; c@z.it" into addresses. */
export function parseEmails(s: string): string[] {
    return s.split(/[\s,;]+/).map((x) => x.trim()).filter(Boolean);
}

/** Common schedules, as cron expressions. */
export const cronPresets: { key: string; cron: string }[] = [
    { key: 'daily_6', cron: '0 6 * * *' },
    { key: 'weekly_mon_7', cron: '0 7 * * 1' },
    { key: 'monthly_1_7', cron: '0 7 1 * *' },
    { key: 'hourly', cron: '0 * * * *' },
];

/** An empty section of a type, with the defaults the server would apply. */
export function newSection(type: SectionType): Section {
    switch (type) {
        case 'table':
            return { type, title: '', tags: [], aggregates: ['avg', 'min', 'max'] };
        case 'chart':
            return { type, title: '', tags: [], chart: 'line', aggregate: 'avg', interval: 'auto' };
        case 'kpi':
            return { type, title: '', tiles: [] };
        case 'alarms':
            return { type, title: '', top: 10, list: true, limit: 50 };
        case 'energy_cost':
        case 'energy_balance':
        case 'energy_co2':
        case 'enpi':
        case 'energy_yoy':
        case 'energy_peaks':
            return { type, title: '', params: type === 'enpi' ? { enpi_id: 0 } : {} };
        case 'mes_oee':
        case 'mes_orders':
        case 'mes_spc':
        case 'mes_interconnection':
        case 'mes_energy_savings':
            return { type, title: '' };
        case 'mes_downtime':
            return { type, title: '', top: 10 };
        case 'custom_records':
            return { type, title: '', params: { entity: 'production_order', columns: [] } };
        case 'fdd_faults':
        case 'airport_kpis':
        case 'airport_chargeback':
        case 'airport_hvac_savings':
        case 'cmms_summary':
            return { type, title: '' };
        default:
            return { type: 'text', title: '', text: '' };
    }
}

export const reportsApi = {
    meta: async (): Promise<ReportsMeta> => (await api.get('/reports/meta')).data,

    templates: async (): Promise<ReportTemplate[]> => (await api.get('/reports/templates')).data ?? [],
    saveTemplate: async (t: Partial<ReportTemplate> & { name: string; definition: Definition }): Promise<ReportTemplate> =>
        t.id ? (await api.put(`/reports/templates/${t.id}`, t)).data : (await api.post('/reports/templates', t)).data,
    deleteTemplate: async (id: number) => { await api.delete(`/reports/templates/${id}`); },
    previewTemplate: async (id: number, period: PeriodSpec, format: ReportFormat) => {
        const res = await api.post(`/reports/templates/${id}/preview`, { period, format }, { responseType: 'blob' });
        return { blob: res.data as Blob, name: dispositionName(res.headers['content-disposition'], `report.${format}`) };
    },
    previewDefinition: async (definition: Definition, period: PeriodSpec, format: ReportFormat) => {
        const res = await api.post('/reports/preview', { definition, period, format }, { responseType: 'blob' });
        return { blob: res.data as Blob, name: dispositionName(res.headers['content-disposition'], `report.${format}`) };
    },
    runTemplate: async (id: number, period: PeriodSpec, recipients: Recipients, formats: ReportFormat[]): Promise<ReportJob> =>
        (await api.post(`/reports/templates/${id}/run`, { period, recipients, formats })).data,

    schedules: async (): Promise<ReportSchedule[]> => (await api.get('/reports/schedules')).data ?? [],
    saveSchedule: async (s: ScheduleInput & { id?: number }): Promise<ReportSchedule> =>
        s.id ? (await api.put(`/reports/schedules/${s.id}`, s)).data : (await api.post('/reports/schedules', s)).data,
    deleteSchedule: async (id: number) => { await api.delete(`/reports/schedules/${id}`); },
    runSchedule: async (id: number): Promise<ReportJob> => (await api.post(`/reports/schedules/${id}/run`)).data,

    jobs: async (): Promise<ReportJob[]> => (await api.get('/reports/jobs', { params: { limit: 20 } })).data ?? [],

    archive: async (): Promise<ArchiveEntry[]> => (await api.get('/reports/archive', { params: { limit: 200 } })).data ?? [],
    download: async (id: number, format: ReportFormat) => {
        const res = await api.get(`/reports/archive/${id}/files/${format}`, { responseType: 'blob' });
        return { blob: res.data as Blob, name: dispositionName(res.headers['content-disposition'], `report.${format}`) };
    },
    link: async (id: number, format: ReportFormat): Promise<{ path: string; expires_at: string }> =>
        (await api.post(`/reports/archive/${id}/link`, { format })).data,
    deleteArchive: async (id: number) => { await api.delete(`/reports/archive/${id}`); },

    calendars: async (): Promise<{ calendars: CalendarRow[]; presets: Record<string, PresetCalendar> }> =>
        (await api.get('/reports/calendars')).data,
    saveCalendar: async (c: { id?: number; name: string; definition: Calendar }): Promise<CalendarRow> =>
        c.id ? (await api.put(`/reports/calendars/${c.id}`, c)).data : (await api.post('/reports/calendars', c)).data,
    deleteCalendar: async (id: number) => { await api.delete(`/reports/calendars/${id}`); },

    recipients: async (): Promise<{ id: number; username: string; full_name: string; email: string }[]> =>
        (await api.get('/reports/recipients')).data ?? [],

    settings: async (): Promise<ReportSettings> => (await api.get('/reports/settings')).data,
    saveSettings: async (s: ReportSettings): Promise<ReportSettings> => (await api.put('/reports/settings', s)).data,
};
