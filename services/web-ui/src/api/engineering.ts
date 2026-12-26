import axios from 'axios';
import type { TagFields } from '@/types';
import api from './client';

// Bulk engineering (module engineering, docs/modules/ENGINEERING.md): point
// templates instantiated in bulk, BACnet EDE import, Project Haystack export
// and import, bulk rename, retag and delete. Every write is previewed by the
// same request that applies it; applying is for administrators.

export type Action = 'create' | 'update' | 'unchanged' | 'invalid' | 'delete';

export interface Problem {
    line: number;
    field?: string;
    code: string;
    value?: string;
    /** The limits the value broke. */
    min?: number;
    max?: number;
}

export interface MachinePlan {
    line: number;
    name: string;
    type?: string;
    area_id?: number;
    action: Action;
    changes?: string[];
    problems?: Problem[];
    points: number;
}

export interface PointPlan {
    line: number;
    machine?: string;
    role?: string;
    gateway_id: number;
    gateway?: string;
    address: string;
    alias: string;
    old_alias?: string;
    data_type: string;
    unit?: string;
    action: Action;
    changes?: string[];
    problems?: Problem[];
    tag_id?: number;
    alarms?: number;
}

export interface Summary {
    machines_create: number;
    machines_update: number;
    machines_unchanged: number;
    machines_invalid: number;
    create: number;
    update: number;
    unchanged: number;
    invalid: number;
    alarms: number;
    gateways: number[] | null;
}

export interface Plan {
    source: string;
    template?: string;
    machines: MachinePlan[];
    points: PointPlan[];
    problems?: Problem[];
    summary: Summary;
    applied: boolean;
    truncated?: boolean;
    result?: { run_id: number; machines: number; created: number; updated: number; alarms: number };
    missing_variables?: string[];
    skipped?: number;
}

export interface TemplateAlarm {
    type: 'bool_true' | 'bool_false' | 'high' | 'low' | 'high_high' | 'low_low';
    threshold?: number;
    severity?: 'info' | 'warning' | 'critical';
    delay_s?: number;
    deadband?: number;
    message?: string;
}

/** A point of a template: a tag to be, whose name, address and JSON path are patterns. */
export interface TemplatePoint {
    role: string;
    name: string;
    address: string;
    json_path?: string;
    data_type: string;
    unit?: string;
    decimals?: number;
    scaling?: { raw_min: number; raw_max: number; eu_min: number; eu_max: number; clamp?: boolean };
    /** Yes, unless it says no. */
    historize?: boolean;
    deadband?: number;
    historize_mode?: TagFields['historize_mode'];
    historize_min_interval_ms?: number;
    historize_max_interval_s?: number;
    trend_line?: TagFields['trend_line'];
    writable?: boolean;
    states?: Record<string, string>;
    alarms?: TemplateAlarm[];
    /** The tag's other fields, by their API name. */
    properties?: Partial<TagFields>;
    haystack?: string[];
    /** Left out of the instances that give no value to its variables. */
    optional?: boolean;
}

export interface Template {
    id?: number;
    key: string;
    name: string;
    description?: string;
    equipment: string;
    protocol?: string;
    machine_name?: string;
    line?: string;
    points: TemplatePoint[];
    haystack?: string[];
}

export interface InstantiateRequest {
    template: string;
    sheet?: string;
    sheet_base64?: string;
    range?: { from: number; to: number; name: string; vars?: Record<string, string>; gateway?: string };
    defaults?: { gateway_id?: number; area_id?: number };
    only_changes?: boolean;
}

export interface EDEOptions {
    gateway_id: number;
    machines?: boolean;
    recognize?: boolean;
    alarms?: boolean;
    name_from?: 'object-name' | 'keyname';
}

export interface Selector {
    gateway_id?: number;
    machine?: string;
    template?: string;
    role?: string;
    alias?: string;
    regex?: boolean;
}

export interface RenameRow {
    kind: 'tag' | 'machine';
    id: number;
    gateway?: string;
    address?: string;
    before: string;
    after: string;
    markers?: string[];
    action: Action;
    problems?: Problem[];
}

