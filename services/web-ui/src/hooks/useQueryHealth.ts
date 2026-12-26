import { useEffect, useState } from 'react';
import { useQueryClient, type QueryKey } from '@tanstack/react-query';

export interface QueryHealth {
    /** The errors of the matching queries that failed last time. */
    errors: unknown[];
    /** When the newest data of the matching queries arrived (ms), 0 when none did. */
    lastUpdate: number;
}

/**
 * The health of a page's queries (all those whose key starts with
 * `prefix`): what failed and when data last arrived. The operator panel and
 * the phone pages use it to say "server unreachable, data of 10:42".
 */
export function useQueryHealth(prefix: QueryKey): QueryHealth {
    const qc = useQueryClient();
    const key = JSON.stringify(prefix);
    const [health, setHealth] = useState<QueryHealth>({ errors: [], lastUpdate: 0 });
    useEffect(() => {
        const cache = qc.getQueryCache();
        const read = () => {
            const queries = cache.findAll({ queryKey: JSON.parse(key) as QueryKey });
            const errors = queries.map((q) => q.state.error).filter(Boolean);
            const lastUpdate = queries.reduce((m, q) => Math.max(m, q.state.dataUpdatedAt), 0);
            setHealth((h) => (h.lastUpdate === lastUpdate && h.errors.length === errors.length && h.errors.every((e, i) => e === errors[i]) ? h : { errors, lastUpdate }));
        };
        read();
        // Only what this reads: a query joining the cache does it while a
        // component renders, when no state can be set.
        return cache.subscribe((e) => { if (e.type === 'updated' || e.type === 'removed') read(); });
    }, [qc, key]);
    return health;
}
