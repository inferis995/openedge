import axios from 'axios';
import api from './client';

/**
 * The historian (docs/modules/HISTORIAN.md). Every figure is worked out by the
 * server over time, not over readings: a value that came once in eight hours
 * has counted for eight hours. The page draws, it does not calculate.
 */

/** How a value goes from one reading to the next: held, or straight. */
export type Line = 'step' | 'linear';

/** What can be calculated over an interval. */
export type HistoryFunction =
    | 'average' | 'min' | 'max' | 'range' | 'stddev' | 'first' | 'last' | 'delta'
    | 'increase' | 'integral' | 'count' | 'percent_good' | 'sample_average';

export const HISTORY_FUNCTIONS: HistoryFunction[] = [
    'average', 'min', 'max', 'range', 'stddev', 'first', 'last', 'delta',
    'increase', 'integral', 'count', 'percent_good', 'sample_average',
];

export type Quality = 0 | 1 | 2; // good, uncertain, bad (no usable value)

/** What a tag is, with every answer about it. */
export interface HistoryTag {
    id: number;
    name: string;
    code: string;
    /** Site / area / gateway. */
    path: string;
    data_type: string;
    unit: string;
    decimals: number;
    /** Names of the values that are states: {"0": "Ferma", "1": "In marcia"}. */
    value_labels?: Record<string, string>;
    historize: boolean;
    line: Line;
    /** The engineering range, only when the tag is scaled. */
    range_min?: number;
    range_max?: number;
}

export interface Reading {
    time: number; // epoch ms
    value: number | null;
    quality: Quality;
}

export interface HistorySeries extends HistoryTag {
    mode: 'raw' | 'interval';
    /** raw, or the coarsest rollup that was read: 1m, 1h, 1d. */
    source: string;
    interval?: string;
    /** Of the readings, or the beginnings of the intervals (epoch ms). */
    times: number[];
    /**
     * value for readings; value, min and max for the intervals of a chart
     * (mode auto); the functions asked for otherwise. null: no usable value.
     */
    columns: Record<string, (number | null)[]>;
    /** Of the readings; left out when all are good. */
    quality?: Quality[];
    /** Of a STRING tag: a value is an index in it. */
    texts?: string[];
    /** The last reading before the window: the value it begins with. */
    before?: Reading;
    /** The first one after it, towards which a straight line goes. */
    after?: Reading;
    /** Up to when the last value holds: the end of the window, or now. */
    known_until?: number;
    truncated?: boolean;
    next?: number;
}

/**
 * A period: an instant (ISO 8601, epoch ms are turned into one), a local time
 * of the plant (2026-12-24 18:00), or now, now-8h, today, yesterday.
 */
export interface HistoryPeriod {
    start: string | number;
    end: string | number;
    /** IANA time zone; the plant's when it is left out. */
    tz?: string;
}

export interface HistoryQuery extends HistoryPeriod {
    tag_ids: number[];
    mode?: 'auto' | 'raw' | 'interval';
    /** auto: about how many values the chart can show (its width in pixels). */
    points?: number;
    /** 15m, 1h, 1d, 1w, 1mo: with mode interval. */
    interval?: string;
    functions?: HistoryFunction[];
    limit?: number;
    line?: Line;
}

export interface HistoryAnswer {
    start: number;
    end: number;
    /** The server's clock: the live edge of a chart. */
    now: number;
    /** The time zone the intervals were cut in: the plant's. */
    tz: string;
    series: HistorySeries[];
}

export interface HistoryLimit { name: string; value: number; above: boolean }

export interface TimeInState {
    value: number | null;
    label?: string;
    seconds: number;
    percent: number;
    entries: number;
    longest_seconds: number;
}

export interface TimeBeyond extends HistoryLimit {
    seconds: number;
    percent: number;
    times: number;
    longest_seconds: number;
}

