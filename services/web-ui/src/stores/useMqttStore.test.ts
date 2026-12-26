import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const client = vi.hoisted(() => ({ isConnected: vi.fn(() => false), connect: vi.fn(), disconnect: vi.fn() }));
vi.mock('@/lib/mqtt-client', () => ({ getMQTTClient: () => client }));

import { useMqttStore } from './useMqttStore';

describe('the state of the live connection', () => {
    beforeEach(() => {
        vi.useFakeTimers();
        useMqttStore.setState({ isMqttConnected: false, isMqttConnecting: true });
    });
    afterEach(() => vi.useRealTimers());

    it('is a fault when the first connection takes too long, and recovers', async () => {
        let arrive = () => {};
        client.connect.mockReturnValue(new Promise<void>((resolve) => { arrive = resolve; }));
        const connecting = useMqttStore.getState().connectMqtt();
        await vi.advanceTimersByTimeAsync(5_000);
        expect(useMqttStore.getState().isMqttConnecting).toBe(true);
        await vi.advanceTimersByTimeAsync(15_000);
        expect(useMqttStore.getState()).toMatchObject({ isMqttConnected: false, isMqttConnecting: false });
        arrive();
        await connecting;
        expect(useMqttStore.getState()).toMatchObject({ isMqttConnected: true, isMqttConnecting: false });
    });
});
