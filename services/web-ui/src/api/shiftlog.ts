import api from './client';

// The shift logbook (module shift_log, docs/modules/SHIFT_LOG.md) and the
// sequence of events (module soe, docs/modules/SOE.md).

export type EntryKind = 'note' | 'auto' | 'handover' | 'correction' | 'ack';
export const CATEGORIES = ['manutenzione', 'allarme', 'evento', 'consegna', 'sicurezza', 'nota'] as const;
export type Category = (typeof CATEGORIES)[number];
export const LINK_TYPES = ['tag', 'alarm', 'equipment', 'work_order', 'nc'] as const;
export type LinkType = (typeof LINK_TYPES)[number];

export interface EntryLink {
    type: LinkType;
    id: number;
    label?: string;
}

export interface LogEntry {
    id: number;
    seq: number;
    kind: EntryKind;
    category: string;
    site_id?: number;
    site_name?: string;
    shift_id?: number;
    shift_name: string;
    shift_start?: string;
    text: string;
    links: EntryLink[];
    open_items: string[];
    ref_id?: number;
    source?: string;
    via: string;
    author_id?: number;
    author: string;
    occurred_at: string;
    at: string;
    prev_hash: string;
    hash: string;
    corrected_by?: number[];
    ack?: { entry_id: number; by: string; at: string; comment?: string };
}

export interface NewLogEntry {
    kind: 'note' | 'correction' | 'handover';
    category?: string;
    site_id?: number;
    text: string;
    links?: EntryLink[];
    open_items?: string[];
    ref_id?: number;
}

export interface LogFilter {
    from?: string;
    to?: string;
    site_id?: number;
    category?: string;
    kind?: string;
    q?: string;
    pending?: boolean;
    limit?: number;
}

export interface ShiftNow {
    shift: { id: number; name: string; start: string; end: string } | null;
    pending_handovers: LogEntry[];
    last_handover: LogEntry | null;
}

export interface LogSettings {
    auto_alarm_ack: boolean;
    auto_critical: boolean;
    auto_interlocks: boolean;
    auto_writes: boolean;
    auto_sequences: boolean;
    auto_schedules: boolean;
}

export interface VerifyResult {
    ok: boolean;
    checked: number;
    head_seq: number;
    head_hash: string;
    broken?: { seq: number; id: number; kind: string; expected?: string; found?: string };
    verified_at: string;
}

const clean = (f: object) => Object.fromEntries(Object.entries(f).filter(([, v]) => v !== undefined && v !== '' && v !== false && v !== 0));

export const shiftLogApi = {
    list: (f: LogFilter) => api.get<LogEntry[]>('/shift-log/entries', { params: clean(f) }).then((r) => r.data),
    get: (id: number) => api.get<{ entry: LogEntry; thread: LogEntry[] }>(`/shift-log/entries/${id}`).then((r) => r.data),
    add: (e: NewLogEntry) => api.post<LogEntry>('/shift-log/entries', e).then((r) => r.data),
    ack: (id: number, comment: string) => api.post<LogEntry>(`/shift-log/entries/${id}/ack`, { comment }).then((r) => r.data),
    current: (siteId?: number) => api.get<ShiftNow>('/shift-log/current', { params: clean({ site_id: siteId }) }).then((r) => r.data),
    exportCsv: (f: LogFilter) =>
        api.get<Blob>('/shift-log/export.csv', { params: clean(f), responseType: 'blob', timeout: 120000 }).then((r) => r.data),
    exportPdf: (f: LogFilter, lang: string) =>
        api.get<Blob>('/shift-log/export.pdf', { params: { ...clean(f), lang }, responseType: 'blob', timeout: 120000 }).then((r) => r.data),
    verify: () => api.get<VerifyResult>('/shift-log/verify').then((r) => r.data),
    settings: () => api.get<LogSettings>('/shift-log/settings').then((r) => r.data),
    saveSettings: (s: LogSettings) => api.put<LogSettings>('/shift-log/settings', s).then((r) => r.data),
};

// ---- sequence of events -------------------------------------------------------

export interface SoeEvent {
    id: number;
    kind: 'state' | 'alarm';
    tag_id: number;
    tag?: string;
    site_id?: number;
    site?: string;
    area?: string;
    gateway?: string;
    protocol?: string;
    ts: string;
    ts_source: boolean;
    received_at: string;
    value: string;
    previous?: string;
    quality: number;
    transition?: string;
    severity?: string;
    message?: string;
    first_out: boolean;
    burst: number;
    delta_us: number;
}

export interface SoeQuery {
    from: string;
    to: string;
    site_id?: number;
    tag_ids?: string;
    window_ms?: number;
    alarms?: boolean;
}

export interface SoeTag {
    id: number;
    alias: string;
    code: string;
    data_type: string;
    gateway: string;
    protocol: string;
    site: string;
    soe: boolean;
    source_time: boolean;
}

const soeParams = (q: SoeQuery) => ({ ...clean({ ...q, alarms: undefined }), window_ms: q.window_ms ?? 1000, alarms: q.alarms === false ? 'false' : 'true' });

export const soeApi = {
    events: (q: SoeQuery) =>
        api.get<{ events: SoeEvent[]; truncated: boolean; window_ms: number }>('/soe/events', { params: soeParams(q), timeout: 60000 }).then((r) => r.data),
    exportCsv: (q: SoeQuery) =>
        api.get<Blob>('/soe/export.csv', { params: soeParams(q), responseType: 'blob', timeout: 120000 }).then((r) => r.data),
    exportPdf: (q: SoeQuery, lang: string) =>
        api.get<Blob>('/soe/export.pdf', { params: { ...soeParams(q), lang }, responseType: 'blob', timeout: 120000 }).then((r) => r.data),
    tags: (flagged = false) => api.get<SoeTag[]>('/soe/tags', { params: flagged ? { flagged: 'true' } : {} }).then((r) => r.data),
    setTag: (id: number, soe: boolean) => api.put(`/soe/tags/${id}`, { soe }).then((r) => r.data),
};
