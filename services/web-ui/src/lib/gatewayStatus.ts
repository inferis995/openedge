import type { StatusTone } from '@/lib/status';
import type { Gateway } from '@/types';

/** How a gateway is doing, in one word: of the platform's, of its driver's and of the device's troubles, the first that counts. */
export type GatewayState = 'online' | 'error' | 'offline' | 'starting' | 'simulated' | 'unknown' | 'disabled';

export const GATEWAY_STATES: GatewayState[] = ['error', 'offline', 'online', 'starting', 'simulated', 'unknown', 'disabled'];

export const GATEWAY_TONE: Record<GatewayState, StatusTone> = {
    online: 'good', error: 'critical', offline: 'critical', starting: 'info', simulated: 'info', unknown: 'neutral', disabled: 'neutral',
};

export function gatewayState(gw: Pick<Gateway, 'enabled' | 'connection_status' | 'state'>): GatewayState {
    if (!gw.enabled) return 'disabled';
    if (gw.connection_status === 'offline') return 'offline'; // no driver: what it said before no longer counts
    if (gw.connection_status !== 'online' && gw.connection_status !== 'error') return 'unknown';
    if (gw.state === 'simulated' || gw.state === 'starting') return gw.state;
    return gw.connection_status === 'error' || gw.state === 'error' ? 'error' : 'online';
}

/** The tags that say nothing to trust. */
export const notGood = (c: { bad: number; uncertain: number }) => c.bad + c.uncertain;
