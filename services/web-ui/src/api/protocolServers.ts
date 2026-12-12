import api from './client';

// OpenEdge as a BACnet/IP device and an OPC UA server for other supervisors
// (docs/modules/PROTOCOL_SERVERS.md). Both servers, and writes on them, are
// off until an administrator of the organization turns them on.

export interface ProtocolServerSettings {
    org_id: number;
    bacnet_enabled: boolean;
    bacnet_writes: boolean;
    bacnet_port: number;
    bacnet_device_instance: number;
    bacnet_device_name: string;
    bacnet_location: string;
    opcua_enabled: boolean;
    opcua_writes: boolean;
    opcua_port: number;
    opcua_allow_none: boolean;
    opcua_allow_anonymous: boolean;
    opcua_hostnames: string[];
    updated_at?: string;
    updated_by?: string;
}

export type BACnetType = 'AI' | 'AO' | 'AV' | 'BI' | 'BO' | 'BV' | 'MSI' | 'MSO' | 'MSV';

export const BACNET_TYPES: BACnetType[] = ['AI', 'AO', 'AV', 'BI', 'BO', 'BV', 'MSI', 'MSO', 'MSV'];

/** Object types whose present value a client may command. */
export const COMMANDABLE: BACnetType[] = ['AO', 'AV', 'BO', 'BV', 'MSO', 'MSV'];

export interface ExposedPoint {
    id?: number;
    tag_id: number;
    bacnet_enabled: boolean;
    bacnet_type: BACnetType;
    bacnet_instance: number;
    bacnet_name: string;
    opcua_enabled: boolean;
    opcua_path: string;
    writable: boolean;
    units: string;
    cov_increment: number;
    description: string;
    alias?: string;
    data_type?: string;
}

export interface EndpointUser {
    id: number;
    username: string;
    can_write: boolean;
    created_at: string;
}

export interface ClientCertificate {
    thumbprint: string;
    subject: string;
    status: 'pending' | 'trusted' | 'rejected';
    first_seen: string;
    last_seen: string;
    decided_by: string;
}

export interface RequestLog {
    at: string;
    from: string;
    user?: string;
    service: string;
    object?: string;
    node?: string;
    result: string;
}

export interface ServersStatus {
    bacnet_enabled: boolean;
    opcua_enabled: boolean;
    reported: boolean;
    status: null | {
        node: string;
        role: string;
        points: number;
        updated_at: string;
        bacnet: {
            running: boolean;
            address?: string;
            device?: number;
            objects: number;
            error?: string;
            stats?: {
                requests: number;
                errors: number;
                writes: number;
                writes_refused: number;
                rate_limited: number;
                cov_subscriptions: number;
                clients: { address: string; last_seen: string; requests: number }[];
                recent: RequestLog[];
            };
        };
        opcua: {
            running: boolean;
            endpoints?: string[];
            thumbprint?: string;
            variables: number;
            error?: string;
            stats?: {
                reads: number;
                writes: number;
                writes_refused: number;
                login_failures: number;
                rate_limited: number;
                sessions: { user: string; remote: string; created: string; last_seen: string; requests: number; can_write: boolean }[];
                recent: RequestLog[];
            };
        };
    };
}

export const protocolServersApi = {
    settings: async (): Promise<ProtocolServerSettings> => (await api.get('/protocol-servers/settings')).data,
    saveSettings: async (s: ProtocolServerSettings): Promise<ProtocolServerSettings> =>
        (await api.put('/protocol-servers/settings', s)).data,
    status: async (): Promise<ServersStatus> => (await api.get('/protocol-servers/status')).data,
    points: async (): Promise<ExposedPoint[]> => (await api.get('/protocol-servers/points')).data.points,
    generate: async (req: { tag_ids?: number[]; asset_ids?: number[] }): Promise<ExposedPoint[]> =>
        (await api.post('/protocol-servers/points/generate', req)).data.points,
    savePoints: async (points: ExposedPoint[]): Promise<{ saved: number }> =>
        (await api.put('/protocol-servers/points', { points })).data,
    deletePoints: async (tagIds: number[]): Promise<{ deleted: number }> =>
        (await api.post('/protocol-servers/points/delete', { tag_ids: tagIds })).data,
    users: async (): Promise<EndpointUser[]> => (await api.get('/protocol-servers/users')).data.users,
    saveUser: async (u: { username: string; password?: string; can_write: boolean }): Promise<void> => {
        await api.post('/protocol-servers/users', u);
    },
    deleteUser: async (id: number): Promise<void> => {
        await api.delete(`/protocol-servers/users/${id}`);
    },
    certificates: async (): Promise<{ server_certificate: string; server_thumbprint: string; clients: ClientCertificate[] }> =>
        (await api.get('/protocol-servers/certificates')).data,
    decideCertificate: async (thumbprint: string, status: 'trusted' | 'rejected'): Promise<void> => {
        await api.put(`/protocol-servers/certificates/${thumbprint}`, { status });
    },
    forgetCertificate: async (thumbprint: string): Promise<void> => {
        await api.delete(`/protocol-servers/certificates/${thumbprint}`);
    },
    resetServerCertificate: async (): Promise<void> => {
        await api.delete('/protocol-servers/server-certificate');
    },
};

/** Whether a point is exposed in a way a client could command it. */
export function pointProblem(p: ExposedPoint): string | null {
    if (!p.bacnet_name.trim()) return 'name';
    if (!p.opcua_path.trim() || p.opcua_path.split('/').some((s) => !s.trim())) return 'path';
    if (p.writable && !COMMANDABLE.includes(p.bacnet_type)) return 'input_writable';
    if (p.bacnet_instance < 0 || p.bacnet_instance > 4194302) return 'instance';
    return null;
}

/** Duplicate BACnet objects, names or OPC UA paths among points. */
export function duplicates(points: ExposedPoint[]): Set<number> {
    const out = new Set<number>();
    const seen = new Map<string, number>();
    for (const p of points) {
        for (const k of [`o:${p.bacnet_type}:${p.bacnet_instance}`, `n:${p.bacnet_name}`, `p:${p.opcua_path}`]) {
            const other = seen.get(k);
            if (other !== undefined && other !== p.tag_id) {
                out.add(p.tag_id);
                out.add(other);
            } else {
                seen.set(k, p.tag_id);
            }
        }
    }
    return out;
}
