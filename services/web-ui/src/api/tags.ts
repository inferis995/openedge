import api from './client';
import type { CreateTagDto, Tag, TagFields, WriteTagResult, WriteValue } from '@/types';
import { TagWithHierarchy, TagHierarchyResponse } from '@/types/trend';
import type { TagAlarmRule } from './alarms';

// Tag values travel as number | string | boolean | null; unknown keeps the
// explicit-any rule quiet without pretending we know more than we do.
export type TagValue = unknown;

/** What to list: the server searches, filters and sorts. */
export interface TagQuery {
    q?: string;
    gateway_id?: number;
    area_id?: number;
    data_type?: string;
    driver_type?: string;
    enabled?: boolean;
    forced?: boolean;
    historize?: boolean;
    alarms?: boolean;
    in_alarm?: boolean;
    sort?: 'alias' | '-alias' | 'code' | '-code';
}

/** The last value of a tag. source: live (its edge is online), historic (from the database), unknown (never read). */
export interface TagShadow {
    tag_id: number;
    value: TagValue;
    quality: number;
    reason?: string;
    ts: number;
    source: 'live' | 'historic' | 'unknown';
}

/** A thing that reads or writes the tag. */
export interface TagUse {
    kind: string;
    id?: number;
    name?: string;
}

/** What became of a request to delete many tags; what is not deleted says why. */
export interface TagDeletion {
    deleted: number[];
    in_use: { id: number; alias: string; uses: TagUse[] }[];
    /** Kept by a legal hold on their history, whatever is asked. */
    held: { id: number; alias: string; hold: string }[];
}

export interface TagChange {
    field: string;
    old: unknown;
    new: unknown;
}

export interface TagRevision {
    rev: number;
    action: 'created' | 'updated' | 'deleted';
    at: string;
    username?: string;
    source?: string;
    changes?: TagChange[];
}

/** The most tags one bulk change, or one bulk deletion, takes. */
export const MAX_BULK_TAGS = 5000;

// The server waits 20 s for the device; a change of thousands of tags takes a while too.
const SLOW = { timeout: 30_000 };
const VERY_SLOW = { timeout: 120_000 };
// Ids go in the address of the request.
const SHADOWS_AT_ONCE = 500;

export interface TagSheetProblem {
    line: number;
    field?: string;
    code: string;
    value?: string;
    /** The limits the value broke. */
    min?: number;
    max?: number;
}

export interface TagSheetRow {
    line: number;
    alias: string;
    address: string;
    data_type: string;
    action: 'create' | 'update' | 'unchanged' | 'invalid';
    changes?: string[];
    problems?: TagSheetProblem[];
}

export interface TagSheetImportResult {
    rows: TagSheetRow[];
    problems?: TagSheetProblem[];
    columns: string[];
    created: number;
    updated: number;
    unchanged: number;
    invalid: number;
    applied: boolean;
}

