import { create } from 'zustand';
import { getMQTTClient } from '@/lib/mqtt-client';

interface MqttState {
    isMqttConnected: boolean;
    /** The first connection of this page is still being made: not a fault yet. */
    isMqttConnecting: boolean;
    connectMqtt: () => Promise<void>;
    disconnectMqtt: () => void;
}

/** A connection that takes longer than this is a fault, also while the client keeps trying. */
const PATIENCE_MS = 15_000;

export const useMqttStore = create<MqttState>((set) => ({
    isMqttConnected: false,
    isMqttConnecting: true,
    connectMqtt: async () => {
        const client = getMQTTClient();
        if (client.isConnected()) {
            set({ isMqttConnected: true, isMqttConnecting: false });
            return;
        }

        // A broker that is down, or refuses the login, never settles the promise.
        const late = setTimeout(() => set({ isMqttConnecting: false }), PATIENCE_MS);
        try {
            await client.connect();
            set({ isMqttConnected: true, isMqttConnecting: false });
        } catch (error) {
            console.error('Failed to connect to MQTT:', error);
            set({ isMqttConnected: false, isMqttConnecting: false });
        } finally {
            clearTimeout(late);
        }
    },
    disconnectMqtt: () => {
        getMQTTClient().disconnect();
        set({ isMqttConnected: false, isMqttConnecting: false });
    },
}));
