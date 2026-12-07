import api from './client';

/** Whether the server can send Web Push, and the key to subscribe with. */
export interface PushConfig {
    enabled: boolean;
    public_key: string;
    /** Why push is off (no ENCRYPTION_KEY on the server), when it is. */
    reason: string;
}

/** One of the user's devices. */
export interface PushDevice {
    id: number;
    endpoint: string;
    device_name: string;
    user_agent: string;
    created_at: string;
    last_success_at?: string;
    last_error?: string;
    last_error_at?: string;
}

export interface PushPreferences {
    enabled: boolean;
    min_severity: 'info' | 'warning' | 'critical';
    include_cleared: boolean;
    quiet_enabled: boolean;
    quiet_start: string;
    quiet_end: string;
    quiet_allow_critical: boolean;
    timezone: string;
}

export interface PushTestResult {
    subscription_id: number;
    status: number;
    ok: boolean;
    removed?: boolean;
    error?: string;
}

export const pushApi = {
    config: async (): Promise<PushConfig> => (await api.get<PushConfig>('/push/config')).data,
    devices: async (): Promise<PushDevice[]> => (await api.get<PushDevice[]>('/push/subscriptions')).data ?? [],
    subscribe: async (sub: PushSubscriptionJSON, deviceName: string): Promise<{ id: number }> =>
        (await api.post('/push/subscriptions', { endpoint: sub.endpoint, keys: sub.keys, device_name: deviceName })).data,
    remove: async (id: number): Promise<void> => {
        await api.delete(`/push/subscriptions/${id}`);
    },
    removeEndpoint: async (endpoint: string): Promise<void> => {
        await api.post('/push/unsubscribe', { endpoint });
    },
    test: async (id?: number): Promise<PushTestResult[]> =>
        (await api.post<{ results: PushTestResult[] }>('/push/test', { id: id ?? 0 })).data.results,
    preferences: async (): Promise<PushPreferences> => (await api.get<PushPreferences>('/push/preferences')).data,
    savePreferences: async (p: PushPreferences): Promise<PushPreferences> =>
        (await api.put<PushPreferences>('/push/preferences', p)).data,
};
