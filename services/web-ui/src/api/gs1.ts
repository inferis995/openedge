import api from './client';
import type { Lot } from './mes';

// GS1 identification (docs/modules/GS1.md): GTIN of the articles, labels of
// articles and lots with a GS1 Digital Link QR code and a GS1-128 barcode,
// and the reading of a scanned GS1 code.

export interface Gs1Element {
    ai: string;
    title: string;
    value: string;
    /** YYYY-MM-DD for a date AI. */
    date?: string;
}

export interface Gs1Article {
    id: number;
    code: string;
    name: string;
    uom: string;
    gtin: string;
}

export interface Gs1Label {
    elements: Gs1Element[];
    hri: string;
    digital_link: string;
    qr_png: string;
    gs1_128_png?: string;
    gs1_128_error?: string;
    article?: Gs1Article;
    lot?: Lot;
    warnings?: string[];
}

export interface Gs1Scan {
    elements: Gs1Element[];
    hri: string;
    digital_link?: string;
    article?: Gs1Article;
    lot?: Lot;
}

export interface Gs1Settings {
    company_prefix: string;
    resolver_url: string;
    updated_by?: string;
    updated_at?: string;
}

export const gs1Api = {
    settings: async (): Promise<{ settings: Gs1Settings; default_resolver: string }> => (await api.get('/gs1/settings')).data,
    saveSettings: async (s: Gs1Settings): Promise<{ settings: Gs1Settings; default_resolver: string }> =>
        (await api.put('/gs1/settings', s)).data,
    parse: async (code: string): Promise<Gs1Scan> => (await api.post('/gs1/parse', { code })).data,
    articleLabel: async (id: number): Promise<Gs1Label> => (await api.get(`/articles/${id}/gs1`)).data,
    lotLabel: async (id: number): Promise<Gs1Label> => (await api.get(`/traceability/lots/${id}/gs1`)).data,
};
