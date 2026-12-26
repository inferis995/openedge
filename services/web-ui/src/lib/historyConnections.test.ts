import { describe, expect, it } from 'vitest';
import type { HistoryEvent } from '@/api/history';
import { connectionChanges } from './historyConnections';

const event = (timestamp: number, gateway_id: number, status: string): HistoryEvent => ({ timestamp, type: 'connection', source: `plc${gateway_id}`, gateway_id, status, message: '' });

describe('connections', () => {
    it('are the changes, each with when it ended', () => {
        const list = connectionChanges([event(10, 1, 'offline'), event(12, 2, 'online'), event(14, 1, 'online'), event(20, 1, 'online'), event(30, 1, 'offline')]);
        expect(list).toEqual([
            { time: 30, gatewayId: 1, gateway: 'plc1', online: false, until: null },
            { time: 14, gatewayId: 1, gateway: 'plc1', online: true, until: 30 },
            { time: 12, gatewayId: 2, gateway: 'plc2', online: true, until: null },
            { time: 10, gatewayId: 1, gateway: 'plc1', online: false, until: 14 },
        ]);
    });

    it('tells apart two gateways with one name, in whatever order they come', () => {
        const twin = { ...event(5, 9, 'offline'), source: 'plc1' };
        expect(connectionChanges([event(10, 1, 'offline'), twin]).map((c) => c.gatewayId)).toEqual([1, 9]);
    });
});
