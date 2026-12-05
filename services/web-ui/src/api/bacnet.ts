import apiClient from './client';

export interface BacnetDiscovery {
  status: 'requested' | 'running' | 'done' | 'error';
  started_at: string | null;
  finished_at: string | null;
  devices: number;
  objects: number;
  error?: string;
}

export interface BacnetDevice {
  device_instance: number;
  address: string;
  name: string;
  vendor_name: string;
  model_name: string;
  object_count: number;
  imported: number;
  error?: string;
  last_seen: string;
}

export interface BacnetObject {
  object_type: number;
  type_name: string;
  type: string;
  object_instance: number;
  name: string;
  description: string;
  units?: string;
  unit_symbol?: string;
  data_type: 'REAL' | 'BOOL' | 'DINT' | 'STRING';
  code: string;
  imported: boolean;
}

export interface BacnetDiscoverRequest {
  low?: number;
  high?: number;
  targets?: string[];
  wait_s?: number;
}

export interface BacnetImportPoint {
  device: number;
  type: string;
  instance: number;
  alias?: string;
}

export interface BacnetImportResult {
  created: number;
  skipped: number;
  message: string;
}

export interface BacnetAlarm {
  alarm_event_id: number;
  tag_id: number;
  code: string;
  device_instance: number;
  event_state: string;
  status: string;
  severity: string;
  message: string;
  trigger_time: string;
  clear_time: string | null;
  ack_user: string | null;
  ack_required: boolean;
  acked_in_device: boolean;
  device_ack_at: string | null;
  device_ack_error: string | null;
}

export const bacnetApi = {
  alarms: (gatewayId: number) =>
    apiClient.get<BacnetAlarm[]>(`/gateways/${gatewayId}/bacnet/alarms`).then(r => r.data),

  discover: (gatewayId: number, req: BacnetDiscoverRequest = {}) =>
    apiClient.post(`/gateways/${gatewayId}/bacnet/discover`, req).then(r => r.data),

  devices: (gatewayId: number) =>
    apiClient
      .get<{ discovery: BacnetDiscovery | null; devices: BacnetDevice[] }>(`/gateways/${gatewayId}/bacnet/devices`)
      .then(r => r.data),

  objects: (gatewayId: number, device: number) =>
    apiClient.get<BacnetObject[]>(`/gateways/${gatewayId}/bacnet/devices/${device}/objects`).then(r => r.data),

  importTags: (gatewayId: number, body: { devices?: number[]; points?: BacnetImportPoint[]; historize?: boolean }) =>
    apiClient.post<BacnetImportResult>(`/gateways/${gatewayId}/bacnet/import`, body).then(r => r.data),
};
