import type { HistoryEvent } from '@/api/history';

/** A gateway that came or went. */
export interface ConnectionChange {
    time: number;
    gatewayId: number;
    gateway: string;
    online: boolean;
    /** When it changed again; null when it did not, in the period. */
    until: number | null;
}

/** The changes, most recent first: a gateway that says again what it was is not one. */
export function connectionChanges(events: HistoryEvent[]): ConnectionChange[] {
    const last = new Map<number, ConnectionChange>();
    const out: ConnectionChange[] = [];
    for (const e of [...events].sort((a, b) => a.timestamp - b.timestamp)) {
        const online = e.status === 'online', before = last.get(e.gateway_id);
        if (before?.online === online) continue;
        if (before) before.until = e.timestamp;
        const change: ConnectionChange = { time: e.timestamp, gatewayId: e.gateway_id, gateway: e.source, online, until: null };
        last.set(e.gateway_id, change);
        out.push(change);
    }
    return out.reverse();
}
