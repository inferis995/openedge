import type { KPINote } from './dashboard';
import api from './client';

/**
 * What a KPI is of its tag's history, over its period: the average weighted
 * by time, the readings added up, the value now, how many readings, now less
 * the start, how much a counter went up (resets included), value × hours.
 */
export const AGGREGATIONS = ['increase', 'avg', 'min', 'max', 'last', 'delta', 'integral', 'sum', 'count'] as const;
export type AggregationType = (typeof AGGREGATIONS)[number];

/** The last window_minutes, or the day, the week (from Monday) or the month up to now, on the plant's clock. */
export type KPIPeriod = 'rolling' | 'day' | 'week' | 'month';

/** The rolling windows offered, in minutes. */
export const WINDOWS = [60, 240, 480, 1440, 10080, 43200];

/** What a KPI is worth now. */
export interface KPIFigure {
    /** null: not known, note says why. */
    value: number | null;
    /** The same stretch, one period before. */
    previous: number | null;
    delta_pct: number | null;
    unit: string;
    decimals: number;
    from: string;
    to: string;
    /** How much of the period is known, in percent; null for the value now. */
    coverage: number | null;
    note?: KPINote;
}

export interface CustomKPI {
    id: number;
    name: string;
    tag_id: number;
    tag_alias?: string;
    aggregation: AggregationType;
    period: KPIPeriod;
    /** Of a rolling period. */
    window_minutes: number;
    unit: string;
    multiplier: number;
    good_when: 'up' | 'down';
    target_value?: number | null;
    active: boolean;
    /** Left out of a KPI that is not active. */
    current?: KPIFigure;
}

export type CustomKPIRequest = Omit<CustomKPI, 'id' | 'tag_alias' | 'current'>;

export const customKPIsApi = {
    list: async (signal?: AbortSignal): Promise<CustomKPI[]> => (await api.get('/custom-kpis', { signal })).data ?? [],
    create: async (data: CustomKPIRequest): Promise<{ id: number }> => (await api.post('/custom-kpis', data)).data,
    update: async (id: number, data: CustomKPIRequest): Promise<void> => {
        await api.put(`/custom-kpis/${id}`, data);
    },
    delete: async (id: number): Promise<void> => {
        await api.delete(`/custom-kpis/${id}`);
    },
};
