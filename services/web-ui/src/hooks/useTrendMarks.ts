import { useMemo } from 'react';
import { keepPreviousData, useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { alarmsApi, type AlarmEvent, type TagAlarmRule } from '@/api/alarms';
import { historyApi, type HistoryAnswer, type HistoryEvent, type TrendNote } from '@/api/history';
import type { Mark } from '@/components/trend/chart/types';
import type { LimitLine } from '@/components/trend/chart/scene';
import type { Layer } from '@/lib/trendView';

const tone = (severity: string): Mark['tone'] => {
    const s = severity.toLowerCase();
    return s === 'critical' || s === 'high' || s === 'emergency' ? 'critical' : s === 'info' || s === 'low' ? 'info' : 'warning';
};

interface Outage { gateway: number; source: string; status: string; from: number; to: number | null; message: string }

/**
 * From when to when each gateway was away. before: the last thing known of each
 * one before the window; without it, one that comes back was away since the beginning.
 */
export function outagesOf(events: HistoryEvent[], window: { start: number; end: number }, before: HistoryEvent[] = []): Outage[] {
    const out: Outage[] = [];
    const away = new Map<number, Outage>();
    const seen = new Set<number>();
    for (const e of before) {
        // The window that comes next may be here before what went before it.
        if (e.timestamp >= window.start) continue;
        seen.add(e.gateway_id);
        if (e.status === 'online') continue;
        const o = { gateway: e.gateway_id, source: e.source, status: e.status, from: e.timestamp, to: null, message: e.message };
        away.set(e.gateway_id, o);
        out.push(o);
    }
    for (const e of events) {
        const open = away.get(e.gateway_id);
        if (e.status === 'online') {
            if (open) { open.to = e.timestamp; away.delete(e.gateway_id); }
            else if (!seen.has(e.gateway_id)) {
                out.push({ gateway: e.gateway_id, source: e.source, status: 'offline', from: window.start, to: e.timestamp, message: '' });
            }
        } else if (!open) {
            const o = { gateway: e.gateway_id, source: e.source, status: e.status, from: e.timestamp, to: null, message: e.message };
            away.set(e.gateway_id, o);
            out.push(o);
        }
        seen.add(e.gateway_id);
    }
    return out;
}

/** Events are kept for months: what a gateway last did longer ago than this says nothing. */
const LOOK_BACK = 366 * 86400e3;

async function lastBefore(gateways: number[], at: number, signal: AbortSignal): Promise<HistoryEvent[]> {
    const found = await Promise.all(gateways.map(gateway_id => {
        const q = { start: at - LOOK_BACK, end: at, gateway_id, limit: 1 };
        return historyApi.events(q, signal);
    }));
    return found.flat();
}

const RULES: Record<string, string> = { HIGH_HIGH: 'HH', HIGH: 'H', LOW: 'L', LOW_LOW: 'LL' };

/** The thresholds a value can cross, as lines. */
export function limitLines(rules: TagAlarmRule[], format: (v: number) => string): LimitLine[] {
    return rules.filter(r => r.enabled && r.threshold !== null && r.alarm_type.toUpperCase() in RULES).map(r => {
        const x = tone(r.severity);
        return { value: r.threshold as number, label: `${RULES[r.alarm_type.toUpperCase()]} ${format(r.threshold as number)}`, tone: x === 'neutral' ? 'info' : x };
    });
}

const LAYER: Record<Mark['kind'], Layer> = { alarm: 'alarms', outage: 'outages', note: 'notes' };
/** Those that go on the chart; the list has them all. */
export const onChart = (marks: Mark[], show: Layer[]): Mark[] => marks.filter(m => show.includes(LAYER[m.kind]));

/** Alarms, outages and notes of the window on screen. */
export function useTrendMarks({ orgId, ids, gateways, answer, show, listed, names }: {
    orgId: number | null | undefined;
    ids: number[];
    gateways: number[];
    answer: HistoryAnswer | undefined;
    show: Layer[];
    /** They are read in a list too, where what the chart leaves out is still there. */
    listed: boolean;
    names: (tagId: number) => string;
}) {
    const { t } = useTranslation();
    const client = useQueryClient();
    const window = answer && { start: answer.start, end: answer.end };
    const on = !!orgId && !!window && ids.length > 0;
    const base = { placeholderData: keepPreviousData, staleTime: 30_000, gcTime: 120_000 } as const;
    const who = [...ids].sort((a, b) => a - b);
    const alarms = useQuery({
        queryKey: ['trend-alarms', orgId, who, window], ...base,
        queryFn: () => alarmsApi.getAlarmWindow(who, new Date(window?.start ?? 0), new Date(window?.end ?? 0)),
        enabled: on && (listed || show.includes('alarms')),
    });
    const events = useQuery({
        queryKey: ['trend-events', orgId, window], ...base,
        queryFn: ({ signal }) => historyApi.events({ start: window?.start ?? 0, end: window?.end ?? 0 }, signal),
        enabled: on && (listed || show.includes('outages')),
    });
    // One that is away since before the window has nothing in it to say so.
    const start = window?.start;
    const before = useQuery({
        queryKey: ['trend-events-before', orgId, gateways, start], ...base,
        queryFn: ({ signal }) => lastBefore(gateways, start ?? 0, signal),
        enabled: on && gateways.length > 0 && (listed || show.includes('outages')),
    });
    const notes = useQuery({
        queryKey: ['trend-notes', orgId, who, window], ...base,
        // A little further than now: a note just written is of after the last answer.
        queryFn: ({ signal }) => historyApi.notes.list({ start: window?.start ?? 0, end: answer && answer.end >= answer.now ? answer.end + 600e3 : window?.end ?? 0, tag_ids: who }, signal),
        enabled: on && (listed || show.includes('notes')),
    });

    const some = ids.length > 0, whose = gateways.join();
    const marks = useMemo(() => {
        const out: Mark[] = [];
        for (const a of some ? alarms.data ?? [] : []) out.push(alarmMark(a, names));
        for (const o of window ? outagesOf((events.data ?? []).filter(e => gateways.includes(e.gateway_id)), window, before.data) : []) {
            out.push({
                id: `outage-${o.gateway}-${o.from}`, kind: 'outage', from: o.from, to: o.to, open: o.to === null, tone: o.status === 'error' ? 'warning' : 'neutral',
                title: t(o.status === 'error' ? 'trendPage.outage_error' : 'trendPage.outage', { name: o.source }), text: '',
            });
        }
        for (const n of some ? notes.data ?? [] : []) out.push(noteMark(n, names, t('trendPage.note_all')));
        return out;
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [alarms.data, events.data, before.data, notes.data, names, t, whose, some]);

    return {
        marks,
        error: alarms.error ?? events.error ?? before.error ?? notes.error,
        loading: (alarms.isLoading || events.isLoading || before.isLoading || notes.isLoading) && on,
        /** The server gives the latest 500. */
        tooMany: (alarms.data?.length ?? 0) >= 500,
        /** Those that did not come. */
        retry: () => { for (const q of [alarms, events, before, notes]) if (q.error) void q.refetch(); },
        renewAlarms: () => void client.invalidateQueries({ queryKey: ['trend-alarms', orgId] }),
        renewNotes: () => void client.invalidateQueries({ queryKey: ['trend-notes', orgId] }),
    };
}

const alarmMark = (a: AlarmEvent, names: (id: number) => string): Mark => {
    const to = a.clear_time ? Date.parse(a.clear_time) : null;
    return {
        id: `alarm-${a.id}`, kind: 'alarm', from: Date.parse(a.trigger_time), to, open: to === null, tone: tone(a.severity),
        title: a.message || a.alarm_type, text: '', source: names(a.tag_id),
    };
};

const noteMark = (n: TrendNote, names: (id: number) => string, all: string): Mark => ({
    id: `note-${n.id}`, kind: 'note', from: n.start, to: n.end, tone: 'info', title: n.body, text: '',
    source: `${n.tag_id === null ? all : names(n.tag_id)}, ${n.created_by}`, note: n,
});

/** The alarm rules of the pens whose thresholds are shown. */
export function useLimits(orgId: number | null | undefined, ids: number[]): ReadonlyMap<number, TagAlarmRule[]> {
    const found = useQueries({
        queries: ids.map(id => ({ queryKey: ['trend-limits', orgId, id], queryFn: () => alarmsApi.getTagAlarms(id), staleTime: 60_000 })),
        combine: r => r.map(x => x.data),
    });
    return useMemo(() => new Map(ids.map((id, i) => [id, found[i] ?? []])), [ids, found]);
}
