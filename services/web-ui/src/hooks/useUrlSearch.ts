import { useState } from 'react';
import { useLocation, useSearchParams } from 'react-router-dom';

/**
 * A list page's search box, seeded from `?q=` and following it.
 *
 * The command palette opens `/tags?q=…` and `/gateways?q=…`. Read once on
 * mount, a second search from the palette while already on the page changed
 * the URL and left the list filtered by the first one. Every navigation that
 * carries the parameter — even to the same URL, which is a new location —
 * puts its value in the box; typing in the box does not touch the URL.
 */
export function useUrlSearch(param = 'q'): [string, (v: string) => void] {
    const [searchParams] = useSearchParams();
    const location = useLocation();
    const fromUrl = searchParams.get(param);
    const [value, setValue] = useState(fromUrl ?? '');
    // Adjusted during render rather than in an effect.
    const [seenKey, setSeenKey] = useState(location.key);
    if (location.key !== seenKey) {
        setSeenKey(location.key);
        if (fromUrl !== null) setValue(fromUrl);
    }
    return [value, setValue];
}
