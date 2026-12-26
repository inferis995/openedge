import apiClient from './client';
import type { TagDataType } from '@/types';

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
  data_type: TagDataType;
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

export interface ScheduleTimeValue {
  time: string;
  value: number | boolean | null;
}

export interface ScheduleDateEntry {
  date?: string;
  from?: string;
  to?: string;
  month?: number;
  week?: number;
  weekday?: number;
}

export interface ScheduleException extends ScheduleDateEntry {
  calendar?: number;
  values: ScheduleTimeValue[];
  priority: number;
}

export interface ScheduleDoc {
  kind: 'schedule' | 'calendar';
  instance: number;
  name: string;
  value_type?: string;
  present_value?: unknown;
  default?: unknown;
  weekly?: ScheduleTimeValue[][];
  exceptions?: ScheduleException[];
  dates?: ScheduleDateEntry[];
}

export interface BacnetSchedule {
  kind: 'schedule' | 'calendar';
  instance: number;
  name: string;
  doc: ScheduleDoc | null;
  read_at: string | null;
  error?: string;
  write_status?: string;
  write_error?: string;
  written_at?: string;
  written_by?: string;
}

export interface BacnetTrendLog {
  device: number;
  instance: number;
  name: string;
  logged: string;
  tag_id: number | null;
  tag_alias: string | null;
  log_interval_s: number | null;
  read_at: string | null;
  recovered_at: string | null;
  recovered_from: string | null;
  recovered_to: string | null;
  recovered: number;
  error?: string;
}

export const bacnetApi = {
  trendLogs: (gatewayId: number) =>
    apiClient.get<BacnetTrendLog[]>(`/gateways/${gatewayId}/bacnet/trendlogs`).then(r => r.data),
  schedules: (gatewayId: number, device: number) =>
    apiClient.get<BacnetSchedule[]>(`/gateways/${gatewayId}/bacnet/devices/${device}/schedules`).then(r => r.data),

  refreshSchedules: (gatewayId: number, device: number) =>
    apiClient.post(`/gateways/${gatewayId}/bacnet/devices/${device}/schedules/refresh`).then(r => r.data),

  writeSchedule: (gatewayId: number, device: number, doc: ScheduleDoc) =>
    apiClient.put(`/gateways/${gatewayId}/bacnet/devices/${device}/schedules/${doc.kind}/${doc.instance}`, doc).then(r => r.data),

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
