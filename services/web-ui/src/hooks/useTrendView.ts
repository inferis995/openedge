import { useCallback, useEffect, useReducer, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { initialState, trendReducer, type TrendAction, type TrendState } from '@/lib/trendState';
import { decodeView, emptyView, encodeView, viewKey, type TrendView } from '@/lib/trendView';

/** What this tab was showing: tells its own address, reloaded, from a link somebody followed. */
const TAB_KEY = 'openedge.trend.tab';
interface Tab { org: number | null; query: string; own: boolean }

function read<T>(store: () => Storage, key: string): T | null {
    try { return JSON.parse(store().getItem(key) ?? 'null') as T | null; } catch { return null; }
}
function write(store: () => Storage, key: string, value: unknown) {
    try { store().setItem(key, JSON.stringify(value)); } catch { /* full, or forbidden: only the memory of it is lost */ }
}
const session = () => window.sessionStorage, local = () => window.localStorage;

function remembered(key: string): TrendView | null {
    const q = read<string>(local, key);
    return typeof q === 'string' ? decodeView(new URLSearchParams(q)) : null;
}

/** Which view the page begins with, and whether it is the user's own. */
export function firstView(query: URLSearchParams, org: number | null, key: string): { view: TrendView; own: boolean } {
    const tab = read<Tab>(session, TAB_KEY), q = query.toString();
    const reloaded = tab !== null && new URLSearchParams(tab.query).toString() === q;
    // The address is still that of the other organization: nothing in it is of this one.
    const stale = reloaded && tab.org !== org;
    const asked = stale ? null : decodeView(query);
    if (asked) return { view: asked, own: reloaded && tab.own };
    return { view: remembered(key) ?? emptyView(), own: true };
}

/**
 * The state of the trend page, in the address (so that a link shows the same)
 * and remembered for the user in the organization. A view opened from a link is
 * not remembered: a look at an alarm does not take the place of the user's own.
 */
export function useTrendView(org: number | null, user: number | undefined): {
    state: TrendState;
    dispatch: (a: TrendAction) => void;
    /** Back to the user's own view; undefined when this is it or there is none. */
    mine: (() => void) | undefined;
    query: string;
} {
    const [params, setParams] = useSearchParams();
    const key = viewKey(org, user);
    const [first] = useState(() => firstView(params, org, key));
    const [state, dispatch] = useReducer(trendReducer, first, f => initialState(f.view, f.own));
    const { own } = state;
    const query = encodeView(state.view);
    const written = useRef<string | null>(null);
    const address = params.toString();
    /** The address already looked at: the first one made the first view, or was of another organization. */
    const seen = useRef(address);

    useEffect(() => {
        const normal = new URLSearchParams(query).toString();
        if (written.current !== normal) {
            written.current = normal;
            setParams(new URLSearchParams(query), { replace: true });
        }
        write(session, TAB_KEY, { org, query, own } satisfies Tab);
        if (own) write(local, key, query);
    }, [query, own, org, key, setParams]);

    // Somebody followed a link while the page was open.
    useEffect(() => {
        if (address === seen.current) return;
        seen.current = address;
        if (address === written.current) return;
        const asked = decodeView(new URLSearchParams(address));
        if (asked) {
            written.current = address;
            dispatch({ type: 'open', view: asked, own: false });
        } else {
            // The menu's entry has no view in it: the user's own.
            const view = remembered(key), next = new URLSearchParams(encodeView(view ?? emptyView()));
            written.current = next.toString();
            dispatch(view ? { type: 'open', view, own: true } : { type: 'keep' });
            setParams(next, { replace: true });
        }
    }, [address, key, setParams]);

    const back = useCallback(() => {
        const view = remembered(key);
        dispatch(view ? { type: 'open', view, own: true } : { type: 'keep' });
    }, [key]);
    return { state, dispatch, mine: own || !remembered(key) ? undefined : back, query };
}
