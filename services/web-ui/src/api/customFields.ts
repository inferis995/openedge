import api from './client';

// Custom fields (docs/modules/CUSTOM_FIELDS.md): an organization's own fields on its
// orders, operations, lots, machines, articles, maintenance assets and work
// orders, stops and quality samples.

export type CustomEntity =
    | 'production_order' | 'order_operation' | 'lot' | 'machine' | 'article'
    | 'cmms_asset' | 'work_order' | 'downtime_event' | 'quality_sample' | 'nonconformity' | 'capa'
    | 'ot_asset';

export type CustomFieldType =
    | 'text' | 'long_text' | 'number' | 'integer' | 'boolean' | 'date' | 'datetime'
    | 'choice' | 'multi_choice' | 'link' | 'url' | 'email';

export const FIELD_TYPES: CustomFieldType[] = ['text', 'long_text', 'number', 'integer', 'boolean', 'date', 'datetime',
    'choice', 'multi_choice', 'link', 'url', 'email'];

export type CustomRole = 'admin' | 'user';

export interface CustomOption {
    value: string;
    label: string;
    label_en?: string;
    color?: string;
}

export interface CustomFieldDef {
    id: number;
    entity: CustomEntity;
    key: string;
    label: string;
    label_en?: string;
    help?: string;
    help_en?: string;
    type: CustomFieldType;
    required: boolean;
    default?: unknown;
    unit?: string;
    decimals?: number | null;
    min?: number | null;
    max?: number | null;
    regex?: string;
    options?: CustomOption[];
    link_entity?: CustomEntity | '';
    visible_roles: CustomRole[];
    editable_roles: CustomRole[];
    locked_states: string[];
    section?: string;
    position: number;
    version: number;
    created_at: string;
    updated_at: string;
    deleted_at?: string | null;
    deleted_by?: string;
}

/** What the editor sends (id, version and dates are the server's). */
export type CustomFieldInput = Omit<CustomFieldDef, 'id' | 'position' | 'version' | 'created_at' | 'updated_at' | 'deleted_at' | 'deleted_by'>
    & { expect_version?: number };

export interface EntityState { key: string; name: { it: string; en: string } }

export interface CustomEntityInfo {
    key: CustomEntity;
    name: { it: string; en: string };
    description: { it: string; en: string };
    module: string;
    states: EntityState[];
    linkable: boolean;
    member_writes: boolean;
    path: string;
    enabled: boolean;
    fields: number;
}

export interface EntitiesResponse {
    entities: CustomEntityInfo[];
    types: CustomFieldType[];
    link_targets: CustomEntity[];
    limits: { fields_per_entity: number; options: number; text: number; long_text: number };
}

export interface FieldError {
    key: string;
    label?: string;
    code: 'unknown' | 'required' | 'type' | 'min' | 'max' | 'regex' | 'option' | 'link' | 'locked' | 'read_only' | 'too_long' | 'too_big';
    message: string;
    param?: string;
}

export interface CustomPreset {
    key: string;
    name: { it: string; en: string };
    description: { it: string; en: string };
    fields: CustomFieldDef[];
}

export interface LinkItem { id: number; label: string; extra?: string }

export interface FieldVersion {
    version: number;
    action: 'create' | 'update' | 'delete' | 'restore';
    snapshot: CustomFieldDef;
    changed_by: string;
    changed_at: string;
}

export interface ImportResult {
    updated: number;
    created: number;
    skipped: number;
    errors: { line: number; record?: string; error: string; fields?: FieldError[] }[];
}

export type CustomValues = Record<string, unknown>;

/** A list's custom-field query: cf.<key>=v, cf.<key>.min=, sort=cf.<key>. */
export type CustomQuery = Record<string, string>;

export const customFieldsApi = {
    entities: async (): Promise<EntitiesResponse> => (await api.get('/custom-fields/entities')).data,
    list: async (entity: CustomEntity, deleted = false): Promise<{ fields: CustomFieldDef[]; usage?: Record<string, number> }> =>
        (await api.get('/custom-fields/definitions', { params: { entity, deleted: deleted ? 1 : undefined } })).data,
    create: async (d: CustomFieldInput): Promise<CustomFieldDef> => (await api.post('/custom-fields/definitions', d)).data,
    update: async (id: number, d: CustomFieldInput): Promise<CustomFieldDef> => (await api.put(`/custom-fields/definitions/${id}`, d)).data,
    remove: async (id: number): Promise<{ deleted: number; records_with_values: number }> =>
        (await api.delete(`/custom-fields/definitions/${id}`)).data,
    restore: async (id: number): Promise<CustomFieldDef> => (await api.post(`/custom-fields/definitions/${id}/restore`)).data,
    usage: async (id: number): Promise<number> => (await api.get(`/custom-fields/definitions/${id}/usage`)).data.records,
    history: async (id: number): Promise<FieldVersion[]> => (await api.get(`/custom-fields/definitions/${id}/history`)).data,
    reorder: async (entity: CustomEntity, ids: number[]): Promise<CustomFieldDef[]> =>
        (await api.put('/custom-fields/order', { entity, ids })).data.fields,
    presets: async (): Promise<CustomPreset[]> => (await api.get('/custom-fields/presets')).data,
    applyPreset: async (key: string): Promise<{ created: CustomFieldDef[]; skipped: string[] }> =>
        (await api.post(`/custom-fields/presets/${encodeURIComponent(key)}`)).data,
    lookup: async (entity: CustomEntity, q: string, ids?: number[]): Promise<LinkItem[]> =>
        (await api.get('/custom-fields/lookup', { params: { entity, q: q || undefined, ids: ids?.length ? ids.join(',') : undefined } })).data,
    values: async (entity: CustomEntity, id: number): Promise<{ state: string; custom: CustomValues }> =>
        (await api.get(`/custom-fields/values/${entity}/${id}`)).data,
    setValues: async (entity: CustomEntity, id: number, custom: CustomValues): Promise<{ custom: CustomValues }> =>
        (await api.put(`/custom-fields/values/${entity}/${id}`, { custom })).data,
    exportCsv: async (entity: CustomEntity, lang: string, query?: CustomQuery): Promise<Blob> =>
        (await api.get(`/custom-fields/export/${entity}`, { params: { lang, ...query }, responseType: 'blob' })).data,
    importCsv: async (entity: CustomEntity, file: File): Promise<ImportResult> => {
        const form = new FormData();
        form.append('file', file);
        return (await api.post(`/custom-fields/import/${entity}`, form, { headers: { 'Content-Type': 'multipart/form-data' }, timeout: 120_000 })).data;
    },
};

/** The field errors of a refused write (400 custom_field_invalid), by key. */
export function fieldErrors(err: unknown): Record<string, FieldError> {
    const data = (err as { response?: { data?: { code?: string; fields?: FieldError[] } } })?.response?.data;
    const out: Record<string, FieldError> = {};
    if (data?.code === 'custom_field_invalid' && Array.isArray(data.fields)) {
        for (const f of data.fields) out[f.key] = f;
    }
    return out;
}
