import axios from 'axios';
import type { HistoryExport, HistoryFunction, HistoryTag } from '@/api/history';
import { HISTORY_FUNCTIONS, historyErrorCode } from '@/api/history';
import { fromWall, toWall } from '@/lib/trendPeriod';

/** What a person chooses for a file of the history, and what is asked of the server. */
export interface ExportChoice {
    /** The readings as they were stored, or values calculated over intervals. */
    content: 'readings' | 'values';
    interval: string;
    functions: HistoryFunction[];
    /** wide: a column per tag; long: a row per tag and instant. One for each content. */
    layout: { readings: 'wide' | 'long'; values: 'wide' | 'long' };
    format: 'xlsx' | 'csv';
    /** it: as Excel reads it in Italy (semicolon, decimal comma); international: comma, point, ISO times. */
    csv: 'it' | 'international';
    /** The names of the states in place of their numbers. */
    labels: boolean;
}

/** As internal/history/export.go. */
export const MAX_EXPORT_TAGS = 200;
export const MAX_ROWS = { csv: 5_000_000, xlsx: 1_000_000 };

const S = 1000, M = 60 * S, H = 60 * M, D = 24 * H;
/** The intervals offered, with about how long they are. */
export const INTERVALS: readonly (readonly [string, number])[] = [
    ['1s', S], ['10s', 10 * S], ['1m', M], ['5m', 5 * M], ['15m', 15 * M], ['30m', 30 * M],
    ['1h', H], ['8h', 8 * H], ['1d', D], ['1w', 7 * D], ['1mo', 30 * D],
];

export const intervalMs = (interval: string) => INTERVALS.find(([k]) => k === interval)?.[1] ?? H;

/** About how many intervals a period has. */
export const countIntervals = (span: number, interval: string) => Math.max(1, Math.ceil(span / intervalMs(interval)));

/** The shortest interval that gives at most `most` values over a period. */
export const niceInterval = (span: number, most: number) =>
    (INTERVALS.find(([, ms]) => span / ms <= most) ?? INTERVALS[INTERVALS.length - 1])[0];

/** The intervals that make sense for a period: more than one value, and not more than `most`; and the one chosen, whatever it is. */
export const usefulIntervals = (span: number, most: number, chosen?: string) => {
    const fit = INTERVALS.filter(([k, ms]) => k === chosen || (span / ms <= most && span / ms > 1)).map(([k]) => k);
    return fit.length ? fit : [niceInterval(span, most)];
};

export const defaultChoice = (lang: string, span: number): ExportChoice => ({
    content: 'readings',
    interval: niceInterval(span, 2000),
    functions: ['average', 'min', 'max'],
    layout: { readings: 'long', values: 'wide' },
    format: 'xlsx',
    csv: lang.startsWith('it') ? 'it' : 'international',
    labels: true,
});

const KEY = 'openedge.history.export';

/** The choice made last time on this browser. The interval belongs to a period, so it is not remembered. */
export function loadChoice(lang: string, span: number): ExportChoice {
    const d = defaultChoice(lang, span);
    try {
        const s = JSON.parse(localStorage.getItem(KEY) ?? 'null') as Partial<ExportChoice> | null;
        if (!s || typeof s !== 'object') return d;
        const one = <T>(v: unknown, known: readonly T[], otherwise: T): T => (known.includes(v as T) ? v as T : otherwise);
        const { functions: chosen } = s;
        const functions = Array.isArray(chosen) ? HISTORY_FUNCTIONS.filter((f) => chosen.includes(f)) : [];
        return {
            content: one(s.content, ['readings', 'values'], d.content),
            interval: d.interval,
            functions: functions.length ? functions : d.functions,
            layout: {
                readings: one(s.layout?.readings, ['wide', 'long'], d.layout.readings),
                values: one(s.layout?.values, ['wide', 'long'], d.layout.values),
            },
            format: one(s.format, ['xlsx', 'csv'], d.format),
            csv: one(s.csv, ['it', 'international'], d.csv),
            labels: typeof s.labels === 'boolean' ? s.labels : d.labels,
        };
    } catch {
        return d;
    }
}

export function saveChoice(c: ExportChoice) {
    try {
        localStorage.setItem(KEY, JSON.stringify({ ...c, interval: undefined }));
    } catch { /* storage blocked: it is asked again next time */ }
}

export function buildExport(
    c: ExportChoice, tagIds: number[], period: { start: number | string; end: number | string }, tz: string, lang: string,
): HistoryExport {
    const it = lang.startsWith('it');
    // The Italian form is the server's lang=it, headings and byte order mark
    // included: it is what Excel opens in Italy with a double click.
    const language = c.format === 'csv' && c.csv === 'it' ? 'it' : it ? 'it' : 'en';
    return {
        tag_ids: tagIds, start: period.start, end: period.end, tz, format: c.format, lang: language, labels: c.labels,
        layout: c.layout[c.content],
        ...(c.content === 'values' ? { interval: c.interval, functions: HISTORY_FUNCTIONS.filter((f) => c.functions.includes(f)) } : {}),
        ...(c.format === 'csv' && c.csv === 'international' ? { separator: 'comma', decimal: 'point', times: 'iso' } : {}),
    };
}

