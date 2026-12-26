import { useEffect, useMemo } from 'react';
import { useRealtime } from '@/hooks/useRealtime';
import type { TrendData } from '@/hooks/useTrendData';

/**
 * The live channel of a trend. A component of its own that shows nothing:
 * every batch renders it again, and it must not be the page.
 */
export function LiveFeed({ orgId, ids, feed }: { orgId: number; ids: number[]; feed: TrendData['feed'] }) {
    const { onBatch, onConnected } = feed;
    const set = useMemo(() => new Set(ids), [ids]);
    const { connected } = useRealtime(orgId, set, onBatch);
    useEffect(() => { onConnected(connected); }, [connected, onConnected]);
    useEffect(() => () => onConnected(false), [onConnected]);
    return null;
}
