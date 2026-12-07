import apiClient from './client';
import type { ImportResult } from './snmp';

export interface EnipLeaf {
  path: string;
  type: string;
  data_type: string;
  imported: boolean;
}

export interface EnipMember {
  name: string;
  type: string;
  type_code: number;
  array?: number;
  members?: EnipMember[];
}

export interface EnipTag {
  name: string;
  program: string;
  type: string;
  type_code: number;
  dims: number[] | null;
  members?: EnipMember[];
  uploaded_at: string | null;
  leaves: EnipLeaf[];
}

export interface EnipDiscovery {
  status: 'requested' | 'running' | 'done' | 'error';
  started_at: string | null;
  finished_at: string | null;
  tags: number;
  error?: string;
  product_name: string | null;
  vendor: string | null;
  revision: string | null;
  serial: string | null;
}

export const enipApi = {
  discover: (gatewayId: number) => apiClient.post(`/gateways/${gatewayId}/enip/discover`, {}).then(r => r.data),
  tags: (gatewayId: number) =>
    apiClient.get<{ discovery: EnipDiscovery | null; tags: EnipTag[] }>(`/gateways/${gatewayId}/enip/tags`).then(r => r.data),
  importTags: (gatewayId: number, body: { tags?: string[]; points?: { code: string; name?: string; data_type?: string }[]; historize?: boolean }) =>
    apiClient.post<ImportResult>(`/gateways/${gatewayId}/enip/import`, body).then(r => r.data),
};

// "DINT[10]", "MOTOR_T", "REAL[2,3]".
export function enipTypeLabel(t: Pick<EnipTag, 'type' | 'dims'>): string {
  return t.dims && t.dims.length ? `${t.type}[${t.dims.join(',')}]` : t.type;
}
