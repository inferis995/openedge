import apiClient from './client';

export interface SnmpObject {
  oid: string;
  name: string;
  preset: string;
  type: string;
  value: string;
  walked_at: string | null;
  code: string;
  alias: string;
  data_type: string;
  unit: string;
  suggested: boolean;
  imported: boolean;
}

export interface SnmpDiscovery {
  status: 'requested' | 'running' | 'done' | 'error';
  started_at: string | null;
  finished_at: string | null;
  objects: number;
  error?: string;
  sys_descr: string | null;
  sys_name: string | null;
  sys_object_id: string | null;
}

export interface SnmpTrap {
  id: number;
  received_at: string;
  source: string;
  version: string;
  inform: boolean;
  trap_oid: string;
  trap_name: string;
  varbinds: { oid: string; name?: string; type: string; value: string }[];
  alarm_key: string | null;
  action: 'raise' | 'clear' | 'event' | null;
}

export interface ImportResult {
  created: number;
  skipped: number;
  errors?: string[] | null;
}

export const SNMP_PRESETS = ['system', 'interfaces', 'ups', 'entity_sensor'] as const;

export const snmpApi = {
  discover: (gatewayId: number, body: { presets?: string[]; roots?: string[] } = {}) =>
    apiClient.post(`/gateways/${gatewayId}/snmp/discover`, body).then(r => r.data),
  objects: (gatewayId: number) =>
    apiClient.get<{ discovery: SnmpDiscovery | null; objects: SnmpObject[] }>(`/gateways/${gatewayId}/snmp/objects`).then(r => r.data),
  importTags: (gatewayId: number, body: { presets?: string[]; points?: { oid: string; name?: string }[]; historize?: boolean }) =>
    apiClient.post<ImportResult>(`/gateways/${gatewayId}/snmp/import`, body).then(r => r.data),
  traps: (gatewayId: number, limit = 100) =>
    apiClient.get<SnmpTrap[]>(`/gateways/${gatewayId}/snmp/traps`, { params: { limit } }).then(r => r.data),
};

// A trap as people read it: its name, else its OID.
export function snmpTrapLabel(t: Pick<SnmpTrap, 'trap_oid' | 'trap_name'>): string {
  return t.trap_name || t.trap_oid;
}
