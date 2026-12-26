import apiClient from './client';
import type { TagDataType } from '@/types';
import type { ImportResult } from './snmp';

export interface LoRaWANDevice {
  id: number;
  device_id: string;
  dev_eui: string;
  last_seen: string;
  last_rssi: number | null;
  last_snr: number | null;
  last_f_port: number | null;
  /** The fields a tag can read, each with its last value, and the type that suits each. Those with an @ are about the radio. */
  available_fields: Record<string, string>;
  field_types: Record<string, TagDataType>;
  raw_payload?: Record<string, unknown>;
  uplink_count: number;
  existing_tags: string[];
}

export interface ImportField {
  name: string;
  alias: string;
  data_type: TagDataType;
  historize: boolean;
}

export interface ImportDevice {
  device_id: string;
  fields: ImportField[];
}

export interface DownlinkRequest {
  device_id: string;
  dev_eui?: string;
  f_port: number;
  payload_hex: string;
  confirmed: boolean;
}

export const lorawanApi = {
  listDevices: (gatewayId: number) =>
    apiClient.get<LoRaWANDevice[]>(`/gateways/${gatewayId}/lorawan/devices`).then(r => r.data),

  importTags: (gatewayId: number, devices: ImportDevice[]) =>
    apiClient.post<ImportResult>(
      `/gateways/${gatewayId}/lorawan/devices/import`,
      { devices },
    ).then(r => r.data),

  sendDownlink: (gatewayId: number, req: DownlinkRequest) =>
    apiClient.post(`/gateways/${gatewayId}/lorawan/downlink`, req).then(r => r.data),
};
