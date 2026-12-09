import type { HtmlBinding, HtmlRequest, HtmlRequestResult } from './HtmlWidget';
import type { ConsoleAlarm, ItemResult } from '@/api/alarmWorkflow';
import type { HistoryDataPoint, HistoryQueryParams } from '@/api/history';

// What an html page gets from cwidget.history / cwidget.alarms / cwidget.ack
// (docs/modules/HTML_WIDGETS.md). The checks against the widget's bindings are in
// HtmlWidget's resolveRequest; this file turns a request into API calls and
// the answers into the shapes the page reads. Everything a page receives is
// plain data: it crosses postMessage into a sandboxed frame.

/** One sample of cwidget.history: unix seconds, the value (null = gap), its quality. */
export interface HtmlHistoryPoint {
    t: number;
    v: number | null;
    q: 'good' | 'uncertain' | 'bad';
}

/** One alarm of cwidget.alarms, the same occurrence the Alarms page shows. */
export interface HtmlAlarm {
    id: number;
    prop: string;
    message: string;
    priority: number;
    severity: string;
    /** ISA-18.2: UNACK, ACKED, RTNUN (back to normal, to acknowledge), SHLVD, DSUPR, OOSRV. */
    state: string;
    /** Still to acknowledge (UNACK or RTNUN). */
    unacked: boolean;
    value: number | null;
    raisedAt: number;
    clearedAt: number | null;
    ackedAt: number | null;
    ackedBy: string | null;
    /** The organization asks for a comment with the acknowledgement. */
    commentRequired: boolean;
}

const RELATIVE = /^-(\d+(?:\.\d+)?)\s*(s|m|h|d)$/;
const UNIT_MS: Record<string, number> = { s: 1000, m: 60_000, h: 3_600_000, d: 86_400_000 };
const STEP = /^\d+(s|m|h|d)$/;
const AGGS = new Set(['mean', 'avg', 'min', 'max', 'last']);
/** A page asks for at most this much history at once. */
export const MAX_HISTORY_DAYS = 366;

/**
 * A point in time as a page writes it: '-8h', '-30m', '-2d', 'now', unix
 * seconds (or milliseconds), an ISO string, or a Date.
 */
export function parseTimeArg(v: unknown, now: number): number | null {
    if (v === undefined || v === null || v === '' || v === 'now') return now;
    if (v instanceof Date) return Number.isNaN(v.getTime()) ? null : v.getTime();
    if (typeof v === 'number') {
        if (!Number.isFinite(v) || v <= 0) return null;
        return v < 1e11 ? v * 1000 : v;
    }
    if (typeof v === 'string') {
        const rel = v.trim().match(RELATIVE);
        if (rel) return now - Number(rel[1]) * UNIT_MS[rel[2]];
        const ms = Date.parse(v);
        return Number.isNaN(ms) ? null : ms;
    }
    return null;
}

/** cwidget.history's options as the /history query, or what is wrong with them. */
export function historyParams(tagId: number, options: unknown, now: number): HistoryQueryParams | string {
    const o = (options && typeof options === 'object' ? options : {}) as Record<string, unknown>;
    const from = parseTimeArg(o.from ?? '-1h', now);
    const to = parseTimeArg(o.to, now);
    if (from === null) return `from: ${String(o.from)} is not a time`;
    if (to === null) return `to: ${String(o.to)} is not a time`;
    if (from >= to) return 'from must come before to';
    if (to - from > MAX_HISTORY_DAYS * UNIT_MS.d) return `at most ${MAX_HISTORY_DAYS} days at once`;
    const params: HistoryQueryParams = { tag_id: tagId, start: new Date(from).toISOString(), end: new Date(to).toISOString() };
    if (o.step !== undefined && o.step !== null && o.step !== '') {
        if (typeof o.step !== 'string' || !STEP.test(o.step)) return `step: ${String(o.step)} is not like 30s, 5m, 1h, 1d`;
        params.interval = o.step;
    }
    if (o.agg !== undefined && o.agg !== null && o.agg !== '') {
        if (typeof o.agg !== 'string' || !AGGS.has(o.agg)) return `agg: ${String(o.agg)} is not one of mean, min, max, last`;
        params.agg = (o.agg === 'avg' ? 'mean' : o.agg) as HistoryQueryParams['agg'];
    }
    return params;
}

export function historyPoints(points: HistoryDataPoint[]): HtmlHistoryPoint[] {
    return points.map(p => ({
        t: Math.floor(p.timestamp / 1000),
        v: p.value ?? null,
        q: p.quality >= 2 ? 'bad' : p.quality === 1 ? 'uncertain' : 'good',
    }));
}

