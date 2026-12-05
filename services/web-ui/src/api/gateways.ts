import api from './client';
import { Gateway, CreateGatewayDto, OpcUaNode } from '@/types';

export interface OpcUaClientCertificate {
    application_uri: string;
    thumbprint: string;
    certificate_pem: string;
    /** The server certificate the gateway trusts: pinned, or the first one seen. */
    server_thumbprint?: string;
    server_pinned?: boolean;
    server_trusted_at?: string;
}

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

    create: async (data: CreateGatewayDto): Promise<Gateway> => {
        const config = data.org_id ? {
            headers: {
                'X-Organization-ID': data.org_id.toString()
            }
        } : undefined;

        // Transform flat DTO to nested backend structure
        const payload: Record<string, unknown> = {
            area_id: data.area_id,
            name: data.name,
            driver_type: data.driver_type,
            scan_rate_ms: data.scan_rate_ms,
            enabled: data.enabled,
            zero_based: data.zero_based ?? false,
        };
        // Its place on the map, when given: dropped here, a new gateway was
        // always created without one, whatever the form said.
        if (typeof data.latitude === 'number' && typeof data.longitude === 'number') {
            payload.latitude = data.latitude;
            payload.longitude = data.longitude;
        }

        // GatewaysPage pre-builds connection_config for all driver types including LORAWAN/MQTT.
        // Use it when present; fall back to field-by-field construction otherwise.
        if (data.connection_config) {
            payload.connection_config = data.connection_config;
        } else if (data.driver_type === 'OPC_UA') {
            payload.connection_config = {
                endpoint: data.endpoint || '',
                auth_mode: data.auth_mode || 'Anonymous',
                username: data.username || '',
                password: data.password || '',
                cert_file: data.cert_file || '',
                key_file: data.key_file || '',
            };
        } else if (data.driver_type === 'MQTT') {
            payload.connection_config = {};
        } else {
            payload.connection_config = {
                ip_address: data.ip_address,
                port: data.port,
                rack: data.rack,
                slot: data.slot,
                slave_id: data.slave_id,
            };
        }

        const response = await api.post('/gateways', payload, config);
        return response.data;
    },

    update: async (id: number, data: Partial<CreateGatewayDto>): Promise<Gateway> => {
        const config = data.org_id ? {
            headers: {
                'X-Organization-ID': data.org_id.toString()
            }
        } : undefined;

        // Build a CLEAN payload with ONLY the fields the backend UpdateGatewayRequest expects
        const payload: Record<string, unknown> = {};

        if (data.name !== undefined) payload.name = data.name;
        if (data.driver_type !== undefined) payload.driver_type = data.driver_type;
        if (data.scan_rate_ms !== undefined) payload.scan_rate_ms = data.scan_rate_ms;
        if (data.enabled !== undefined) payload.enabled = data.enabled;
        if (data.zero_based !== undefined) payload.zero_based = data.zero_based;
        // Posizione sulla mappa: sempre in coppia, il backend le vuole insieme
        if (data.latitude !== undefined && data.longitude !== undefined) {
            payload.latitude = data.latitude;
            payload.longitude = data.longitude;
        }

        // A connection_config built by the caller (GatewaysPage, the setup
        // wizard) is sent as it is. Rebuilding it here from a few fields
        // dropped the rest: editing an OPC UA gateway lost its security mode,
        // policy and pinned server certificate.
        if (data.connection_config) {
            payload.connection_config = data.connection_config;
        } else if (data.driver_type === 'OPC_UA') {
            payload.connection_config = {
                endpoint: data.endpoint || '',
                auth_mode: data.auth_mode || 'Anonymous',
                username: data.username || '',
                password: data.password || '',
                cert_file: data.cert_file || '',
                key_file: data.key_file || '',
            };
        } else if (data.driver_type === 'S7') {
            payload.connection_config = {
                ip_address: data.ip_address,
                rack: data.rack,
                slot: data.slot,
            };
        } else if (data.driver_type === 'MODBUS_TCP') {
            payload.connection_config = {
                ip_address: data.ip_address,
                port: data.port,
                slave_id: data.slave_id,
            };
        } else if (data.driver_type === 'MQTT') {
            payload.connection_config = data.connection_config || {};
        } else if (data.driver_type === 'LORAWAN') {
            payload.connection_config = data.connection_config || {};
        } else if (data.ip_address || data.port || data.rack || data.slot || data.slave_id) {
            // Fallback for partial updates without driver_type
            payload.connection_config = {
                ip_address: data.ip_address,
                port: data.port,
                rack: data.rack,
                slot: data.slot,
                slave_id: data.slave_id,
            };
        }

        // If data already has a pre-built connection_config (from GatewaysPage), use it
        if (data.connection_config && !payload.connection_config) {
            payload.connection_config = data.connection_config;
        }

        const response = await api.put(`/gateways/${id}`, payload, config);
        return response.data;
    },

    delete: async (id: number): Promise<void> => {
        await api.delete(`/gateways/${id}`);
    },

    testConnection: async (id: number): Promise<{ success: boolean; message: string }> => {
        const response = await api.post(`/gateways/${id}/test`);
        return response.data;
    },

    browseNodes: async (gatewayId: number, nodeId?: string): Promise<{ nodes: OpcUaNode[], error?: string }> => {
        const response = await api.post(`/gateways/${gatewayId}/browse`, { node_id: nodeId || 'i=84' });
        return response.data;
    }
};
