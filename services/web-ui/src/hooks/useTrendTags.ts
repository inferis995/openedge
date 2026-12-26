import { useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';
import { tagsApi } from '@/api/tags';
import type { ChartPen } from '@/components/trend/chart/scene';
import type { HistoryTag } from '@/api/history';
import type { TagWithHierarchy } from '@/types/trend';
import type { PenView } from '@/lib/trendView';

/** A tag of the organization, as the picker lists it. */
export interface TrendTag {
    id: number;
    name: string;
    code: string;
    path: string;
    unit: string;
    gatewayId: number;
    gateway: string;
    area: string;
    site: string;
    historize: boolean;
    tag: ChartPen['tag'];
    /** What a search looks in, lower case. */
    words: string;
}

function toTrendTag(x: TagWithHierarchy): TrendTag {
    const name = x.alias || x.code;
    const path = [x.site_name, x.area_name, x.gateway_name].filter(Boolean).join(' / ');
    const unit = x.eu_unit ?? '';
    return {
        id: x.id, name, code: x.code, path, unit, gatewayId: x.gateway_id, historize: x.historize,
        gateway: x.gateway_name ?? '', area: x.area_name ?? '', site: x.site_name ?? '',
        tag: {
            name, unit, data_type: x.data_type, value_labels: x.value_labels, decimals: x.eu_decimals ?? 2,
            ...(x.scaling_enabled ? { range_min: x.scaling_eu_min, range_max: x.scaling_eu_max } : {}),
        },
        words: `${name} ${x.code} ${path} ${unit}`.toLowerCase(),
    };
}

/** All the tags of the organization, whatever the site. */
export function useTrendTags(orgId: number | null | undefined) {
    const query = useQuery({
        queryKey: ['trend-tags', orgId],
        queryFn: tagsApi.getAllWithHierarchy,
        enabled: !!orgId, staleTime: 5 * 60_000,
    });
    const tags = useMemo(() => (query.data ?? []).map(toTrendTag).sort((a, b) => a.path.localeCompare(b.path) || a.name.localeCompare(b.name)), [query.data]);
    const byId = useMemo(() => new Map(tags.map(x => [x.id, x])), [tags]);
    return { tags, byId, isLoading: query.isLoading, error: query.error, refetch: query.refetch };
}

/** Every word is somewhere in the tag: its name, address, unit, or where it is. */
export function searchTags(tags: TrendTag[], query: string): TrendTag[] {
    const words = query.toLowerCase().split(/\s+/).filter(Boolean);
    if (!words.length) return tags;
    const found = tags.filter(x => words.every(w => x.words.includes(w)));
    // Those whose name begins so come first.
    return found.sort((a, b) => Number(b.name.toLowerCase().startsWith(words[0])) - Number(a.name.toLowerCase().startsWith(words[0])));
}

const UNKNOWN: ChartPen['tag'] = { name: '', unit: '', data_type: 'REAL', decimals: 2 };

/** The pens with what their tags are; two with the same name also say of which gateway. */
export function namedPens(pens: PenView[], answered: ReadonlyMap<number, HistoryTag>, listed: ReadonlyMap<number, TrendTag>): ChartPen[] {
    const found = pens.map(p => {
        const tag = answered.get(p.id) ?? listed.get(p.id)?.tag ?? UNKNOWN;
        return { p, tag, name: tag.name || `#${p.id}`, where: (answered.get(p.id)?.path ?? listed.get(p.id)?.path ?? '').split(' / ').pop() ?? '' };
    });
    return found.map(({ p, tag, name, where }) => ({
        ...p, tag, label: where && found.some(o => o.p.id !== p.id && o.name === name) ? `${name} (${where})` : name,
    }));
}
