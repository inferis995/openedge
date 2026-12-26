import { useEffect, useMemo, useRef, useState } from 'react';
import { useAuthStore } from '../stores/useAuthStore';

interface RealtimeUpdate {
    tag_id: number;
    v: unknown;
    ts: number;
    q: number;
    qr?: string;
}

/** A tag's value as it is now, with how far it can be trusted and why (lib/quality). */
export interface LiveValue {
    value: unknown;
    timestamp: number;
    quality: number;
    reason?: string;
}

export interface RealtimeResult {
    values: Map<number, LiveValue>;
    connected: boolean;
}

// Reconnect backoff: quick first retry so a blip is invisible, capped so a long
// backend outage does not hammer the server.
const RECONNECT_MIN_MS = 1_000;
const RECONNECT_MAX_MS = 30_000;

/** Asks for these tags only; without a message the server sends every value. */
const subscribe = (socket: WebSocket, tagIds: ReadonlySet<number> | undefined) => {
    if (tagIds) socket.send(JSON.stringify({ tags: [...tagIds] }));
};

/**
 * tagIds are the tags the page shows: the server sends their values now, and
 * then only when they change. undefined asks for every tag of the
 * organization, an empty set for none.
 *
 * onBatch, when given, receives every batch of values as it is applied (the
 * returned map keeps only the latest value per tag; a trend needs them all).
 *
 * onEvent receives the other messages of the socket: an alarm transition is
 * {"kind": "alarm", …}.
 */
export const useRealtime = (
    orgId: number | undefined,
    tagIds?: ReadonlySet<number>,
    onBatch?: (batch: ReadonlyMap<number, LiveValue>) => void,
    onEvent?: (event: { kind: string } & Record<string, unknown>) => void,
): RealtimeResult => {
    const [values, setValues] = useState<Map<number, LiveValue>>(new Map());
    const [connected, setConnected] = useState(false);
    const ws = useRef<WebSocket | null>(null);
    const tagIdsRef = useRef<ReadonlySet<number> | undefined>(tagIds);
    const onBatchRef = useRef(onBatch);
    const onEventRef = useRef(onEvent);
    // The socket follows the session: a new token (sign-in, refresh) opens a
    // new one, signing out closes it. The token used to be read once, so a
    // socket outlived the logout and reconnected with an expired token forever.
    const token = useAuthStore((s) => s.token);

    // Keep ref in sync without causing WS reconnect
    useEffect(() => {
        tagIdsRef.current = tagIds;
        onBatchRef.current = onBatch;
        onEventRef.current = onEvent;
    }, [tagIds, onBatch, onEvent]);

    // By content: a page may build the same set again at every render.
    const wanted = useMemo(() => tagIds && [...tagIds].sort((a, b) => a - b).join(','), [tagIds]);
    const all = wanted === undefined;
    // The server has no way back from a set to every tag: that is another socket.
    useEffect(() => {
        if (all) return;
        if (ws.current?.readyState === WebSocket.OPEN) subscribe(ws.current, tagIdsRef.current);
        setValues((prev) => {
            const kept = new Map([...prev].filter(([id]) => tagIdsRef.current?.has(id)));
            return kept.size === prev.size ? prev : kept;
        });
    }, [wanted, all]);

    useEffect(() => {
        if (!orgId || !token) return;

        // A dropped socket used to be terminal: values stayed frozen on screen
        // while the operator believed they were watching a live plant. The
        // socket now reconnects with backoff, and `connected` reports the truth
        // so pages can mark the data stale.
        let disposed = false;
        let retryDelay = RECONNECT_MIN_MS;
        let retryTimer: ReturnType<typeof setTimeout> | undefined;
        // Updates are applied once per frame. Each message used to copy the
        // whole map and re-render the page with every widget on it: hundreds
        // of tags at a few hertz meant thousands of renders a second.
        let pending = new Map<number, LiveValue>();
        let flushHandle: number | undefined;
        const flush = () => {
            flushHandle = undefined;
            if (disposed) return;
            const batch = pending;
            pending = new Map();
            // Sent before the server heard of the last change of the set.
            if (tagIdsRef.current) for (const id of batch.keys()) if (!tagIdsRef.current.has(id)) batch.delete(id);
            if (batch.size === 0) return;
            onBatchRef.current?.(batch);
            setValues(prev => {
                const next = new Map(prev);
                for (const [k, v] of batch) next.set(k, v);
                return next;
            });
        };
        const schedule = () => {
            if (flushHandle !== undefined) return;
            flushHandle = document.hidden
                ? window.setTimeout(flush, 250)
                : window.requestAnimationFrame(flush);
        };

        const connect = () => {
            if (disposed) return;

            const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
            // The org is derived server-side from the JWT; organization_id only
            // tells a global admin's socket which tenant to follow.
            const wsUrl = `${protocol}//${window.location.host}/api/ws/realtime?organization_id=${orgId}`;

            // A browser cannot set an Authorization header on a WebSocket, so the
            // JWT travels as a subprotocol value — keeping it out of access logs
            // and browser history, unlike a query parameter.
            const current = useAuthStore.getState().token;
            if (!current) return;
            const socket = new WebSocket(wsUrl, ['bearer', current]);
            ws.current = socket;

            socket.onmessage = (event) => {
                try {
                    const message: { kind: string; values?: RealtimeUpdate[] } & Record<string, unknown> = JSON.parse(event.data as string);
                    if (message.kind !== 'values') {
                        onEventRef.current?.(message);
                        return;
                    }
                    for (const u of message.values ?? []) {
                        pending.set(u.tag_id, { value: u.v, timestamp: u.ts, quality: u.q, reason: u.qr });
                    }
                    if (pending.size > 0) schedule();
                } catch (error) {
                    console.error('[WS] Failed to parse message', error);
                }
            };

            socket.onopen = () => {
                console.warn('[WS] Connected');
                retryDelay = RECONNECT_MIN_MS; // healthy again: reset the backoff
                subscribe(socket, tagIdsRef.current);
                setConnected(true);
            };

            const scheduleReconnect = () => {
                setConnected(false);
                if (disposed) return;
                retryTimer = setTimeout(connect, retryDelay);
                retryDelay = Math.min(retryDelay * 2, RECONNECT_MAX_MS);
            };

            socket.onclose = () => {
                console.warn('[WS] Disconnected — will retry');
                scheduleReconnect();
            };

            socket.onerror = (error) => {
                console.error('[WS] Error', error);
                // onclose always follows onerror; closing here would double-schedule.
                socket.close();
            };
        };

        connect();

        return () => {
            disposed = true;
            if (retryTimer) clearTimeout(retryTimer);
            if (flushHandle !== undefined) { window.cancelAnimationFrame(flushHandle); window.clearTimeout(flushHandle); }
            const socket = ws.current;
            if (socket && (socket.readyState === WebSocket.OPEN || socket.readyState === WebSocket.CONNECTING)) {
                socket.close();
            }
            setConnected(false);
            // Another organization's (or session's) values must not stay on
            // screen under the next one.
            setValues(new Map());
        };
    }, [orgId, token, all]);

    return { values, connected };
};
