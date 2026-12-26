import { useEffect, useMemo, useState } from 'react';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { alarmsApi } from '@/api/alarms';
import { tagsApi, type TagQuery } from '@/api/tags';
import { useRealtime, type LiveValue } from '@/hooks/useRealtime';
import { QUALITY_BAD } from '@/lib/quality';
import type { Tag } from '@/types';

export const PAGE_SIZE = 50;
/** Every query of the page starts with this: a tag that changes refreshes them all. */
export const TAGS_KEY = ['tags'];

/** The value once the person has stopped typing: one question to the server, not one a letter. */
function useSettled(value: string, ms = 250): string {
    const [settled, setSettled] = useState(value);
    useEffect(() => {
        const id = setTimeout(() => setSettled(value), ms);
        return () => clearTimeout(id);
    }, [value, ms]);
    return settled;
}

/** One page of the tags the filters leave, with their values as they change and what their alarms say. */
export function useTagList(filters: TagQuery, orgId: number | undefined) {
    const q = useSettled(filters.q?.trim() ?? '');
    const query: TagQuery = { ...filters, q: q || undefined };
    const [page, setPage] = useState(0);
    // Other filters start from their first page. Adjusted during render rather than in an effect.
    const key = JSON.stringify(query);
    const [seenKey, setSeenKey] = useState(key);
    if (seenKey !== key) {
        setSeenKey(key);
        setPage(0);
    }
    const list = useQuery({
        queryKey: [...TAGS_KEY, 'page', query, page],
        queryFn: () => tagsApi.getPage(query, PAGE_SIZE, page * PAGE_SIZE),
        placeholderData: keepPreviousData,
        // An alarm starts and ends by itself; the rest changes when somebody
        // else touches the tags, for example removes a forced value.
        refetchInterval: query.in_alarm ? 15_000 : 60_000,
    });
    const tags = useMemo(() => list.data?.tags ?? [], [list.data]);
    const total = list.data?.total ?? 0;
    const pages = Math.max(1, Math.ceil(total / PAGE_SIZE));
    // The last page emptied: its tags were deleted.
    if (!list.isPlaceholderData && page >= pages) setPage(pages - 1);

    // The values of the rows on screen, and of no other tag.
    const ids = useMemo(() => new Set(tags.map((t) => t.id)), [tags]);
    const shadows = useQuery({
        queryKey: [...TAGS_KEY, 'values', [...ids]], queryFn: () => tagsApi.getShadows([...ids]), enabled: ids.size > 0, placeholderData: keepPreviousData,
    });
    const { values: received, connected } = useRealtime(orgId, ids);
    const values = useMemo(() => {
        const map = new Map<number, LiveValue>();
        for (const s of shadows.data ?? []) map.set(s.tag_id, { value: s.value, timestamp: s.ts, quality: s.quality, reason: s.reason });
        for (const [id, v] of received) map.set(id, v);
        return map;
    }, [shadows.data, received]);

    const { data: active } = useQuery({
        queryKey: [...TAGS_KEY, 'alarms'], queryFn: alarmsApi.getActiveAlarms, enabled: total > 0, refetchInterval: 15_000,
    });
    const gatewayId = filters.gateway_id;
    const { data: rules } = useQuery({
        queryKey: [...TAGS_KEY, 'alarm-counts', gatewayId ?? 'all'], enabled: total > 0,
        queryFn: () => (gatewayId ? alarmsApi.getGatewayAlarmCounts(gatewayId) : alarmsApi.getAllAlarmCounts()),
    });
    const inAlarm = useMemo(() => new Set((active ?? []).map((a) => a.tag_id)), [active]);

    return {
        ...list, tags, total, query, connected, inAlarm,
        alarmRules: (id: number) => rules?.[id] ?? 0,
        value: (tag: Tag) => liveOf(tag, values.get(tag.id)),
        /** Its value was asked for and came, or there is none: until then it is a skeleton, not an unknown value. */
        valueReady: (tag: Tag) => values.has(tag.id) || !(shadows.isPending || shadows.isPlaceholderData),
        pager: { page, pages, setPage, total, pageSize: PAGE_SIZE },
    };
}

/** A tag that is off has no value to trust, whatever was the last thing heard. */
function liveOf(tag: Tag, live: LiveValue | undefined): LiveValue | undefined {
    if (!tag.enabled) return { value: null, timestamp: 0, ...live, quality: QUALITY_BAD, reason: 'disabled' };
    return live;
}
