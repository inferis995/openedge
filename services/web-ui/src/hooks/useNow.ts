// Now, every `ms` (30 s by default): the countdowns of the NIS2 incident
// pages follow it.
import { useEffect, useState } from 'react';

export function useNow(ms = 30_000): number {
    const [now, setNow] = useState(() => Date.now());
    useEffect(() => {
        const t = window.setInterval(() => setNow(Date.now()), ms);
        return () => window.clearInterval(t);
    }, [ms]);
    return now;
}
