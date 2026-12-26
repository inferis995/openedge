// IEC_104 and DNP3 gateways' connection_config, as the drivers read them
// (internal/iec104/gatewayconfig.go, internal/dnp3/gatewayconfig.go).
export type TelecontrolConfig = Record<string, unknown>;

export const defaultIec104Config = (): TelecontrolConfig => ({
  port: 2404,
  common_address: 1,
  time_zone: 'UTC',
  gi_interval_s: 900,
  ci_interval_s: 900,
  select_before_operate: true,
  writes_enabled: false,
});

export const defaultDnp3Config = (): TelecontrolConfig => ({
  port: 20000,
  master_address: 1,
  outstation_address: 10,
  integrity_interval_s: 3600,
  event_poll_s: 5,
  unsolicited: true,
  time_sync: 'lan',
  select_before_operate: true,
  writes_enabled: false,
});

export function defaultTelecontrolConfig(driver: string): TelecontrolConfig {
  return driver === 'DNP3' ? defaultDnp3Config() : defaultIec104Config();
}

/** The config to save: empty fields left out, text trimmed. */
export function cleanTelecontrolConfig(c: TelecontrolConfig): TelecontrolConfig {
  const out: TelecontrolConfig = {};
  for (const [k, v] of Object.entries(c)) {
    if (v === '' || v === undefined || v === null) continue;
    out[k] = typeof v === 'string' ? v.trim() : v;
  }
  return out;
}

export function telecontrolConfigForForm(driver: string, c: Record<string, unknown> | undefined): TelecontrolConfig {
  return { ...defaultTelecontrolConfig(driver), ...(c ?? {}) };
}

/** Where the station is, for the list of gateways. */
export function telecontrolConnection(driver: string, c: Record<string, unknown> | undefined): { address: string; detail: string } {
  const host = String(c?.host ?? '–');
  if (driver === 'DNP3') {
    return { address: `${host}:${Number(c?.port ?? 20000)}`, detail: `master ${Number(c?.master_address ?? 1)}, outstation ${Number(c?.outstation_address ?? 10)}` };
  }
  const backup = c?.backup_host ? ` / ${String(c.backup_host)}` : '';
  return { address: `${host}${backup}:${Number(c?.port ?? 2404)}`, detail: `CA ${Number(c?.common_address ?? 1)}` };
}
