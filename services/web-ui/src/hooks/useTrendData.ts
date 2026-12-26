import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import axios from 'axios';
import { historyApi, historyErrorCode, type HistoryAnswer, type HistoryTag, type Line } from '@/api/history';
import { Stage, type Window } from '@/components/trend/chart/stage';
import { heardClock, serverNow } from '@/lib/serverClock';
import { comparison, type Comparison } from '@/lib/trendCompare';
import { joined, laidOver, renewed, traceOf } from '@/lib/trendData';
import { CALENDAR, resolvePeriod, type TrendPeriod } from '@/lib/trendPeriod';
import type { Compare } from '@/lib/trendView';

export type LiveBatch = ReadonlyMap<number, { value: unknown; timestamp: number; quality: number }>;

export interface TrendQuestion {
    orgId: number | null | undefined;
    pens: { id: number; line?: Line }[];
    period: TrendPeriod;
    live: boolean;
    compare?: Compare;
    /** How many the chart can show: its width. 0: not known yet. */
    points: number;
    /** The plant's zone, until an answer says it. */
    tz?: string;
    /** How far beyond now the chart goes, for a forecast. */
    ahead?: number;
}

/** Another period, laid over the one on screen. */
export interface OtherPeriod {
    /** null: it is the very period on screen; undefined: not here yet. */
    window: { from: number; to: number } | null | undefined;
    answer: HistoryAnswer | undefined;
    /** It is the one asked for, and not still the one laid over the period before. */
    settled: boolean;
    error: unknown;
    refetch: () => void;
}

export interface TrendData {
    stage: Stage;
    /** The plant's zone; undefined until it is known. */
    tz: string | undefined;
    tags: ReadonlyMap<number, HistoryTag>;
    /** What the values on screen are the answer to. */
    answer: HistoryAnswer | undefined;
    error: unknown;
    /** There is nothing on screen yet. */
    loading: boolean;
    /** It is the answer to the period asked for, and not still to the one before. */
    settled: boolean;
    fetching: boolean;
    refetch: () => void;
    /** The instant of the other period under one of this; null without one. */
    under: ((t: number) => number) | null;
    /** null: none was asked for. */
    other: OtherPeriod | null;
    /** Tags that are not there any more, or not for this user. */
    missing: number[];
    /** To be told by the live channel (LiveFeed). */
    feed: { onBatch: (b: LiveBatch) => void; onConnected: (on: boolean) => void };
    connected: boolean;
}

const NO_TAGS: ReadonlyMap<number, HistoryTag> = new Map();

/** Tags whose straight line, or steps, were chosen by hand are asked apart: the server averages by it. */
export async function ask(pens: TrendQuestion['pens'], w: Window, points: number, signal?: AbortSignal): Promise<HistoryAnswer> {
    const by = new Map<Line | undefined, number[]>();
    for (const p of pens) by.set(p.line, [...(by.get(p.line) ?? []), p.id]);
    const asked = Date.now();
    const answers = await Promise.all([...by].map(([line, tag_ids]) =>
        historyApi.query({ tag_ids, start: Math.round(w.from), end: Math.round(w.to), mode: 'auto', points, line }, signal)));
    heardClock(answers[0].now, asked, Date.now());
    return joined(answers);
}

/** The live channel may be away this long before the page says so. */
const SILENCE = 5000;

const MINUTE = 60_000;
/** How often a live window is asked again, for the intervals to stay right: in whole minutes, because the page says it. */
export const renewal = (span: number) => Math.min(10, Math.max(1, Math.round(span / 500 / MINUTE))) * MINUTE;

