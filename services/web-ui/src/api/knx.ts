import apiClient from './client';

// A group address of the ETS export, or one picked from the bus monitor.
export interface KnxAddress {
  address: string;
  name: string;
  path: string;
  description?: string;
  dpt?: string;
  raw_dpt?: string;
  data_type?: string;
  unit?: string;
}

export interface KnxImportPoint {
  address: string;
  dpt: string;
  name?: string;
  write_address?: string;
}

export interface KnxImportResult {
  created: number;
  skipped: number;
  addresses?: KnxAddress[];
  unsupported?: KnxAddress[];
  errors?: string[];
  existing?: Record<string, string>;
}

export interface KnxSeen {
  address: string;
  last_raw: string | null;
  small: boolean;
  last_service: string | null;
  last_source: string | null;
  telegrams: number;
  last_seen: string;
  tag_alias?: string;
}

export const knxApi = {
  importETS: (gatewayId: number, etsBase64: string, preview: boolean, historize = true) =>
    apiClient.post<KnxImportResult>(`/gateways/${gatewayId}/knx/import`, { ets_base64: etsBase64, preview, historize })
      .then(r => r.data),
  importPoints: (gatewayId: number, points: KnxImportPoint[], historize = true) =>
    apiClient.post<KnxImportResult>(`/gateways/${gatewayId}/knx/import`, { points, historize }).then(r => r.data),
  seen: (gatewayId: number) => apiClient.get<KnxSeen[]>(`/gateways/${gatewayId}/knx/seen`).then(r => r.data),
};

// The datapoint types the driver reads and writes, for picking one.
export const KNX_DPTS: { value: string; label: string }[] = [
  { value: '1.001', label: '1.001 switch (on/off)' },
  { value: '1.008', label: '1.008 up/down' },
  { value: '1.009', label: '1.009 open/close' },
  { value: '5.001', label: '5.001 percent 0-100' },
  { value: '5.010', label: '5.010 counter 0-255' },
  { value: '6.010', label: '6.010 counter -128..127' },
  { value: '7.001', label: '7.001 pulses 0-65535' },
  { value: '8.001', label: '8.001 pulses ±32767' },
  { value: '9.001', label: '9.001 temperature °C' },
  { value: '9.004', label: '9.004 illuminance lx' },
  { value: '9.007', label: '9.007 humidity %' },
  { value: '9.008', label: '9.008 air quality ppm' },
  { value: '12.001', label: '12.001 counter 0-4294967295' },
  { value: '13.010', label: '13.010 active energy Wh' },
  { value: '13.013', label: '13.013 active energy kWh' },
  { value: '14.056', label: '14.056 power W' },
  { value: '17.001', label: '17.001 scene 1-64' },
  { value: '20.102', label: '20.102 HVAC mode' },
];

// Read a file as base64, bytes untouched (ETS writes UTF-16 or Latin-1 too).
export function fileToBase64(file: File): Promise<string> {
  return file.arrayBuffer().then((buf) => {
    let bin = '';
    const bytes = new Uint8Array(buf);
    for (let i = 0; i < bytes.length; i += 0x8000) {
      bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
    }
    return btoa(bin);
  });
}

// A first guess at the type of an address seen on the bus, from the size of
// its last value: one bit a switch, one byte a percentage, two bytes a
// 2-byte float (temperature), four a 4-byte float (power).
export function guessDpt(s: Pick<KnxSeen, 'small' | 'last_raw'>): string {
  if (s.small) return '1.001';
  const n = (s.last_raw ?? '').length / 2;
  if (n === 1) return '5.001';
  if (n === 2) return '9.001';
  if (n === 4) return '14.056';
  return '1.001';
}