const seconds = (iso: string | undefined | null) => {
    if (!iso) return null;
    const ms = Date.parse(iso);
    return Number.isNaN(ms) ? null : Math.floor(ms / 1000);
};

/** The console's open alarms of these bindings, as the page reads them, highest priority first. */
export function pageAlarms(rows: ConsoleAlarm[], bindings: HtmlBinding[]): HtmlAlarm[] {
    const propOf = new Map<number, string>();
    for (const b of bindings) if (b.tagId != null && !propOf.has(b.tagId)) propOf.set(b.tagId, b.prop);
    return rows
        .filter(r => propOf.has(r.tag_id))
        .map(r => ({
            id: r.id,
            prop: propOf.get(r.tag_id) as string,
            message: r.message,
            priority: r.priority,
            severity: r.severity,
            state: r.state,
            unacked: r.core_state === 'UNACK' || r.core_state === 'RTNUN',
            value: r.value ?? null,
            raisedAt: seconds(r.raised_at) ?? 0,
            clearedAt: seconds(r.cleared_at),
            ackedAt: seconds(r.acked_at),
            ackedBy: r.acked_by ?? null,
            commentRequired: !!r.comment_required,
        }))
        .sort((a, b) => a.priority - b.priority || b.raisedAt - a.raisedAt);
}

/** What the handler needs from the platform: the APIs, the confirmation, the names. */
export interface HtmlRequestDeps {
    history: (params: HistoryQueryParams) => Promise<HistoryDataPoint[]>;
    /** The console's open alarms of one tag. */
    console: (tagId: number) => Promise<ConsoleAlarm[]>;
    alarm: (id: number) => Promise<{ tag_id: number; message: string; comment_required?: boolean; state?: string }>;
    ack: (ids: number[], comment: string) => Promise<{ acknowledged: number; results: ItemResult[] }>;
    /** The operator confirms an acknowledgement asked by a page; false cancels it. */
    confirmAck: (tagId: number, message: string) => Promise<boolean>;
    /** Called after an acknowledgement went through, so the page refreshes. */
    acked?: () => void;
    now?: () => number;
}

function apiMessage(err: unknown): string {
    const e = err as { response?: { data?: { error?: string }; status?: number } };
    return e?.response?.data?.error ?? (e?.response?.status === 403 ? 'not allowed' : String(err));
}

/** Carries out a page's request (already checked against its bindings). */
export function makeHtmlRequestHandler(deps: HtmlRequestDeps) {
    const now = deps.now ?? Date.now;
    return async (req: HtmlRequest): Promise<HtmlRequestResult> => {
        try {
            switch (req.kind) {
                case 'history': {
                    const params = historyParams(req.binding.tagId as number, req.options, now());
                    if (typeof params === 'string') return { ok: false, message: params };
                    return { ok: true, message: '', data: historyPoints(await deps.history(params)) };
                }
                case 'alarms': {
                    // One query per tag: the console's own filter, so an
                    // organization with many open alarms never truncates them.
                    const ids = [...new Set(req.bindings.map(b => b.tagId).filter((t): t is number => t != null))];
                    const rows = (await Promise.all(ids.map(id => deps.console(id)))).flat();
                    return { ok: true, message: '', data: pageAlarms(rows, req.bindings) };
                }
                case 'ack': {
                    // The alarm must be one of this page's tags: a page cannot
                    // acknowledge alarms it does not show.
                    const alarm = await deps.alarm(req.alarmId);
                    if (!req.bindings.some(b => b.tagId === alarm.tag_id)) {
                        return { ok: false, message: `alarm ${req.alarmId} is not on a tag of this page` };
                    }
                    if (alarm.comment_required && !req.comment.trim()) {
                        return { ok: false, message: 'a comment is required to acknowledge this alarm' };
                    }
                    if (!(await deps.confirmAck(alarm.tag_id, alarm.message))) {
                        return { ok: false, message: 'cancelled by the operator' };
                    }
                    const res = await deps.ack([req.alarmId], req.comment.trim());
                    const item = res.results?.find(r => (r.id ?? r.event_id) === req.alarmId) ?? res.results?.[0];
                    if (item && !item.ok) return { ok: false, message: item.error || item.code || 'not acknowledged' };
                    if (!item && !res.acknowledged) return { ok: false, message: 'not acknowledged' };
                    deps.acked?.();
                    return { ok: true, message: 'acknowledged' };
                }
            }
        } catch (err) {
            return { ok: false, message: apiMessage(err) };
        }
    };
}
