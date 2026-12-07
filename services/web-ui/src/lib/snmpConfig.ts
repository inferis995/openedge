// An SNMP gateway's connection_config, as the driver reads it
// (internal/snmp/gatewayconfig.go).
export type SnmpConfig = Record<string, unknown>;

export const defaultSnmpConfig = (): SnmpConfig => ({
  port: 161,
  version: '2c',
  community: 'public',
  writes_enabled: false,
});

const V3_FIELDS = ['username', 'security_level', 'auth_protocol', 'auth_passphrase', 'priv_protocol', 'priv_passphrase', 'context_name'];
const V12_FIELDS = ['community', 'write_community'];

// The config to save: empty fields left out, only the version's own
// credentials, the trap settings only when traps are received.
export function cleanSnmpConfig(c: SnmpConfig): SnmpConfig {
  const out: SnmpConfig = {};
  for (const [k, v] of Object.entries(c)) {
    if (v === '' || v === undefined || v === null) continue;
    out[k] = typeof v === 'string' ? v.trim() : v;
  }
  if (out.version === '3') {
    for (const k of V12_FIELDS) delete out[k];
  } else {
    for (const k of V3_FIELDS) delete out[k];
  }
  if (!out.trap_port || Number(out.trap_port) === 0) {
    delete out.trap_port;
    delete out.trap_community;
    delete out.trap_sources;
  }
  return out;
}

export function snmpConfigForForm(c: Record<string, unknown> | undefined): SnmpConfig {
  return { ...defaultSnmpConfig(), ...(c ?? {}) };
}
