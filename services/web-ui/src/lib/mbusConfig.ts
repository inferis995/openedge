// An MBUS gateway's connection_config, as the driver reads it
// (internal/mbus/gatewayconfig.go).
export type MbusConfig = Record<string, unknown>;

export const defaultMbusConfig = (): MbusConfig => ({
  transport: 'tcp',
  port: 10001,
  baud: 2400,
});

// The config to save: empty fields left out, only the transport's own.
export function cleanMbusConfig(c: MbusConfig): MbusConfig {
  const out: MbusConfig = {};
  for (const [k, v] of Object.entries(c)) {
    if (v === '' || v === undefined || v === null) continue;
    out[k] = typeof v === 'string' ? v.trim() : v;
  }
  if (out.transport === 'serial') {
    delete out.host;
    delete out.port;
  } else {
    delete out.device;
  }
  return out;
}

export function mbusConfigForForm(c: Record<string, unknown> | undefined): MbusConfig {
  return { ...defaultMbusConfig(), ...(c ?? {}) };
}
