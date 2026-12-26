import axios from 'axios';
import { create } from 'zustand';
import { isPlantScopeRefusal } from './usePlantScopeStore';
import { getMQTTClient } from '@/lib/mqtt-client';

interface MqttState {
    isMqttConnected: boolean;
    /** The broker's login reads the whole organization, so an account limited
     *  to some sites or areas has none: its live values come another way. */
    noMqttForAccount: boolean;
    connectMqtt: () => Promise<void>;
    disconnectMqtt: () => void;
}

export const useMqttStore = create<MqttState>((set) => ({
    isMqttConnected: false,
    noMqttForAccount: false,
    connectMqtt: async () => {
        const client = getMQTTClient();
        if (client.isConnected()) {
            set({ isMqttConnected: true });
            return;
        }

        try {
            await client.connect();
            set({ isMqttConnected: true, noMqttForAccount: false });
        } catch (error) {
            if (axios.isAxiosError(error) && isPlantScopeRefusal(error.response?.data)) {
                set({ isMqttConnected: false, noMqttForAccount: true });
                return;
            }
            console.error('Failed to connect to MQTT:', error);
            set({ isMqttConnected: false, noMqttForAccount: false });
        }
    },
    disconnectMqtt: () => {
        getMQTTClient().disconnect();
        set({ isMqttConnected: false });
    },
}));
