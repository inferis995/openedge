import api from './client';

export interface User {
    id: number;
    username: string;
    role: 'admin' | 'user' | 'assessor';
    full_name: string;
    org_id: number | null;
    org_name?: string | null;
    i3x_write: boolean;
    site_ids: number[];
    area_ids: number[];
    created_at: string;
    /** Two-step verification on. */
    mfa_enabled?: boolean;
    /** Locked after failed logins, until then (absent when not locked). */
    locked_until?: string | null;
    last_login_at?: string | null;
}

export interface CreateUserRequest {
    username: string;
    password: string;
    role: 'admin' | 'user' | 'assessor';
    full_name?: string;
    org_id?: number | null;
    i3x_write?: boolean;
    site_ids?: number[];
    area_ids?: number[];
}

export interface UpdateUserRequest {
    password?: string;
    role?: 'admin' | 'user' | 'assessor';
    full_name?: string;
    org_id?: number | null;
    i3x_write?: boolean;
    site_ids?: number[];
    area_ids?: number[];
}

export const usersApi = {
    list: async (): Promise<User[]> => {
        const response = await api.get<User[]>('/users');
        return response.data ?? [];
    },

    create: async (data: CreateUserRequest): Promise<User> => {
        const response = await api.post<User>('/users', data);
        return response.data;
    },

    update: async (id: number, data: UpdateUserRequest): Promise<User> => {
        const response = await api.put<User>(`/users/${id}`, data);
        return response.data;
    },

    delete: async (id: number): Promise<void> => {
        await api.delete(`/users/${id}`);
    },

    /** Lifts the lock failed logins put on the account. */
    unlock: async (id: number): Promise<void> => {
        await api.post(`/users/${id}/unlock`);
    },

    /** Turns two-step verification off for who lost the phone and the codes. */
    resetMfa: async (id: number): Promise<void> => {
        await api.delete(`/users/${id}/mfa`);
    },
};
