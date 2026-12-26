import apiClient from './client';
import type { MbusRecord } from './mbus';
import type { ImportResult } from './snmp';

export interface WmbusMeter {
  id: string;
  manufacturer: string;
  version: number | null;
  device_type: number | null;
  medium_name: string;
  mode: string;
  rssi_dbm: number | null;
  security: number;
  encrypted: boolean;
  has_key: boolean;
  decrypted: boolean;
  error?: string;
  records: MbusRecord[] | null;
  telegrams: number;
  first_seen: string;
  last_seen: string;
  imported: number[];
}

/** A meter's AES key as the server wants it, 32 hexadecimal digits, however it was written; null when it is not one. */
export function normalizeWmbusKey(s: string): string | null {
  const key = s.replace(/[\s:-]/g, '').toUpperCase();
  return /^[0-9A-F]{32}$/.test(key) ? key : null;
}

export const wmbusApi = {
  meters: (gatewayId: number) =>
    apiClient.get<{ meters: WmbusMeter[]; keys_storable: boolean }>(`/gateways/${gatewayId}/wmbus/meters`).then(r => r.data),
  setKey: (gatewayId: number, meter: string, key: string) =>
    apiClient.put(`/gateways/${gatewayId}/wmbus/meters/${meter}/key`, { key }).then(r => r.data),
  deleteKey: (gatewayId: number, meter: string) =>
    apiClient.delete(`/gateways/${gatewayId}/wmbus/meters/${meter}/key`).then(r => r.data),
  importTags: (gatewayId: number, body: { meters?: string[]; points?: { meter: string; record: number; name?: string }[]; historize?: boolean }) =>
    apiClient.post<ImportResult>(`/gateways/${gatewayId}/wmbus/import`, body).then(r => r.data),
};
