import apiClient from './client';

export interface MbusRecord {
  index: number;
  /** The record's header in hexadecimal, as the meter's data sheet has it. */
  key: string;
  quantity: string;
  description: string;
  unit: string;
  value: number | string | null;
  /** Why there is no value. */
  error?: string;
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
