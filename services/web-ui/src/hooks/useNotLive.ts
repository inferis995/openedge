import { useEffect, useState } from 'react';

/**
 * Whether the socket has been down for a while: what is on screen is the past
 * then. Not at once: it needs a moment to open, and a wall screen opens one at
 * every page it goes to.
 */
export function useNotLive(connected: boolean): boolean {
    const [notLive, setNotLive] = useState(false);
    useEffect(() => {
        if (connected) return;
        const id = setTimeout(() => setNotLive(true), 5000);
        return () => { clearTimeout(id); setNotLive(false); };
    }, [connected]);
    return notLive;
}

/** A value as it stands when nothing arrives any more: good no longer. */
export const past = <T extends { quality: number }>(v: T): T => ({ ...v, quality: Math.max(v.quality, 1) });
