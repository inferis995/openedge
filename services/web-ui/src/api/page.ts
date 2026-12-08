import api from './client';

// The lists that grow without end (orders, stops, lots, non-conformities,
// CAPA, labor entries) come a page at a time: a full page carries the
// header X-Next-Cursor, given back as ?cursor= for the next one. The body
// stays the page itself (an array).

export interface Page<T> {
    rows: T[];
    /** Where the list continues; undefined on its last page. */
    next?: string;
}

export async function getPage<T>(url: string, params: Record<string, unknown> = {}, cursor?: string): Promise<Page<T>> {
    const r = await api.get(url, { params: cursor ? { ...params, cursor } : params });
    const next = r.headers?.['x-next-cursor'];
    return { rows: (r.data as T[] | null) ?? [], next: typeof next === 'string' && next !== '' ? next : undefined };
}
