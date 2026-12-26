import { useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { HistoryTag } from '@/api/history';
import { tagsApi } from '@/api/tags';
import { useNavigationStore } from '@/stores/useNavigationStore';
import type { TagWithHierarchy } from '@/types/trend';

/** A tag of the organization, as the lists to choose from show it. */
export interface ListedTag extends Pick<HistoryTag, 'id' | 'name' | 'path' | 'unit' | 'data_type'> {
    code: string;
    stored: boolean;
    /** What a search looks in. */
    words: string;
}

function toListed(x: TagWithHierarchy): ListedTag {
    const name = x.alias || x.code, unit = x.eu_unit ?? '';
    const path = [x.site_name, x.area_name, x.gateway_name].filter(Boolean).join(' / ');
    return { id: x.id, name, code: x.code, path, unit, data_type: x.data_type, stored: x.historize, words: `${name} ${x.code} ${path} ${unit}`.toLowerCase() };
}

/** All the tags of the organization, those of a gateway together. */
export function useTagList() {
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const { data, error, refetch } = useQuery({ queryKey: ['tags-with-hierarchy', orgId], queryFn: tagsApi.getAllWithHierarchy, staleTime: 60_000 });
    const tags = useMemo(() => data?.map(toListed).sort((a, b) => a.path.localeCompare(b.path) || a.name.localeCompare(b.name, undefined, { numeric: true })), [data]);
    return { tags, error, refetch };
}

/** Those with every word somewhere: in the name, the address, the unit or the place. */
export function findTags(tags: ListedTag[], query: string): ListedTag[] {
    const words = query.toLowerCase().split(/\s+/).filter(Boolean);
    return words.length ? tags.filter((x) => words.every((w) => x.words.includes(w))) : tags;
}
