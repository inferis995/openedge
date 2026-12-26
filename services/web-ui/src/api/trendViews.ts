import api from './client';

export interface SavedTrendView {
    id: number;
    name: string;
    /** The trend page's address query (lib/trendView). */
    query: string;
    created_by?: number;
    author?: string;
    updated_at: string;
}

/**
 * Named trend views of the organization: any member saves and opens; author or
 * administrator change. A name that is taken is refused with 409 and code
 * name_taken, unless replace is given.
 */
export const trendViewsApi = {
    list: async (signal?: AbortSignal): Promise<SavedTrendView[]> => (await api.get('/trend-views', { signal })).data ?? [],
    save: async (name: string, query: string, replace = false): Promise<{ id: number }> => (await api.post('/trend-views', { name, query, replace })).data,
    rename: async (id: number, name: string): Promise<void> => { await api.post('/trend-views', { id, name }); },
    remove: async (id: number): Promise<void> => { await api.delete(`/trend-views/${id}`); },
};
