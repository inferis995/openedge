// A KNX_IP gateway's connection_config, as the driver reads it
// (internal/knx/gatewayconfig.go).
export type KnxConfig = Record<string, unknown>;

export const defaultKnxConfig = (): KnxConfig => ({
  mode: 'tunnel',
  gateway_port: 3671,
  read_on_start: true,
  monitor: true,
  writes_enabled: false,
});

// The config to save: empty fields left out.
export function cleanKnxConfig(c: KnxConfig): KnxConfig {
  const out: KnxConfig = {};
  for (const [k, v] of Object.entries(c)) {
    if (v === '' || v === undefined || v === null) continue;
    out[k] = typeof v === 'string' ? v.trim() : v;
  }
  if (out.mode === 'routing') delete out.gateway_ip;
  return out;
}

export function knxConfigForForm(c: Record<string, unknown> | undefined): KnxConfig {
  return { ...defaultKnxConfig(), ...(c ?? {}) };
}
