import api from './client';

// The SIEM export (module siem_export of the Sicurezza OT pack,
// docs/modules/SIEM.md): destinations of the organization, or the platform's
// (scope=platform, global administrator).

export type Transport = 'syslog_udp' | 'syslog_tcp' | 'syslog_tls' | 'https';
export type Format = 'rfc5424' | 'cef' | 'leef' | 'json' | 'json_lines' | 'splunk_hec' | 'elastic_bulk';

export interface DestinationStatus {
    state: 'ok' | 'retrying' | 'failing' | 'idle' | 'disabled' | 'overflow';
    queued: number;
    oldest_queued_at?: string;
    overflow: boolean;
    consecutive_failures: number;
    next_attempt_at: string;
    last_attempt_at?: string;
    last_success_at?: string;
    last_error?: string;
    last_error_at?: string;
    last_latency_ms: number;
    sent_total: number;
    dropped_total: number;
    rejected_total: number;
}

export interface DestinationOptions { hostname?: string; app_name?: string; facility?: number; sd_id?: string; bom?: boolean; index?: string; sourcetype?: string }

export interface Destination {
    id: number;
    org_id: number | null;
    platform: boolean;
    name: string;
    enabled: boolean;
    transport: Transport;
    format: Format;
    host: string;
    port: number;
    url: string;
    framing: 'octet' | 'lf';
    tls_ca_pem: string;
    tls_server_name: string;
    tls_client_cert_pem: string;
    has_tls_client_key: boolean;
    auth_header: string;
    has_auth: boolean;
    options: DestinationOptions;
    categories: string[];
    min_severity: number;
    max_queue: number;
    batch_size: number;
    status: DestinationStatus;
    created_by: string;
    created_at: string;
    updated_at: string;
}

export type DestinationInput = Partial<Omit<Destination, 'id' | 'org_id' | 'platform' | 'status' | 'has_auth' | 'has_tls_client_key' | 'created_by' | 'created_at' | 'updated_at'>>
    & { auth_value?: string; tls_client_key_pem?: string };

export interface Meta {
    transports: Transport[]; syslog_formats: Format[]; http_formats: Format[]; categories: string[]; examples: Record<string, string>; global_admin: boolean;
}

const cfg = (org: number | null, platform: boolean) => ({
    ...(org ? { headers: { 'X-Organization-ID': String(org) } } : {}),
    params: platform ? { scope: 'platform' } : {},
});
const base = '/siem';

export const siemApi = {
    meta: (org: number | null) => api.get<Meta>(`${base}/meta`, cfg(org, false)).then((r) => r.data),
    list: (org: number | null, platform: boolean) => api.get<Destination[]>(`${base}/destinations`, cfg(org, platform)).then((r) => r.data),
    save: (org: number | null, platform: boolean, body: DestinationInput, id?: number) =>
        (id ? api.put<Destination>(`${base}/destinations/${id}`, body, cfg(org, platform)) : api.post<Destination>(`${base}/destinations`, body, cfg(org, platform)))
            .then((r) => r.data),
    remove: (org: number | null, platform: boolean, id: number) => api.delete(`${base}/destinations/${id}`, cfg(org, platform)),
    test: (org: number | null, platform: boolean, id: number) =>
        api.post<{ ok: boolean; latency_ms: number; error?: string }>(`${base}/destinations/${id}/test`, {}, { ...cfg(org, platform), timeout: 60000 }).then((r) => r.data),
    retry: (org: number | null, platform: boolean, id: number) =>
        api.post<{ sent: number; rejected: number; error?: string }>(`${base}/destinations/${id}/retry`, {}, { ...cfg(org, platform), timeout: 120000 }).then((r) => r.data),
    purge: (org: number | null, platform: boolean, id: number) => api.post<{ dropped: number }>(`${base}/destinations/${id}/purge`, {}, cfg(org, platform)).then((r) => r.data),
};