export interface HistoryAnalysis extends HistoryTag {
    source: string;
    readings: number;
    bad_readings: number;
    uncertain_readings: number;
    good_seconds: number;
    bad_seconds: number;
    known_seconds: number;
    percent_good: number | null;
    longest_silence_seconds: number;
    first?: Reading;
    last?: Reading;
    average: number | null;
    sample_average: number | null;
    stddev: number | null;
    min: number | null;
    min_at?: number;
    max: number | null;
    max_at?: number;
    range: number | null;
    delta: number | null;
    increase: number | null;
    integral: number | null;
    slope_per_hour: number | null;
    r2: number | null;
    /** p5, p25, p50…: the value it was below for that part of the time. */
    percentiles?: Record<string, number | null>;
    /** hours[i] between edges[i] and edges[i+1]. */
    histogram?: { edges: number[]; hours: number[] };
    states?: TimeInState[];
    limits?: TimeBeyond[];
    /** The average over the intervals of the report. */
    trace: (number | null)[];
}

/** How alike two tags move, and the delay at which they are most alike. */
export interface HistoryCorrelation {
    a: number;
    b: number;
    r: number | null;
    points: number;
    /** By how many seconds b follows a (negative: comes before). */
    best_lag_seconds: number;
    best_r: number | null;
}

export interface HistoryReport {
    start: number;
    end: number;
    tz: string;
    interval: string;
    times: number[];
    tags: HistoryAnalysis[];
    correlations?: HistoryCorrelation[];
}

export interface HistorySpan {
    first: number | null;
    last: number | null;
    tags: { tag_id: number; first: number | null; last: Reading | null; text?: string }[];
}

export interface HistoryEvent {
    timestamp: number;
    type: string;
    source: string;
    gateway_id: number;
    status: string;
    message: string;
}

export interface TrendNote {
    id: number;
    tag_id: number | null; // null: of the whole plant
    start: number;
    end: number | null;
    body: string;
    created_by: string;
    updated_at: string;
    /** The caller wrote it, or is an administrator. */
    editable: boolean;
}

export interface HistoryExport extends HistoryPeriod {
    tag_ids: number[]; // up to 200
    format: 'csv' | 'xlsx';
    /** Left out: the readings as they were stored. */
    interval?: string;
    functions?: HistoryFunction[];
    /** A column per tag, or a row per tag and instant. */
    layout?: 'wide' | 'long';
    /** Names of the states in place of their numbers. */
    labels?: boolean;
    separator?: 'comma' | 'semicolon' | 'tab';
    decimal?: 'point' | 'comma';
    times?: 'iso' | 'local';
    lang?: string;
}

export type StorageMode = 'change' | 'all' | 'interval';

/** How a tag is stored. */
export interface TagStorage {
    id: number;
    name: string;
    code: string;
    path: string;
    data_type: string;
    unit: string;
    historize: boolean;
    /** change: when it moves by more than the deadband; all: every reading; interval: one each min_interval_ms. */
    mode: StorageMode;
    deadband: number;
    min_interval_ms: number;
    /** null: the installation's; 0: only when it changes. */
    max_interval_s: number | null;
    trend_line: 'auto' | Line;
    line: Line;
    readings_24h: number;
    last_at: number | null;
}

export interface StorageAnswer {
    tags: TagStorage[];
    total: number;
    default_max_interval_s: number;
    retention_days: number; // 0: for ever
    readings_24h: number;
    historized: number;
}

export type StorageChange = { tag_ids: number[] }
    & Partial<Pick<TagStorage, 'historize' | 'mode' | 'deadband' | 'min_interval_ms' | 'max_interval_s' | 'trend_line'>>;

/** Why the server refused, where a page says something of its own about it. */
export type HistoryErrorCode =
    | 'bad_request' | 'tag_count' | 'tags_not_found' | 'time_zone' | 'period' | 'too_many_intervals'
    | 'too_much' | 'file_too_big' | 'not_kept' | 'busy' | 'read_failed';

export function historyErrorCode(e: unknown): HistoryErrorCode | undefined {
    if (!axios.isAxiosError(e)) return undefined;
    return (e.response?.data as { code?: HistoryErrorCode } | undefined)?.code;
}

const LONG = 60_000; // a year of a tag, without rollups
const FILE = 15 * 60_000;

