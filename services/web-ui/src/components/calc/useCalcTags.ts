import { useQuery } from '@tanstack/react-query';
import { tagsApi } from '@/api/tags';

export type CalcTag = Awaited<ReturnType<typeof tagsApi.getAllWithHierarchy>>[number];
const NONE: CalcTag[] = [];

/** The organization's tags, as the expression editor, the builder and the rules pick them. */
export function useCalcTags(enabled = true): CalcTag[] {
    return useQuery({ queryKey: ['tags', 'with-hierarchy'], queryFn: tagsApi.getAllWithHierarchy, staleTime: 60_000, enabled }).data ?? NONE;
}
