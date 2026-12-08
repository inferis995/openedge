import { useEffect, useState } from 'react';

/** The clock, ticking every period: running times and shift warnings
 * stay current without a render reading the time. */
export function useNow(periodMs = 30_000): number {
    const [now, setNow] = useState(() => Date.now());
    useEffect(() => {
        const id = window.setInterval(() => setNow(Date.now()), periodMs);
        return () => window.clearInterval(id);
    }, [periodMs]);
    return now;
}
