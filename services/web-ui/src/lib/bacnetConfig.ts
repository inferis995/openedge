// A BACNET_IP gateway's connection_config, as the driver reads it
// (internal/bacnet/gatewayconfig.go). One gateway is one BACnet/IP network.
export type BacnetConfig = Record<string, unknown>;

export const defaultBacnetConfig = (): BacnetConfig => ({
  network_mode: 'host',
  local_port: 47808,
  cov_enabled: true,
  alarms_enabled: true,
  writes_enabled: false,
});

// The config to save: empty fields left out, lists as arrays.
export function cleanBacnetConfig(c: BacnetConfig): BacnetConfig {
  const out: BacnetConfig = {};
  for (const [k, v] of Object.entries(c)) {
    if (v === '' || v === undefined || v === null) continue;
    if ((k === 'discovery_targets' || k === 'device_addresses') && typeof v === 'string') {
      const items = v.split(/[\n,;]/).map(s => s.trim()).filter(Boolean);
      if (items.length) out[k] = items;
      continue;
    }
    out[k] = v;
  }
  return out;
}

// For editing: lists back to one per line.
export function bacnetConfigForForm(c: Record<string, unknown> | undefined): BacnetConfig {
  const out: BacnetConfig = { ...defaultBacnetConfig(), ...(c ?? {}) };
  for (const k of ['discovery_targets', 'device_addresses']) {
    const v = out[k];
    if (Array.isArray(v)) out[k] = v.join('\n');
    else if (v && typeof v === 'object') out[k] = Object.entries(v as Record<string, unknown>).map(([i, a]) => `${i}=${String(a)}`).join('\n');
  }
  return out;
}
