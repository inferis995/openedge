import { create } from 'zustand';
import { getMQTTClient } from '@/lib/mqtt-client';

interface MqttState {
    isMqttConnected: boolean;
    /** The first connection of this page is still being made: not a fault yet. */
    isMqttConnecting: boolean;
    connectMqtt: () => Promise<void>;
    disconnectMqtt: () => void;
}

export const useMqttStore = create<MqttState>((set) => ({
    isMqttConnected: false,
    isMqttConnecting: true,
    connectMqtt: async () => {
        const client = getMQTTClient();
        if (client.isConnected()) {
            set({ isMqttConnected: true, isMqttConnecting: false });
            return;
        }

        try {
            await client.connect();
            set({ isMqttConnected: true, isMqttConnecting: false });
        } catch (error) {
            console.error('Failed to connect to MQTT:', error);
            set({ isMqttConnected: false, isMqttConnecting: false });
        }
    },
    disconnectMqtt: () => {
        getMQTTClient().disconnect();
        set({ isMqttConnected: false, isMqttConnecting: false });
    },
}));
