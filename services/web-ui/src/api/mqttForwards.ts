import api from './client';

// An organization's forward: its tag values published to a broker of
// somebody else's (a MES, an energy platform), outbound only.
export interface MqttForward {
    id: number;
    name: string;
    host: string;
    port: number;
    tls: boolean;
    username: string;
    has_password: boolean;
    client_id: string;
    topic_prefix: string;
    qos: number;
    site_ids: number[];
    area_ids: number[];
    gateway_ids: number[];
    enabled: boolean;
    created_by: string;
    connected: boolean;
    last_error?: string;
    sent: number;
    last_sent_at: string | null;
    status_at: string | null;
}

export interface MqttForwardInput {
    name: string;
    host: string;
    port: number;
    tls: boolean;
    username?: string;
    /** Empty on a change: the stored one stays. */
    password?: string;
    topic_prefix?: string;
    qos?: number;
    site_ids?: number[];
    area_ids?: number[];
    gateway_ids?: number[];
    enabled?: boolean;
}

export const mqttForwardsApi = {
    list: async (orgId: number): Promise<MqttForward[]> =>
        (await api.get(`/organizations/${orgId}/mqtt-forwards`)).data,
    create: async (orgId: number, f: MqttForwardInput): Promise<{ id: number }> =>
        (await api.post(`/organizations/${orgId}/mqtt-forwards`, f)).data,
    update: async (orgId: number, id: number, f: MqttForwardInput): Promise<void> => {
        await api.put(`/organizations/${orgId}/mqtt-forwards/${id}`, f);
    },
    remove: async (orgId: number, id: number): Promise<void> => {
        await api.delete(`/organizations/${orgId}/mqtt-forwards/${id}`);
    },
    test: async (orgId: number, f: MqttForwardInput, forwardId?: number): Promise<{ ok: boolean; error?: string }> =>
        (await api.post(`/organizations/${orgId}/mqtt-forwards/test`, { ...f, forward_id: forwardId })).data,
};

/** The topic a value of a tag arrives on, at the receiver: `path` names its levels in the reader's language. */
export function forwardTopicExample(prefix: string, path: string): string {
    const p = prefix.trim().replace(/^\/+|\/+$/g, '');
    return `${p ? p + '/' : ''}${path}`;
}
