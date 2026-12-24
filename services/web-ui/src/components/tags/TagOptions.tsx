import { useMemo } from 'react';
import type { TagWithHierarchy } from '@/types/trend';

/** The tags as the options of a select, under the gateway they come from. */
export function TagOptions({ tags, withUnit = false }: { tags: TagWithHierarchy[]; withUnit?: boolean }) {
    const byGateway = useMemo(() => {
        const groups = new Map<string, TagWithHierarchy[]>();
        for (const tag of tags) {
            const gateway = tag.gateway_name ?? '';
            const of = groups.get(gateway);
            if (of) of.push(tag);
            else groups.set(gateway, [tag]);
        }
        return [...groups.entries()].sort(([a], [b]) => a.localeCompare(b));
    }, [tags]);
    return byGateway.map(([gateway, of]) => (
        <optgroup key={gateway} label={gateway}>
            {of.map((x) => <option key={x.id} value={x.id}>{x.alias || x.code}{withUnit && x.eu_unit ? ` (${x.eu_unit})` : ''}</option>)}
        </optgroup>
    ));
}
