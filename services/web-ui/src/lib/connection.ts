// Whether the server can be reached, as the pages at the machine and on the
// phone need to say it: the browser's own flag says nothing about a server
// that is down or a VPN that dropped.

/** A request that got no answer at all (network down, server unreachable, timeout). */
export function isNetworkError(error: unknown): boolean {
    if (!error || typeof error !== 'object') return false;
    const e = error as { isAxiosError?: boolean; response?: unknown; code?: string; message?: string };
    if (e.response) return false;
    if (e.code === 'ERR_NETWORK' || e.code === 'ECONNABORTED' || e.code === 'ETIMEDOUT') return true;
    return !!e.isAxiosError || e.message === 'Network Error';
}

export type ConnectionState = 'online' | 'offline' | 'unreachable';

/** The connection as one word: the browser offline wins over a failed request. */
export function connectionState(online: boolean, errors: unknown[]): ConnectionState {
    if (!online) return 'offline';
    return errors.some(isNetworkError) ? 'unreachable' : 'online';
}
