import apiClient from './client';

export interface MbusRecord {
  index: number;
  quantity: string;
  description: string;
  unit: string;
  value: number | string | null;
  function: string;
  storage: number;
  tariff: number;
  subunit: number;
  data_type: string;
}

export interface MbusMeter {
  address: string;
  primary: number | null;
  secondary: string;
  manufacturer: string;
  version: number | null;
  medium: number | null;
  medium_name: string;
  records: MbusRecord[] | null;
  read_at: string | null;
  error?: string;
  imported: number[];
}

export interface MbusDiscovery {
  status: 'requested' | 'running' | 'done' | 'error';
  started_at: string | null;
  finished_at: string | null;
  meters: number;
  error?: string;
}

export interface MbusImportResult {
  created: number;
  skipped: number;
  errors?: string[] | null;
}

export const mbusApi = {
  discover: (gatewayId: number, body: { mode?: 'primary' | 'secondary' | 'both'; low?: number; high?: number } = {}) =>
    apiClient.post(`/gateways/${gatewayId}/mbus/discover`, body).then(r => r.data),
  meters: (gatewayId: number) =>
    apiClient.get<{ discovery: MbusDiscovery | null; meters: MbusMeter[] }>(`/gateways/${gatewayId}/mbus/meters`).then(r => r.data),
  importTags: (gatewayId: number, body: { meters?: string[]; points?: { address: string; record: number; name?: string }[]; historize?: boolean }) =>
    apiClient.post<MbusImportResult>(`/gateways/${gatewayId}/mbus/import`, body).then(r => r.data),
};

// A record as people read it: "Energy 123456 kWh (storage 1)".
export function recordLabel(r: MbusRecord): string {
  const extra: string[] = [];
  if (r.function !== 'instantaneous') extra.push(r.function);
  if (r.storage > 0) extra.push(`storage ${r.storage}`);
  if (r.tariff > 0) extra.push(`tariff ${r.tariff}`);
  return `${r.description}${extra.length ? ` (${extra.join(', ')})` : ''}`;
}