const instant = (t: string | number) => (typeof t === 'number' ? new Date(t).toISOString() : t);

function body<T extends HistoryPeriod>(q: T) {
    return { ...q, start: instant(q.start), end: instant(q.end) };
}

/** A refused download has its reason in a blob: read it, as if it had come as JSON. */
async function readRefusal(e: unknown): Promise<never> {
    if (axios.isAxiosError(e) && e.response?.data instanceof Blob) {
        try {
            e.response.data = JSON.parse(await e.response.data.text());
        } catch { /* a proxy's page: the status says enough */ }
    }
    throw e;
}

const named = (header: unknown, fallback: string) =>
    (typeof header === 'string' && /filename="([^"]+)"/.exec(header)?.[1]) || fallback;

export const historyApi = {
    /** Up to 50 tags. */
    query: async (q: HistoryQuery, signal?: AbortSignal): Promise<HistoryAnswer> =>
        (await api.post<HistoryAnswer>('/history/query', body(q), { signal, timeout: LONG })).data,

    /** Statistics, distribution, states, limits, correlations: up to 50 tags. */
    analysis: async (
        q: HistoryPeriod & { tag_ids: number[]; bins?: number; line?: Line; limits?: Record<number, HistoryLimit[]> },
        signal?: AbortSignal,
    ): Promise<HistoryReport> =>
        (await api.post<HistoryReport>('/history/analysis', body(q), { signal, timeout: LONG })).data,

    /** Since when and until when there are readings. */
    range: async (tagIds: number[], signal?: AbortSignal): Promise<HistorySpan> =>
        (await api.get<HistorySpan>('/history/range', { params: { tag_ids: tagIds.join(',') }, signal, timeout: LONG })).data,

    /** Connections and disconnections of the gateways, oldest first. */
    events: async (q: HistoryPeriod & { gateway_id?: number }, signal?: AbortSignal): Promise<HistoryEvent[]> =>
        (await api.get<HistoryEvent[]>('/history/events', { params: body(q), signal, timeout: LONG })).data ?? [],

    /** The file as the server made it: whole, or an error. */
    export: async (q: HistoryExport, signal?: AbortSignal): Promise<{ blob: Blob; name: string; rows: number }> => {
        const r = await api.post<Blob>('/history/export', body(q), { signal, timeout: FILE, responseType: 'blob' }).catch(readRefusal);
        return {
            blob: r.data,
            name: named(r.headers['content-disposition'], `history.${q.format}`),
            rows: Number(r.headers['x-rows'] ?? 0),
        };
    },

    notes: {
        list: async (q: HistoryPeriod & { tag_ids?: number[] }, signal?: AbortSignal): Promise<TrendNote[]> =>
            (await api.get<TrendNote[]>('/history/notes', {
                params: { start: instant(q.start), end: instant(q.end), tz: q.tz, tag_ids: q.tag_ids?.join(',') }, signal,
            })).data ?? [],
        create: async (n: Pick<TrendNote, 'tag_id' | 'start' | 'end' | 'body'>): Promise<{ id: number }> =>
            (await api.post<{ id: number }>('/history/notes', n)).data,
        update: async (id: number, n: Pick<TrendNote, 'tag_id' | 'start' | 'end' | 'body'>): Promise<void> => {
            await api.put(`/history/notes/${id}`, n);
        },
        remove: async (id: number): Promise<void> => { await api.delete(`/history/notes/${id}`); },
    },

    storage: {
        list: async (
            q: { tag_ids?: number[]; gateway_id?: number; q?: string; limit?: number; offset?: number } = {},
            signal?: AbortSignal,
        ): Promise<StorageAnswer> =>
            (await api.get<StorageAnswer>('/history/storage', { params: { ...q, tag_ids: q.tag_ids?.join(',') }, signal, timeout: LONG })).data,
        /** All or none of the tags; administrators only. */
        update: async (c: StorageChange): Promise<{ updated: number }> =>
            (await api.put<{ updated: number }>('/history/storage', c)).data,
    },
};