/** The readings of a trend: asked for, kept up to date, and followed live. */
export function useTrendData({ orgId, pens, period, live, compare = 'off', points, tz: given, ahead = 0 }: TrendQuestion): TrendData {
    const [stage] = useState(() => new Stage());
    const [connected, setConnected] = useState(true);
    const listening = useRef(false);

    const who = pens.map(p => `${p.id}${p.line ? `:${p.line}` : ''}`).sort().join();
    const when = 'preset' in period ? period.preset : `${period.from}-${period.to}`;
    const calendar = 'preset' in period && (CALENDAR as readonly string[]).includes(period.preset);

    // Today begins at the plant's midnight, and only the server knows whose these tags are.
    const zone = useQuery({
        queryKey: ['trend-zone', orgId, who],
        queryFn: ({ signal }) => ask(pens, { from: Date.now() - 1000, to: Date.now() }, 1, signal).then(a => a.tz),
        enabled: !!orgId && pens.length > 0 && (calendar || compare !== 'off'),
        staleTime: Infinity, retry: 1,
    });

    const span = 'preset' in period ? 0 : period.to - period.from;
    const query = useQuery({
        queryKey: ['trend', orgId, who, when, live, points],
        queryFn: async ({ signal }) => ({ when, answer: await ask(pens, resolvePeriod(period, serverNow(), zone.data ?? given ?? 'UTC'), points, signal) }),
        enabled: !!orgId && pens.length > 0 && points > 0 && (!calendar || !!zone.data || !!zone.error),
        placeholderData: keepPreviousData,
        staleTime: 15_000, refetchOnWindowFocus: false, refetchOnReconnect: true,
        refetchInterval: q => (live ? renewal(q.state.data ? q.state.data.answer.end - q.state.data.answer.start : span) : false),
        retry: (n, e) => n < 2 && !historyErrorCode(e),
    });
    const { data, refetch } = query;
    const answer = pens.length ? data?.answer : undefined;
    const tz = answer?.tz ?? zone.data ?? given;

    // ── The other period ────────────────────────────────────────────────────
    const other = useQuery({
        queryKey: ['trend-other', orgId, who, when, live, points, compare, tz],
        queryFn: async ({ signal }): Promise<{ answer: HistoryAnswer; shift: Comparison } | null> => {
            const now = serverNow();
            const w = resolvePeriod(period, now, tz as string);
            const shift = comparison(compare, w, period, now, tz as string);
            if (!shift) return null;
            // A little further: live, this period goes on until it is asked again.
            const more = live ? renewal(w.to - w.from) * 1.5 : 0;
            return { answer: await ask(pens, { from: shift.from, to: Math.min(now, shift.to + more) }, points, signal), shift };
        },
        enabled: compare !== 'off' && !!orgId && pens.length > 0 && points > 0 && !!tz,
        placeholderData: (old, q) => (q?.queryKey[6] === compare ? old : undefined),
        staleTime: 15_000, refetchOnWindowFocus: false,
        refetchInterval: q => (live && q.state.data ? renewal(q.state.data.answer.end - q.state.data.answer.start) : false),
        retry: (n, e) => n < 2 && !historyErrorCode(e),
    });
    const compared = compare !== 'off' && pens.length > 0;
    const overlaid = compared ? other.data ?? null : null;

    // ── On the stage ────────────────────────────────────────────────────────
    const place = useCallback(() => {
        if (stage.held) return;
        if (!('preset' in period)) stage.look({ from: period.from, to: period.to });
        else if (!live && answer) stage.look({ from: answer.start, to: answer.end + ahead });
        else if (!calendar || tz) {
            const w = resolvePeriod(period, serverNow(), tz ?? 'UTC');
            stage.look({ from: w.from, to: w.to + ahead });
        }
    }, [stage, period, live, answer, calendar, tz, ahead]);
    useEffect(place, [place]);

    useEffect(() => {
        const old = stage.traces;
        stage.show(new Map((answer?.series ?? []).map(s => {
            const line = pens.find(p => p.id === s.id)?.line;
            return [s.id, renewed(traceOf(s, answer as HistoryAnswer, line), live ? old.get(s.id) : undefined, (answer as HistoryAnswer).now)];
        })), live, serverNow());
        // Only a new answer: pens are the ones it was asked for.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [answer, stage, live]);

    useEffect(() => {
        stage.lay(new Map((overlaid?.answer.series ?? []).map(s => [
            s.id, laidOver(traceOf(s, overlaid?.answer as HistoryAnswer, pens.find(p => p.id === s.id)?.line), overlaid?.shift.place ?? (t => t)),
        ])), overlaid?.shift.under ?? null);
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [overlaid, stage]);

    // ── Time passes ─────────────────────────────────────────────────────────
    const again = useCallback(() => { void refetch(); }, [refetch]);
    useEffect(() => {
        const w = stage.window;
        const every = live ? Math.min(5000, Math.max(500, (w.to - w.from) / 1500)) : 10_000;
        let last = Date.now();
        const id = setInterval(() => {
            if (document.hidden) return;
            const slept = Date.now() - last > every + 5000;
            last = Date.now();
            if (slept && live) again();
            stage.tick(serverNow(), live && listening.current);
            place();
            stage.changed();
        }, every);
        let hidden = 0;
        const seen = () => {
            if (document.hidden) { hidden = Date.now(); return; }
            // While it was hidden the browser gave out few of the values.
            if (live && hidden && Date.now() - hidden > 2000) again();
            last = Date.now();
        };
        document.addEventListener('visibilitychange', seen);
        return () => { clearInterval(id); document.removeEventListener('visibilitychange', seen); };
    }, [stage, live, place, again]);

    const updated = query.dataUpdatedAt;
    const updatedAt = useRef(updated);
    useEffect(() => { updatedAt.current = updated; }, [updated]);
    const silent = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
    useEffect(() => () => clearTimeout(silent.current), []);
    const onConnected = useCallback((on: boolean) => {
        clearTimeout(silent.current);
        // Opening it takes a moment, and so does opening it again: only a silence is worth a warning.
        if (on) setConnected(true); else silent.current = setTimeout(() => setConnected(false), SILENCE);
        if (listening.current === on) return;
        listening.current = on;
        if (!on) stage.lost(serverNow());
        // What came between the answer and the channel's opening.
        else if (updatedAt.current && Date.now() - updatedAt.current > 1500) again();
    }, [stage, again]);
    const onBatch = useCallback((b: LiveBatch) => { if (stage.receive(b)) stage.changed(); }, [stage]);

    const tags = useMemo(() => (answer ? new Map<number, HistoryTag>(answer.series.map(s => [s.id, s])) : NO_TAGS), [answer]);
    const missing = useMemo(() => {
        const e = query.error;
        return axios.isAxiosError(e) && historyErrorCode(e) === 'tags_not_found' ? (e.response?.data as { tag_ids?: number[] }).tag_ids ?? [] : [];
    }, [query.error]);
    return {
        stage, tz, tags, answer, error: pens.length ? query.error : null,
        loading: pens.length > 0 && !answer && !query.error, settled: data?.when === when, fetching: query.isFetching,
        refetch: again, under: overlaid?.shift.under ?? null, missing,
        other: compared ? { window: other.data && other.data.shift, answer: other.data?.answer, settled: !!other.data && !other.isPlaceholderData, error: other.error, refetch: () => void other.refetch() } : null,
        feed: { onBatch, onConnected }, connected,
    };
}
