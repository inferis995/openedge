import type { Aggregate } from '@/api/reports';
import type { TagWithHierarchy } from '@/types/trend';

export const AGGREGATES: Aggregate[] = ['avg', 'min', 'max', 'last', 'sum', 'count', 'delta', 'integral'];

/** A native select styled like the inputs around it. */
export const selectClass = 'h-9 rounded-md border bg-background px-2 text-sm';

/** Tag name as reports show it. */
export const tagLabel = (tags: TagWithHierarchy[], id: number) => {
    const t = tags.find((x) => x.id === id);
    return t ? (t.alias || t.code) : `#${id}`;
};