/** From and to in epoch ms, of the ways to say them the application uses; undefined for any other. */
export function periodBounds(
    p: { start: number | string; end: number | string }, now: number, tz: string,
): { from: number; to: number } | undefined {
    const at = (t: number | string): number | undefined => {
        if (typeof t === 'number') return t;
        const s = t.trim();
        const back = /^now(?:-(\d+)(s|m|h|d|w))?$/.exec(s);
        if (back) return now - (back[1] ? Number(back[1]) * { s: S, m: M, h: H, d: D, w: 7 * D }[back[2] as 's' | 'm' | 'h' | 'd' | 'w'] : 0);
        if (s === 'today' || s === 'yesterday') {
            const w = toWall(now, tz);
            return fromWall({ ...w, day: w.day - (s === 'today' ? 0 : 1), hour: 0, minute: 0, second: 0 }, tz);
        }
        const ms = /T.*(Z|[+-]\d\d:\d\d)$/.test(s) ? Date.parse(s) : NaN;
        return Number.isNaN(ms) ? undefined : ms;
    };
    const from = at(p.start), to = at(p.end);
    return from === undefined || to === undefined || to <= from ? undefined : { from, to };
}

/** How many rows a file would have; `readings` is how many there are of each tag, where it is known. */
export function estimateRows(c: ExportChoice, tags: number, span: number, readings?: number[]): number | undefined {
    if (c.content === 'values') {
        const n = countIntervals(span, c.interval);
        return c.layout.values === 'long' ? n * tags : n;
    }
    if (!readings) return undefined;
    return readings.reduce((a, b) => a + b, 0);
}

/** Whether the workbook has charts in it, as internal/history/workbook.go decides. */
export const hasCharts = (c: ExportChoice, rows: number | undefined) =>
    c.format === 'xlsx' && c.content === 'values' && c.layout.values === 'wide' && rows !== undefined && rows >= 2 && rows <= 20_000;

export type ExportProblem =
    | { kind: 'too_big'; rows: number; max: number }
    /** Before `since` only values over `interval` or longer are kept. */
    | { kind: 'not_kept'; since: number; interval: string }
    | { kind: 'busy' }
    | { kind: 'tags_not_found'; ids: number[] }
    | { kind: 'forbidden' }
    | { kind: 'too_many_intervals' }
    | { kind: 'other'; error: unknown };

export function exportProblem(e: unknown): ExportProblem {
    if (axios.isAxiosError(e) && e.response) {
        const d = e.response.data as { rows?: number; max?: number; tag_ids?: number[]; since?: number; interval?: string } | undefined;
        switch (historyErrorCode(e)) {
            case 'file_too_big': return { kind: 'too_big', rows: d?.rows ?? 0, max: d?.max ?? 0 };
            case 'not_kept': return { kind: 'not_kept', since: d?.since ?? 0, interval: d?.interval ?? '1d' };
            case 'busy': return { kind: 'busy' };
            case 'tags_not_found': return { kind: 'tags_not_found', ids: d?.tag_ids ?? [] };
            case 'too_many_intervals': return { kind: 'too_many_intervals' };
        }
        if (e.response.status === 403) return { kind: 'forbidden' };
    }
    return { kind: 'other', error: e };
}

/**
 * What would fit, for a file that was too big: the same period as values at
 * an interval, the last part of the period as it was asked, or the CSV file,
 * which takes more rows than Excel.
 */
export function waysToFit(
    c: ExportChoice, problem: { rows: number; max: number }, bounds: { from: number; to: number }, tags: number,
): { interval: string; period?: { from: number; to: number }; csv: boolean } {
    const span = bounds.to - bounds.from;
    const perTag = (c.layout.values === 'long' ? tags : 1) || 1;
    // Fewer than fit: a file of a million rows opens, but nobody reads it.
    const interval = niceInterval(span, Math.min(problem.max, 100_000) / perTag);
    const part = span * (problem.max / Math.max(problem.rows, 1)) * 0.9;
    const step = [D, H, M].find((s) => part >= s);
    return {
        interval,
        ...(step && problem.rows > 0 && { period: { from: bounds.to - Math.floor(part / step) * step, to: bounds.to } }),
        csv: c.format === 'xlsx' && problem.rows > 0 && problem.rows <= MAX_ROWS.csv,
    };
}

/** What a function gives for a tag: a text has no average. */
export const functionsFor = (tag: Pick<HistoryTag, 'data_type'>): HistoryFunction[] =>
    (tag.data_type === 'STRING' ? ['first', 'last', 'count', 'percent_good'] : HISTORY_FUNCTIONS);
