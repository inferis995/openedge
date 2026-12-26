import axios from 'axios';
import { create } from 'zustand';
import { isPlantScopeRefusal } from './usePlantScopeStore';
import { getMQTTClient } from '@/lib/mqtt-client';

interface MqttState {
    isMqttConnected: boolean;
    /** The broker's login reads the whole organization, so an account limited
     *  to some sites or areas has none: its live values come another way. */
    noMqttForAccount: boolean;
    /** The first connection of this page is still being made: not a fault yet. */
    isMqttConnecting: boolean;
    connectMqtt: () => Promise<void>;
    disconnectMqtt: () => void;
}

/** A connection that takes longer than this is a fault, also while the client keeps trying. */
const PATIENCE_MS = 15_000;

export const useMqttStore = create<MqttState>((set) => ({
    isMqttConnected: false,
    noMqttForAccount: false,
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
            set({ isMqttConnected: true, isMqttConnecting: false, noMqttForAccount: false });
        } catch (error) {
            if (axios.isAxiosError(error) && isPlantScopeRefusal(error.response?.data)) {
                set({ isMqttConnected: false, isMqttConnecting: false, noMqttForAccount: true });
                return;
            }
            console.error('Failed to connect to MQTT:', error);
            set({ isMqttConnected: false, isMqttConnecting: false, noMqttForAccount: false });
        } finally {
            clearTimeout(late);
        }
    },
    disconnectMqtt: () => {
        getMQTTClient().disconnect();
        set({ isMqttConnected: false, isMqttConnecting: false });
    },
}));
