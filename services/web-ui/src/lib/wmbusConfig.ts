// A WMBUS gateway's connection_config, as the driver reads it
// (internal/wmbus/gatewayconfig.go).
export type WmbusConfig = Record<string, unknown>;

export const defaultWmbusConfig = (): WmbusConfig => ({
  transport: 'serial',
  device: '/dev/ttyUSB0',
  stick: 'im871a',
  mode: 'T1',
});

// The config to save: empty fields left out, only the transport's own.
export function cleanWmbusConfig(c: WmbusConfig): WmbusConfig {
  const out: WmbusConfig = {};
  for (const [k, v] of Object.entries(c)) {
    if (v === '' || v === undefined || v === null) continue;
    out[k] = typeof v === 'string' ? v.trim() : v;
  }
  if (out.transport === 'tcp') {
    delete out.device;
  } else {
    delete out.host;
    delete out.port;
  }
  return out;
}

export function wmbusConfigForForm(c: Record<string, unknown> | undefined): WmbusConfig {
  return { ...defaultWmbusConfig(), ...(c ?? {}) };
}

// A meter's key as people paste it: 32 hex digits, separators allowed.
export function normalizeWmbusKey(s: string): string | null {
  const k = s.replace(/[\s:-]/g, '').toUpperCase();
  return /^[0-9A-F]{32}$/.test(k) ? k : null;
}