export interface RenamePlan {
    rows: RenameRow[];
    selected: number;
    update: number;
    unchanged: number;
    invalid: number;
    applied: boolean;
}

export interface SelTag {
    tag_id: number;
    alias: string;
    address: string;
    gateway: string;
    machine_id?: number;
    machine?: string;
}

export interface DeletePlan {
    tags: SelTag[];
    machines?: SelTag[];
    count: number;
    applied: boolean;
}

export interface Run {
    id: number;
    kind: string;
    source: string;
    template?: string;
    summary: Record<string, unknown>;
    username: string;
    created_at: string;
}

/** A file as base64, for the JSON bodies (an .xlsx is binary). */
export async function fileToBase64(file: Blob): Promise<string> {
    const bytes = new Uint8Array(await file.arrayBuffer());
    let bin = '';
    for (let i = 0; i < bytes.length; i += 0x8000) {
        bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
    }
    return btoa(bin);
}

/** Whether a plan may be applied: nothing invalid, something to write. */
export function canApply(p: Plan): boolean {
    const s = p.summary;
    const blocking = (p.problems?.length ?? 0) > 0 || s.invalid > 0 || s.machines_invalid > 0;
    return !blocking && s.machines_create + s.machines_update + s.create + s.update > 0;
}

/** The problems of a plan, flattened, for a list. */
export function allProblems(p: Plan): Problem[] {
    const out = [...(p.problems ?? [])];
    for (const m of p.machines) out.push(...(m.problems ?? []));
    for (const pt of p.points) out.push(...(pt.problems ?? []));
    return out;
}

/** What a refused template has wrong, when the server says it. */
export function refusedFor(e: unknown): Problem[] {
    return axios.isAxiosError<{ problems?: Problem[] }>(e) ? e.response?.data?.problems ?? [] : [];
}

const post = async <T>(path: string, body: unknown): Promise<T> => (await api.post(path, body)).data;

export const engineeringApi = {
    templates: async (): Promise<Template[]> => (await api.get('/engineering/templates')).data ?? [],
    draft: async (equipment: string, protocol: string): Promise<Template> =>
        (await api.get('/engineering/templates/draft', { params: { equipment, protocol } })).data,
    saveTemplate: (t: Template) => post<Template>('/engineering/templates', t),
    deleteTemplate: async (key: string) => (await api.delete(`/engineering/templates/${encodeURIComponent(key)}`)).data,
    preview: (r: InstantiateRequest) => post<Plan>('/engineering/preview', r),
    apply: (r: InstantiateRequest) => post<Plan>('/engineering/apply', r),
    edePreview: (body: Record<string, unknown>) => post<Plan>('/engineering/ede/preview', body),
    edeApply: (body: Record<string, unknown>) => post<Plan>('/engineering/ede/apply', body),
    scanPreview: (body: Record<string, unknown>) => post<Plan>('/engineering/bacnet/preview', body),
    scanApply: (body: Record<string, unknown>) => post<Plan>('/engineering/bacnet/apply', body),
    haystackPreview: (body: Record<string, unknown>) => post<Plan>('/engineering/haystack/preview', body),
    haystackApply: (body: Record<string, unknown>) => post<Plan>('/engineering/haystack/apply', body),
    haystackExport: async (format: 'zinc' | 'json', filter: string): Promise<Blob> =>
        (await api.get('/engineering/haystack/export', { params: { format, filter: filter || undefined }, responseType: 'blob' })).data,
    renamePreview: (body: Record<string, unknown>) => post<RenamePlan>('/engineering/rename/preview', body),
    renameApply: (body: Record<string, unknown>) => post<RenamePlan>('/engineering/rename/apply', body),
    deletePreview: (body: Record<string, unknown>) => post<DeletePlan>('/engineering/delete/preview', body),
    deleteApply: (body: Record<string, unknown>) => post<DeletePlan>('/engineering/delete/apply', body),
    runs: async (): Promise<Run[]> => (await api.get('/engineering/runs')).data ?? [],
};
