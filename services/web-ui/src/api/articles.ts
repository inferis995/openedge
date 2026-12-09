import api from './client';
import type { CustomQuery, CustomValues } from './customFields';

// The item master (docs/modules/CUSTOM_FIELDS.md): code, name, unit and the
// organization's own fields.

export interface Article {
    id: number;
    code: string;
    name: string;
    description: string;
    uom: string;
    /** GTIN on 14 digits, '' when none (docs/modules/GS1.md). */
    gtin: string;
    active: boolean;
    custom: CustomValues;
    created_at: string;
    updated_at: string;
}

export interface ArticleInput {
    code?: string;
    name?: string;
    description?: string;
    uom?: string;
    gtin?: string;
    active?: boolean;
    custom?: CustomValues;
}

export const articlesApi = {
    list: async (q: string, query: CustomQuery = {}): Promise<Article[]> =>
        (await api.get('/articles', { params: { q: q || undefined, ...query } })).data,
    create: async (a: ArticleInput): Promise<Article> => (await api.post('/articles', a)).data,
    update: async (id: number, a: ArticleInput): Promise<Article> => (await api.put(`/articles/${id}`, a)).data,
    remove: async (id: number): Promise<void> => { await api.delete(`/articles/${id}`); },
};