export const tagsApi = {
    /** One page of the list, and how many tags there are in all. */
    getPage: async (query: TagQuery, limit: number, offset: number): Promise<{ tags: Tag[]; total: number }> => {
        const response = await api.get('/tags', { params: { ...query, limit, offset } });
        const tags: Tag[] = response.data ?? [];
        return { tags, total: Number(response.headers['x-total-count'] ?? tags.length) };
    },

    get: async (id: number): Promise<Tag> => (await api.get(`/tags/${id}`)).data,

    getAll: async (gatewayId?: number | null, areaId?: number | null): Promise<Tag[]> => {
        const params: Record<string, string | number> = {};
        if (gatewayId !== undefined && gatewayId !== null) params.gateway_id = gatewayId;
        else if (areaId !== undefined && areaId !== null) params.area_id = areaId;
        const response = await api.get('/tags', { params });
        return response.data ?? [];
    },

    // Get all tags without filtering by gateway
    getAllTags: async (): Promise<Tag[]> => {
        const response = await api.get('/tags');
        return response.data ?? [];
    },

    // Get tags with full hierarchy information for tag browser
    getHierarchy: async (): Promise<TagHierarchyResponse> => {
        const response = await api.get('/tags/hierarchy');
        return response.data;
    },

    // Get all tags with hierarchy info (flat list with hierarchy fields)
    getAllWithHierarchy: async (): Promise<TagWithHierarchy[]> => {
        const response = await api.get('/tags/with-hierarchy');
        return response.data ?? [];
    },

    create: async (data: CreateTagDto): Promise<Tag> => {
        const response = await api.post('/tags', data);
        return response.data;
    },

    writeTag: async (id: number, value: WriteValue): Promise<WriteTagResult> => {
        const response = await api.post(`/tags/${id}/write`, { value }, SLOW);
        return response.data;
    },

    // BACnet: give back the command this platform holds at its priority.
    releaseTag: async (id: number): Promise<WriteTagResult> => {
        const response = await api.post(`/tags/${id}/release`, undefined, SLOW);
        return response.data;
    },

    /** Puts a value in place of the device's, for some minutes; 0 until it is removed. */
    force: async (id: number, value: WriteValue, reason: string, minutes: number): Promise<Tag> =>
        (await api.put(`/tags/${id}/force`, { value, reason, minutes })).data,

    unforce: async (id: number): Promise<Tag> => (await api.delete(`/tags/${id}/force`)).data,

    usage: async (id: number): Promise<TagUse[]> => (await api.get(`/tags/${id}/usage`)).data ?? [],

    revisions: async (id: number, limit = 100): Promise<TagRevision[]> =>
        (await api.get(`/tags/${id}/revisions`, { params: { limit } })).data ?? [],

    restore: async (id: number, rev: number): Promise<Tag> => (await api.post(`/tags/${id}/revisions/${rev}/restore`)).data,

    getTagAlarms: async (tagId: number): Promise<TagAlarmRule[]> => {
        const response = await api.get(`/tags/${tagId}/alarms`);
        return response.data ?? [];
    },

    saveTagAlarms: async (tagId: number, alarms: TagAlarmRule[]): Promise<void> => {
        const response = await api.put(`/tags/${tagId}/alarms`, alarms);
        return response.data;
    },

    /** Only the fields given change. With rev, 409 tag_changed when somebody else changed the tag meanwhile. */
    update: async (id: number, data: Partial<TagFields> & { rev?: number }): Promise<Tag> => {
        const response = await api.put(`/tags/${id}`, data);
        return response.data;
    },

    /** The same fields for many tags: all of them change, or none. */
    updateMany: async (ids: number[], set: Partial<TagFields>): Promise<{ updated: number }> =>
        (await api.put('/tags/bulk', { ids, set }, VERY_SLOW)).data,

    /** The tags of a gateway in their new order: all of them, or two could end up with the same place. */
    reorder: async (ids: number[]): Promise<void> => {
        await api.put('/tags/reorder', { tag_ids: ids }, VERY_SLOW);
    },

    /** Without force, 409 tag_in_use for a tag something else reads or writes. */
    delete: async (id: number, force = false): Promise<void> => {
        await api.delete(`/tags/${id}`, force ? { params: { force: true } } : undefined);
    },

    /** Without force the tags in use are left. */
    deleteMany: async (ids: number[], force: boolean): Promise<TagDeletion> =>
        (await api.post('/tags/bulk-delete', { ids, force }, VERY_SLOW)).data,

    getCurrentValue: async (id: number): Promise<{ value: TagValue; timestamp: number; quality: number; reason?: string }> => {
        const response = await api.get(`/tags/${id}/current`);
        // Map backend keys to frontend interface
        return {
            value: response.data.v,
            timestamp: response.data.ts,
            quality: response.data.q,
            reason: response.data.qr,
        };
    },

    // Import tags from PLC-style text format
    importTags: async (gatewayId: number, content: string, historize?: boolean): Promise<{ created: number; updated: number; errors?: string[] }> => {
        const response = await api.post('/tags/import', { gateway_id: gatewayId, content, historize });
        return response.data;
    },

    // Export tags to PLC-style text format
    exportTags: async (gatewayId: number): Promise<string> => {
        const response = await api.get('/tags/export', { params: { gateway_id: gatewayId } });
        return response.data.content;
    },

    // A CSV or Excel sheet. Without apply the server only says what would
    // happen, row by row; with apply it writes, all or nothing.
    importSheet: async (gatewayId: number, file: File, apply: boolean): Promise<TagSheetImportResult> => {
        const form = new FormData();
        form.append('gateway_id', String(gatewayId));
        form.append('apply', String(apply));
        form.append('file', file);
        const response = await api.post('/tags/import/file', form, {
            headers: { 'Content-Type': 'multipart/form-data' }, ...VERY_SLOW,
        });
        return response.data;
    },

    // Tags as a CSV or Excel file, or a template for this gateway's driver.
    downloadSheet: async (
        gatewayId: number, format: 'csv' | 'xlsx', lang: string, template = false,
    ): Promise<{ blob: Blob; filename: string }> => {
        const response = await api.get(template ? '/tags/import/template' : '/tags/export', {
            params: { gateway_id: gatewayId, format, lang },
            responseType: 'blob',
        });
        const cd = String(response.headers['content-disposition'] ?? '');
        const match = /filename="([^"]+)"/.exec(cd);
        return { blob: response.data as Blob, filename: match?.[1] ?? `tags.${format}` };
    },

    /** The last values of these tags. */
    getShadows: async (ids: readonly number[]): Promise<TagShadow[]> => {
        const out: TagShadow[] = [];
        for (let i = 0; i < ids.length; i += SHADOWS_AT_ONCE) {
            const response = await api.get('/tags/shadows', { params: { ids: ids.slice(i, i + SHADOWS_AT_ONCE).join(',') } });
            out.push(...(response.data ?? []));
        }
        return out;
    },
};
