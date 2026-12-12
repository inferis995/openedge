// Shared helpers of the interlocks and sequences pages (docs/modules/SEQUENCES.md).
import { useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';

import { tagsApi } from '@/api/tags';
import type { RunStatus } from '@/api/sequences';
import type { StatusTone } from '@/lib/status';

/** id → alias of the organization's tags. */
export function useTagNames(): (id: number | null | undefined) => string {
    const { data: tags = [] } = useQuery({ queryKey: ['tags-with-hierarchy'], queryFn: tagsApi.getAllWithHierarchy, staleTime: 60_000 });
    const byId = useMemo(() => new Map(tags.map((tg) => [tg.id, tg.alias || tg.code])), [tags]);
    return (id) => (id ? byId.get(id) ?? `t${id}` : '—');
}

export const SEVERITIES = ['info', 'warning', 'critical'];

export const RUN_TONE: Record<RunStatus, StatusTone> = {
    running: 'info', held: 'warning', completed: 'good', aborted: 'neutral', failed: 'critical',
};

export const formatTime = (iso: string | null | undefined, lang: string) =>
    iso ? new Date(iso).toLocaleString(lang, { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit' }) : '—';
