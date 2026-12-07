// An ETHERNET_IP gateway's connection_config, as the driver reads it
// (internal/enip/gatewayconfig.go).
export type EnipConfig = Record<string, unknown>;

export const defaultEnipConfig = (): EnipConfig => ({
  port: 44818,
  path: '1,0',
  writes_enabled: false,
});

// The config to save: empty fields left out, except the path: an empty
// path is a device that is not in a chassis, not "the default".
export function cleanEnipConfig(c: EnipConfig): EnipConfig {
  const out: EnipConfig = {};
  for (const [k, v] of Object.entries(c)) {
    if (k === 'path') {
      out.path = typeof v === 'string' ? v.trim() : '';
      continue;
    }
    if (v === '' || v === undefined || v === null) continue;
    out[k] = typeof v === 'string' ? v.trim() : v;
  }
  delete out.slot;
  return out;
}

export function enipConfigForForm(c: Record<string, unknown> | undefined): EnipConfig {
  return { ...defaultEnipConfig(), ...(c ?? {}) };
}
