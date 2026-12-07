import apiClient from './client';
import type { ImportResult } from './snmp';

// ---- telecontrol (IEC 104, DNP3) -------------------------------------------------

export interface TelecontrolLink {
  gateway_id: number;
  protocol: string;
  connected: boolean;
  address: string;
  last_rx: string | null;
  last_event_at: string | null;
  last_source_time: string | null;
  lag_ms: number | null;
  events: number;
  spool_bytes: number;
  info: string;
  discovery_status: string;
  discovery_at: string | null;
  discovery_error?: string;
  updated_at: string;
}

export interface TelecontrolPoint {
  address: string;
  kind: string;
  type: string;
  data_type: string;
  value: number;
  quality: number;
  flags: string;
  cause: string;
  source_time: string | null;
  seen_at: string;
  imported: boolean;
}

export const telecontrolApi = {
  discover: (gw: number) => apiClient.post(`/gateways/${gw}/telecontrol/discover`, {}).then(r => r.data),
  points: (gw: number) =>
    apiClient.get<{ protocol: string; link: TelecontrolLink | null; points: TelecontrolPoint[] }>(`/gateways/${gw}/telecontrol/points`).then(r => r.data),
  import: (gw: number, body: { all?: boolean; points?: { address?: string; code?: string; name?: string }[] }) =>
    apiClient.post<ImportResult>(`/gateways/${gw}/telecontrol/import`, body).then(r => r.data),
};

// ---- remote sites ------------------------------------------------------------------

export interface QualityCount { good: number; uncertain: number; bad: number; none: number }

export interface RemoteGateway {
  id: number;
  name: string;
  driver_type: string;
  enabled: boolean;
  status: 'ok' | 'degraded' | 'down' | 'unknown' | 'disabled';
  health_status: string;
  health_reported_at: string | null;
  last_contact: string | null;
  tags: number;
  quality: QualityCount;
  last_source_time: string | null;
  last_arrival: string | null;
  lag_ms: number | null;
  backlog_bytes: number;
  link: TelecontrolLink | null;
}

export interface RemoteSite {
  id: number;
  name: string;
  status: RemoteGateway['status'];
  last_contact: string | null;
  tags: number;
  quality: QualityCount;
  max_lag_ms: number | null;
  backlog_bytes: number;
  gateways: RemoteGateway[];
}

// ---- water ----------------------------------------------------------------------------

export interface District {
  id: number;
  name: string;
  inputs: number[];
  outputs: number[];
  measure: 'flow' | 'volume';
  net_tag_id: number | null;
  night_start_min: number;
  night_end_min: number;
  bucket_min: number;
  mnf_threshold_m3h: number | null;
  time_zone: string;
  alarm_event_id: number | null;
}

export interface Balance { input_m3: number; output_m3: number; loss_m3: number; loss_pct: number; coverage: number }

export interface Night {
  night: string;
  mnf_m3h: number;
  at: string | null;
  avg_m3h: number;
  buckets: number;
  over_threshold: boolean;
  computed_at: string;
}

export interface NightResult {
  night: string;
  flow: { mnf_m3h: number; at: string; avg_m3h: number; buckets: number } | null;
  over_threshold: boolean;
  alarm_event_id: number | null;
  action: string;
}

// ---- photovoltaics -----------------------------------------------------------------------

export interface Plant {
  id: number;
  name: string;
  peak_power_kwp: number;
  energy_tag_id: number | null;
  energy_unit: string;
  power_tag_id: number | null;
  power_unit: string;
  irradiance_tag_id: number | null;
  export_tag_id: number | null;
  export_unit: string;
  threshold_wm2: number;
}

export interface Performance {
  energy_kwh: number;
  export_kwh: number;
  irradiation_kwh_m2: number;
  reference_yield_h: number;
  specific_yield_kwh_kwp: number;
  performance_ratio: number;
  availability_pct: number;
  sun_hours: number;
  producing_sun_hours: number;
}

export interface PlantDay extends Performance { day: string }

export const utilityApi = {
  sites: () => apiClient.get<{ sites: RemoteSite[]; generated_at: string }>('/utility/sites').then(r => r.data),

  districts: () => apiClient.get<District[]>('/utility/water/districts').then(r => r.data),
  createDistrict: (d: Partial<District> & { name: string; inputs: number[] }) =>
    apiClient.post<District>('/utility/water/districts', d).then(r => r.data),
  updateDistrict: (id: number, d: Partial<District>) => apiClient.put<District>(`/utility/water/districts/${id}`, d).then(r => r.data),
  deleteDistrict: (id: number) => apiClient.delete(`/utility/water/districts/${id}`).then(r => r.data),
  balance: (id: number, from: string, to: string) =>
    apiClient.get<{ balance: Balance }>(`/utility/water/districts/${id}/balance`, { params: { from, to } }).then(r => r.data.balance),
  nights: (id: number, days = 30) =>
    apiClient.get<{ nights: Night[] }>(`/utility/water/districts/${id}/mnf`, { params: { days } }).then(r => r.data.nights),
  evaluate: (id: number, night?: string) =>
    apiClient.post<NightResult>(`/utility/water/districts/${id}/mnf/evaluate`, { night }).then(r => r.data),

  plants: () => apiClient.get<Plant[]>('/utility/pv/plants').then(r => r.data),
  createPlant: (p: Partial<Plant> & { name: string }) => apiClient.post<Plant>('/utility/pv/plants', p).then(r => r.data),
  deletePlant: (id: number) => apiClient.delete(`/utility/pv/plants/${id}`).then(r => r.data),
  performance: (id: number, from: string, to: string, tz?: string) =>
    apiClient.get<{ performance: Performance; days?: PlantDay[] }>(`/utility/pv/plants/${id}/performance`,
      { params: { from, to, by: 'day', tz } }).then(r => r.data),
};

// ---- SunSpec ------------------------------------------------------------------------------

export interface SunSpecValue {
  model: number;
  point: string;
  label: string;
  type: string;
  units: string;
  address: number;
  value: number;
  text?: string;
  implemented: boolean;
}

export interface SunSpecModel { id: number; name: string; address: number; length: number; known: boolean; points: SunSpecValue[]; error?: string }

export const sunspecApi = {
  discover: (gw: number) => apiClient.post(`/gateways/${gw}/sunspec/discover`, {}).then(r => r.data),
  models: (gw: number) =>
    apiClient.get<{ discovery: { status: string; error?: string } | null; device: { manufacturer: string; model: string; serial: string; models: number[] }; models: SunSpecModel[] }>(
      `/gateways/${gw}/sunspec`).then(r => r.data),
  import: (gw: number, models: number[]) => apiClient.post<ImportResult>(`/gateways/${gw}/sunspec/import`, { models }).then(r => r.data),
};

/** A quality count as "12 / 1 / 0". */
export function qualityLine(q: QualityCount): string {
  return `${q.good} / ${q.uncertain} / ${q.bad}`;
}

/** Bytes, human readable. */
export function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KiB`;
  return `${(n / 1024 / 1024).toFixed(1)} MiB`;
}

/** A delay in ms, human readable. */
export function formatLag(ms: number | null): string {
  if (ms === null || ms === undefined) return '—';
  const a = Math.abs(ms);
  if (a < 1000) return `${ms} ms`;
  if (a < 60_000) return `${(ms / 1000).toFixed(1)} s`;
  if (a < 3_600_000) return `${(ms / 60_000).toFixed(1)} min`;
  return `${(ms / 3_600_000).toFixed(1)} h`;
}
