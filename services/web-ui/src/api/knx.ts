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

// The datapoint types to pick from: some of every main type the driver reads
// (internal/knx/dpt.go). Their names are knx.dpt in the locales.
export const KNX_DPTS = [
  '1.001', '1.008', '1.009', '2.001', '3.007', '3.008',
  '5.001', '5.003', '5.004', '5.010', '6.001', '6.010', '17.001', '18.001', '20.102', '20.105', '21.001',
  '9.001', '9.002', '9.004', '9.005', '9.006', '9.007', '9.008', '9.009', '9.020', '9.021', '9.022', '9.024', '9.025', '9.026', '9.028',
  '7.001', '7.005', '7.012', '7.013', '7.600', '8.001', '8.010', '8.011', '22.101',
  '10.001', '11.001', '232.600',
  '14.056', '14.019', '14.027', '14.033', '14.057', '14.058', '14.065', '14.068', '14.076',
  '13.010', '13.013', '13.015', '13.016', '13.001', '13.002', '12.001', '12.100', '12.1200',
  '29.010', '29.012', '19.001', '16.000',
];

// The bytes of each main type's values; 0 is up to six bits, sent with the service.
const DPT_BYTES: Record<string, number> = {
  1: 0, 2: 0, 3: 0, 5: 1, 6: 1, 17: 1, 18: 1, 20: 1, 21: 1, 7: 2, 8: 2, 9: 2, 22: 2, 10: 3, 11: 3, 232: 3, 12: 4, 13: 4, 14: 4, 19: 8, 29: 8, 16: 14,
};

// The types an address seen on the bus can have, from the size of its last
// value: the driver refuses the others. The likeliest is the first.
export function dptsFor(s: Pick<KnxSeen, 'small' | 'last_raw'>): string[] {
  const bytes = s.small ? 0 : (s.last_raw ?? '').length / 2;
  const fit = KNX_DPTS.filter((d) => DPT_BYTES[d.split('.')[0]] === bytes);
  return fit.length && (s.small || bytes) ? fit : KNX_DPTS;
}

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
