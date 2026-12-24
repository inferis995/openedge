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

/** From when to when each gateway was away. Went away before the window: since its beginning. */
export function outagesOf(events: HistoryEvent[], window: { start: number; end: number }): { gateway: number; source: string; status: string; from: number; to: number | null; message: string }[] {
    const out: ReturnType<typeof outagesOf> = [];
    const away = new Map<number, ReturnType<typeof outagesOf>[number]>();
    const seen = new Set<number>();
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

const RULES: Record<string, string> = { HIGH_HIGH: 'HH', HIGH: 'H', LOW: 'L', LOW_LOW: 'LL' };

/** The thresholds a value can cross, as lines. */
export function limitLines(rules: TagAlarmRule[], format: (v: number) => string): LimitLine[] {
    return rules.filter(r => r.enabled && r.threshold !== null && r.alarm_type.toUpperCase() in RULES).map(r => {
        const x = tone(r.severity);
        return { value: r.threshold as number, label: `${RULES[r.alarm_type.toUpperCase()]} ${format(r.threshold as number)}`, tone: x === 'neutral' ? 'info' : x };
    });
}

/** Alarms, outages and notes of the window on screen. */
export function useTrendMarks({ orgId, ids, gateways, answer, show, names }: {
    orgId: number | null | undefined;
    ids: number[];
    gateways: number[];
    answer: HistoryAnswer | undefined;
    show: Layer[];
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
        enabled: on && show.includes('alarms'),
    });
    const events = useQuery({
        queryKey: ['trend-events', orgId, window], ...base,
        queryFn: ({ signal }) => historyApi.events({ start: window?.start ?? 0, end: window?.end ?? 0 }, signal),
        enabled: on && show.includes('outages'),
    });
    const notes = useQuery({
        queryKey: ['trend-notes', orgId, who, window], ...base,
        // A little further than now: a note just written is of after the last answer.
        queryFn: ({ signal }) => historyApi.notes.list({ start: window?.start ?? 0, end: answer && answer.end >= answer.now ? answer.end + 600e3 : window?.end ?? 0, tag_ids: who }, signal),
        enabled: on && show.includes('notes'),
    });

    const some = ids.length > 0, whose = gateways.join();
    const marks = useMemo(() => {
        const out: Mark[] = [];
        const none: never[] = [];
        for (const a of show.includes('alarms') && some ? alarms.data ?? none : none) out.push(alarmMark(a, names));
        for (const o of show.includes('outages') && window ? outagesOf((events.data ?? none).filter(e => gateways.includes(e.gateway_id)), window) : none) {
            out.push({
                id: `outage-${o.gateway}-${o.from}`, kind: 'outage', from: o.from, to: o.to, open: o.to === null, tone: o.status === 'error' ? 'warning' : 'neutral',
                title: t(o.status === 'error' ? 'trendPage.outage_error' : 'trendPage.outage', { name: o.source }), text: '',
            });
        }
        for (const n of show.includes('notes') && some ? notes.data ?? none : none) out.push(noteMark(n, names, t('trendPage.note_all')));
        return out;
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [alarms.data, events.data, notes.data, show, names, t, whose, some]);

    return {
        marks,
        error: alarms.error ?? events.error ?? notes.error,
        loading: (alarms.isLoading || events.isLoading || notes.isLoading) && on,
        /** The server gives the latest 500. */
        tooMany: (alarms.data?.length ?? 0) >= 500,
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
