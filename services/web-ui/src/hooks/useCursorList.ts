import { useMemo } from 'react';
import { useInfiniteQuery, type QueryKey } from '@tanstack/react-query';

import type { Page } from '@/api/page';

/**
 * A list the server sends a page at a time (api/page.ts): the rows of the
 * pages loaded so far, and "load more" while the server says there are
 * more. A refetch (the interval, an invalidation) reloads the pages loaded.
 */
export function useCursorList<T>(queryKey: QueryKey, fetchPage: (cursor?: string) => Promise<Page<T>>,
    opts: { refetchInterval?: number; enabled?: boolean } = {}) {
    const q = useInfiniteQuery({
        queryKey,
        queryFn: ({ pageParam }) => fetchPage(pageParam),
        initialPageParam: undefined as string | undefined,
        getNextPageParam: (last) => last.next,
        refetchInterval: opts.refetchInterval,
        enabled: opts.enabled,
    });
    const rows = useMemo(() => q.data?.pages.flatMap((p) => p.rows) ?? [], [q.data]);
    return {
        rows,
        isLoading: q.isLoading,
        error: q.error,
        refetch: q.refetch,
        hasMore: !!q.hasNextPage,
        loadingMore: q.isFetchingNextPage,
        loadMore: () => { void q.fetchNextPage(); },
    };
}

/** What DataTablePagination needs to offer the next page from the server. */
export type MoreRows = Pick<ReturnType<typeof useCursorList<unknown>>, 'hasMore' | 'loadingMore' | 'loadMore'>;
