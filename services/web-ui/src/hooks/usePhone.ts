import { useSyncExternalStore } from 'react';

const query = () => window.matchMedia('(max-width: 639px)');

function subscribe(changed: () => void) {
    const q = query();
    q.addEventListener?.('change', changed);
    return () => q.removeEventListener?.('change', changed);
}

/** The screen is as narrow as a phone (below Tailwind's sm): what opens fills its width. */
export const usePhone = () => useSyncExternalStore(subscribe, () => query().matches, () => false);
