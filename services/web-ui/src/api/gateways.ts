import type { ConnectionTest } from '@/lib/connectionTest';
import api from './client';
import type { Gateway, CreateGatewayDto, OpcUaNode, TagCounts } from '@/types';
import type { QualityReason } from '@/lib/quality';

export interface OpcUaClientCertificate {
    application_uri: string;
    thumbprint: string;
    certificate_pem: string;
    /** The server certificate the gateway trusts: pinned, or the first one seen. */
    server_thumbprint?: string;
    server_pinned?: boolean;
    server_trusted_at?: string;
}

/** What a driver says of itself every ten seconds (internal/fielddriver/status.go). */
export interface DriverStatus {
    driver: string;
    version: string;
    /** When it said this, and since when it runs. RFC 3339, as every time here. */
    at: string;
    started_at: string;
    state: 'starting' | 'online' | 'error' | 'simulated' | 'disabled';
    error?: string;
    since: string;
    /** Which of a redundant pair answers; absent when there is one device only. */
    device?: 'primary' | 'backup';
    /** How many times the connection fell since it runs. */
    drops: number;
    tags: TagCounts;
    scans: { every_ms: number; tags: number; last_ms: number; average_ms: number; longest_ms: number; overruns: number }[] | null;
    reads: number;
    published: number;
    /** What waits for the broker to answer again. */
    backlog_bytes: number;
    writes_ok: number;
    writes_failed: number;
    /** Sent, and the device did not answer in time: it may have carried them out. */
    writes_unconfirmed?: number;
    last_write_error?: string;
    /** The tags that are not good, at most 200. */
    problems: { tag_id: number; alias: string; address: string; quality: 0 | 1 | 2; reason?: QualityReason; message?: string; since: string }[] | null;
}

export interface GatewayDiagnostics {
    id: number;
    name: string;
    driver_type: Gateway['driver_type'];
    enabled: boolean;
    connection_status: string;
    last_seen?: number;
    /** False: the driver does not run, and `driver` is the last thing it said. */
    current: boolean;
    /** True: the driver runs and has said nothing for over a minute. */
    silent: boolean;
    /** When `driver` arrived, by the server's clock: the times in it are of the driver's, which may be wrong. */
    received_at?: string;
    driver: DriverStatus | null;
}

/** What is different in the copy of a gateway: the rest, passwords included, is the original's. */
export interface GatewayCopy {
    name: string;
    area_id?: number;
    /** Only the settings that change; null takes one away. */
    connection_config?: Record<string, unknown>;
    enabled?: boolean;
    /** A part of the text of every tag: of its name and description, of its address. */
    replace_in_names?: { from: string; to: string };
    replace_in_addresses?: { from: string; to: string };
}

const forOrg = (org?: number) => (org ? { headers: { 'X-Organization-ID': String(org) } } : undefined);

export const gatewaysApi = {
    /** The client certificate the gateway presents to its OPC UA server. */
    opcuaCertificate: async (id: number): Promise<OpcUaClientCertificate> => {
        const response = await api.get(`/gateways/${id}/opcua-certificate`);
        return response.data;
    },

    /** Forget the server certificate trusted on first use (after the server's was renewed). */
    resetOpcuaServerTrust: async (id: number): Promise<void> => {
        await api.delete(`/gateways/${id}/opcua-server-trust`);
    },

    /** The same certificate as a .der file, the format OPC UA servers import. */
    opcuaCertificateDer: async (id: number): Promise<Blob> => {
        const response = await api.get(`/gateways/${id}/opcua-certificate`, {
            params: { format: 'der' },
            responseType: 'blob',
        });
        return response.data;
    },

    getAll: async (areaId?: number): Promise<Gateway[]> => {
        const response = await api.get('/gateways', { params: { area_id: areaId } });
        return response.data ?? [];
    },

    get: async (id: number): Promise<Gateway> => {
        const response = await api.get(`/gateways/${id}`);
        return response.data;
    },

    /** What the driver says of itself and of its device: the answers, the times of the readings, the tags that are not good. */
    diagnostics: async (id: number): Promise<GatewayDiagnostics> => {
        const response = await api.get(`/gateways/${id}/diagnostics`);
        return response.data;
    },

    create: async ({ org_id, ...gateway }: CreateGatewayDto): Promise<Gateway> => {
        const response = await api.post('/gateways', gateway, forOrg(org_id));
        return response.data;
    },

    update: async (id: number, { org_id, ...changes }: Partial<CreateGatewayDto>): Promise<Gateway> => {
        const response = await api.put(`/gateways/${id}`, changes, forOrg(org_id));
        return response.data;
    },

    /** A gateway like this one, with its tags and their alarms: all of it or nothing. */
    copy: async (id: number, what: GatewayCopy): Promise<Gateway & { tags: number; alarms: number }> => {
        const response = await api.post(`/gateways/${id}/copy`, what);
        return response.data;
    },

    delete: async (id: number): Promise<void> => {
        await api.delete(`/gateways/${id}`);
    },

    testConnection: async (id: number): Promise<ConnectionTest> => {
        const response = await api.post(`/gateways/${id}/test`);
        return response.data;
    },

    browseNodes: async (gatewayId: number, nodeId?: string): Promise<{ nodes: OpcUaNode[], error?: string }> => {
        const response = await api.post(`/gateways/${gatewayId}/browse`, { node_id: nodeId || 'i=84' });
        return response.data;
    }
};
