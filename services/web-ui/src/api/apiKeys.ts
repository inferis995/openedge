import api from './client';

/** What a key opens (internal/apikeys). */
export const API_KEY_SCOPES = ['occupancy', 'resources', 'special-systems', 'edge'] as const;
export type ApiKeyScope = (typeof API_KEY_SCOPES)[number];

export interface ApiKey {
    id: number;
    org_id: number;
    name: string;
    key_prefix: string;
    scopes: ApiKeyScope[];
    created_at: string;
    created_by: string;
    /** null: it does not end. */
    expires_at: string | null;
    expired: boolean;
    /** In the days when the administrators are warned. */
    expires_soon: boolean;
    last_used_at: string | null;
    edge_agent_id?: number;
    edge_agent_name?: string;
}

export interface NewApiKey {
    name: string;
    scopes: ApiKeyScope[];
    expires_at: string | null;
}

export interface CreateApiKeyResponse extends ApiKey {
    /** The key itself, shown only once. */
    key: string;
}

export const apiKeysApi = {
    list: async (orgId: number): Promise<ApiKey[]> => {
        const response = await api.get(`/organizations/${orgId}/api-keys`);
        return response.data ?? [];
    },

    create: async (orgId: number, key: NewApiKey): Promise<CreateApiKeyResponse> => {
        const response = await api.post(`/organizations/${orgId}/api-keys`, key);
        return response.data;
    },

    revoke: async (orgId: number, keyId: number): Promise<void> => {
        await api.delete(`/organizations/${orgId}/api-keys/${keyId}`);
    },
};
