import type { Gateway } from '@/types';

// The settings of every driver's connection_config, as its Go parser reads them
// (internal/<driver>, checked by internal/tagaddr/connection.go): what the form
// shows, what it accepts and what it saves all come from here. Their names and
// explanations are in locales/*/gateway-fields.json, by driver and key.

export type DriverType = Gateway['driver_type'];
export type Connection = Record<string, unknown>;
/** A setting's value, or the driver's own where there is none. */
export type Get = (key: string) => unknown;

export interface FieldSpec {
    key: string;
    /** 'list' is one value per line, 'lines' a text of several lines, 'segments' a choice always in sight. */
    kind: 'text' | 'secret' | 'number' | 'choice' | 'segments' | 'flag' | 'lines' | 'list' | 'zone';
    range?: [number, number] | ((get: Get) => [number, number]);
    unit?: string;
    options?: readonly (string | number)[];
    /** What the driver takes when there is none: shown in grey, or as the choice made. */
    default?: string | number | boolean | ((get: Get) => string | number | boolean | undefined);
    /** What a new gateway starts with, where it is not the default. */
    start?: string | number | boolean;
    example?: string | ((get: Get) => string);
    required?: boolean | ((get: Get) => boolean);
    /** When it counts: otherwise it is neither shown nor saved. */
    when?: (get: Get) => boolean;
    /** The switch it is shown under. While that is off it is not shown, and is kept for when it is on again. */
    under?: string;
    place?: 'security' | 'message' | 'advanced' | ((get: Get) => 'advanced' | undefined);
    /** Of the four columns of the grid: a number and a choice in 'one' or 'half', an address in 'half'. */
    size?: 'wide' | 'most' | 'half' | 'one';
    /** The second device of a redundant pair may have another one. */
    pair?: true;
    /** When two gateways on the same machine cannot share it: a copy is asked for its own. */
    own?: (get: Get) => boolean;
    /** Empty means something else than missing, and is saved. */
    emptyCounts?: true;
    /** A host: only the name or the address. */
    address?: true;
    /** Its name in the locales, where the key alone does not tell. */
    name?: (get: Get) => string;
}

type More = Partial<FieldSpec>;
const text = (key: string, more?: More): FieldSpec => ({ key, kind: 'text', ...more });
const secret = (key: string, more?: More): FieldSpec => ({ key, kind: 'secret', ...more });
const number = (key: string, min: number, max: number, def?: FieldSpec['default'], more?: More): FieldSpec =>
    ({ key, kind: 'number', range: [min, max], default: def, ...more });
const choice = (key: string, options: FieldSpec['options'], def: FieldSpec['default'], more?: More): FieldSpec =>
    ({ key, kind: 'choice', options, default: def, ...more });
const flag = (key: string, def: boolean, more?: More): FieldSpec => ({ key, kind: 'flag', default: def, ...more });
const host = (example: string, more?: More): FieldSpec => text('host', { example, required: true, pair: true, address: true, ...more });
const port = (def: FieldSpec['default'], more?: More): FieldSpec => number('port', 1, 65535, def, { pair: true, ...more });
const timeout = (min: number, max: number, def: FieldSpec['default']): FieldSpec =>
    number('timeout_ms', min, max, def, { unit: 'ms', place: 'advanced' });

const security = { place: 'security' } as const;
const advanced = { place: 'advanced' } as const;
const serialPort = text('device', { example: '/dev/ttyUSB0', required: true, pair: true, when: (get) => get('transport') !== 'tcp' });
const zone = { kind: 'zone', default: 'UTC', ...advanced } as const;
const commands = flag('writes_enabled', false);

const encrypted = (get: Get) => get('tls') === true;
/** For the brokers and servers reached with TLS (internal/connconfig), which refuses these settings without it. */
const tls: FieldSpec[] = [
    flag('tls', false, security),
    { key: 'tls_ca', kind: 'lines', under: 'tls', when: encrypted, ...security },
    flag('tls_insecure', false, { under: 'tls', when: encrypted, ...security }),
    { key: 'tls_cert', kind: 'lines', when: encrypted, required: (get) => !!get('tls_private_key'), ...advanced },
    { key: 'tls_private_key', kind: 'lines', when: encrypted, required: (get) => !!get('tls_cert'), ...advanced },
];
const mqttPort = port((get) => (encrypted(get) ? 8883 : 1883));

const decoded = (get: Get) => !!get('decoder_preset') || !!get('decoder_script');
const signed = (get: Get) => get('security_mode') !== 'None';
/** The gateway shows a certificate: to secure the channel, or to sign in. */
const certified = (get: Get) => signed(get) || get('auth_mode') === 'Certificate';
const serialModbus = (get: Get) => get('transport') === 'rtu';
const ownNetwork = (get: Get) => get('network_mode') === 'bridge';
const hostNetwork = (get: Get) => !ownNetwork(get);
const receivesTraps = (get: Get) => Number(get('trap_port')) > 0;
const snmp3 = (get: Get) => get('version') === '3';
const snmpKeys = (get: Get) => snmp3(get) && get('security_level') !== 'noAuthNoPriv';
const snmpCipher = (get: Get) => snmp3(get) && get('security_level') === 'authPriv';

const DRIVER_FIELDS: Record<DriverType, FieldSpec[]> = {
    S7: [
        host('192.168.0.10'),
        number('rack', 0, 7, 0, { pair: true }),
        number('slot', 0, 31, 1, { pair: true }),
        port(102, advanced),
        timeout(100, 60000, 5000),
        choice('connection_type', ['pg', 'op', 'basic'], 'pg', advanced),
        text('local_tsap', { example: '01.00', ...advanced }),
        text('remote_tsap', { example: '02.00', ...advanced }),
    ],
    MODBUS_TCP: [
        { key: 'transport', kind: 'segments', options: ['tcp', 'rtu', 'rtuovertcp'], default: 'tcp' },
        host('192.168.0.20', { when: (get) => !serialModbus(get) }),
        port(502, { when: (get) => !serialModbus(get) }),
        { ...serialPort, when: serialModbus },
        number('slave_id', 0, 255, 1, { range: (get) => (get('transport') === 'tcp' ? [0, 255] : [1, 247]), pair: true }),
        number('baud_rate', 300, 4000000, 19200, { when: serialModbus }),
        choice('parity', ['N', 'E', 'O'], 'N', { when: serialModbus, size: 'one' }),
        choice('stop_bits', [1, 2], (get) => (get('parity') === 'N' ? 2 : 1), { when: serialModbus, size: 'one' }),
        choice('byte_order', ['ABCD', 'CDAB', 'BADC', 'DCBA'], 'ABCD', advanced),
        choice('write_function', ['auto', '6', '16'], 'auto', advanced),
        number('max_registers', 1, 125, 125, { size: 'half', ...advanced }),
        number('max_gap', 0, 125, 10, { size: 'half', ...advanced }),
        timeout(50, 60000, (get) => (serialModbus(get) ? 1000 : 3000)),
    ],
    OPC_UA: [
        text('endpoint', { example: 'opc.tcp://192.168.1.10:4840', required: true, pair: true, size: 'most' }),
        choice('auth_mode', ['Anonymous', 'Username', 'Certificate'], 'Anonymous', security),
        choice('security_mode', ['None', 'Sign', 'SignAndEncrypt', 'Auto'], 'None', security),
        text('username', { required: true, when: (get) => get('auth_mode') === 'Username', ...security }),
        secret('password', { when: (get) => get('auth_mode') === 'Username', ...security }),
        text('cert_file', { example: '/app/certs/client.pem', when: certified, required: (get) => !!get('key_file'), ...security }),
        text('key_file', { example: '/app/certs/client.key', when: certified, required: (get) => !!get('cert_file'), ...security }),
        choice('security_policy', ['Auto', 'Basic256Sha256', 'Aes128_Sha256_RsaOaep', 'Aes256_Sha256_RsaPss', 'Basic256', 'Basic128Rsa15'], 'Auto',
            { when: signed, ...security }),
        text('server_thumbprint', { when: signed, pair: true, ...security }),
        choice('mode', ['subscribe', 'poll'], 'subscribe', advanced),
        timeout(100, 60000, 5000),
    ],
    ETHERNET_IP: [
        host('192.168.1.50'),
        port(44818),
        text('path', { default: '1,0', emptyCounts: true, pair: true, size: 'one' }),
        commands,
        timeout(200, 60000, 3000),
    ],
    BACNET_IP: [
        choice('network_mode', ['host', 'bridge'], 'host'),
        number('local_port', 1, 65535, 47808, { own: hostNetwork }),
        text('bbmd_address', { example: '10.10.0.1', pair: true, place: (get) => (ownNetwork(get) ? undefined : 'advanced') }),
        { key: 'discovery_targets', kind: 'list', example: '10.20.0.15\n10.20.1.0:47808', place: (get) => (ownNetwork(get) ? undefined : 'advanced') },
        flag('cov_enabled', false, { start: true }),
        flag('alarms_enabled', true),
        commands,
        choice('write_priority', [8, 9, 10, 11, 12, 13, 14, 15, 16], 10, { under: 'writes_enabled' }),
        { key: 'device_addresses', kind: 'list', example: '1001=10.20.0.15\n2002=10.20.0.1@5:0a', ...advanced },
        number('device_instance', 0, 4194302, undefined, { size: 'half', required: (get) => !!get('host'), ...advanced }),
        text('host', { example: '10.20.0.15', pair: true, ...advanced }),
        text('broadcast_address', { example: '10.20.255.255', ...advanced }),
        text('local_ip', { own: hostNetwork, ...advanced }),
        number('bbmd_ttl_s', 30, 65535, 600, { unit: 's', size: 'half', when: (get) => !!get('bbmd_address'), ...advanced }),
        number('cov_lifetime_s', 60, 86400, 300, { unit: 's', size: 'half', when: (get) => get('cov_enabled') === true, ...advanced }),
        number('alarm_poll_s', 0, 3600, 30, { unit: 's', size: 'half', when: (get) => get('alarms_enabled') === true, ...advanced }),
        number('discovery_wait_s', 1, 120, 5, { unit: 's', size: 'half', ...advanced }),
        timeout(100, 60000, 3000),
        number('retries', 0, 10, 2, advanced),
        flag('alarm_auto_tags', true, { when: (get) => get('alarms_enabled') === true, ...advanced }),
        flag('trend_recovery', true, advanced),
        number('trend_recovery_h', 1, 168, 72, { unit: 'h', size: 'half', under: 'trend_recovery', ...advanced }),
    ],
    KNX_IP: [
        choice('mode', ['tunnel', 'routing'], 'tunnel', { size: 'wide' }),
        host('192.168.1.10', { when: (get) => get('mode') === 'tunnel' }),
        port(3671, { when: (get) => get('mode') === 'tunnel' }),
        text('individual_address', { default: '15.15.250', when: (get) => get('mode') === 'routing' }),
        text('multicast_group', { default: '224.0.23.12', when: (get) => get('mode') === 'routing' }),
        commands,
        number('telegrams_per_s', 1, 50, 20, { size: 'half', ...advanced }),
        choice('network_mode', ['host', 'bridge'], 'host', advanced),
        text('local_ip', advanced),
        flag('route_back', false, { when: (get) => get('mode') === 'tunnel', ...advanced }),
        flag('read_on_start', true, advanced),
        flag('monitor', true, advanced),
    ],
    MBUS: [
        choice('transport', ['tcp', 'serial'], 'tcp'),
        choice('baud', [300, 600, 1200, 2400, 4800, 9600, 19200, 38400], 2400, { size: 'one' }),
        host('192.168.1.30', { when: (get) => get('transport') === 'tcp' }),
        port(10001, { when: (get) => get('transport') === 'tcp' }),
        serialPort,
        timeout(100, 10000, (get) => Math.max(1000, Math.floor(330000 / Number(get('baud'))) + 550)),
        { key: 'time_zone', ...zone },
    ],
    WMBUS: [
        choice('transport', ['serial', 'tcp'], 'serial'),
        choice('mode', ['T1', 'C1', 'S1'], 'T1'),
        host('192.168.1.60', { when: (get) => get('transport') === 'tcp' }),
        port(undefined, { when: (get) => get('transport') === 'tcp', required: true, example: '4001' }),
        { ...serialPort, start: '/dev/ttyUSB0' },
        number('baud', 1200, 921600, 57600, { size: 'half', ...advanced }),
        number('max_meters', 1, 10000, 500, { size: 'half', ...advanced }),
        { key: 'time_zone', ...zone },
    ],
    IEC_104: [
        host('10.0.0.5'),
        port(2404),
        number('common_address', 1, 65534, 1),
        commands,
        flag('select_before_operate', true, { under: 'writes_enabled' }),
        number('command_timeout_s', 1, 120, 10, { unit: 's', size: 'half', under: 'writes_enabled' }),
        number('originator', 0, 255, 0, { size: 'half', under: 'writes_enabled' }),
        text('backup_host', { example: '10.0.1.5', address: true, ...advanced }),
        number('backup_port', 1, 65535, (get) => Number(get('port')), advanced),
        { key: 'time_zone', ...zone },
        number('gi_interval_s', 0, 86400, 900, { unit: 's', size: 'half', ...advanced }),
        number('ci_interval_s', 0, 86400, 900, { unit: 's', size: 'half', ...advanced }),
        number('t0_s', 1, 255, 30, { unit: 's', ...advanced }),
        number('t1_s', 1, 255, 15, { unit: 's', ...advanced }),
        number('t2_s', 1, 255, 10, { unit: 's', ...advanced }),
        number('t3_s', 1, 172800, 20, { unit: 's', ...advanced }),
        number('k', 1, 32767, 12, { size: 'half', ...advanced }),
        number('w', 1, 32767, (get) => Math.min(8, Math.max(1, Math.floor((Number(get('k')) * 2) / 3))), { size: 'half', ...advanced }),
        flag('clock_sync', false, advanced),
    ],
    DNP3: [
        host('10.0.0.6'),
        port(20000),
        number('master_address', 0, 65519, 1, { size: 'half' }),
        number('outstation_address', 0, 65519, 10, { size: 'half', pair: true }),
        commands,
        flag('select_before_operate', true, { under: 'writes_enabled' }),
        number('pulse_ms', 1, 3600000, 1000, { unit: 'ms', size: 'half', under: 'writes_enabled' }),
        number('event_poll_s', 0, 86400, 5, { unit: 's', size: 'half', ...advanced }),
        number('integrity_interval_s', 0, 604800, 3600, { unit: 's', size: 'half', ...advanced }),
        number('response_timeout_s', 1, 120, 5, { unit: 's', size: 'half', ...advanced }),
        choice('time_sync', ['lan', 'nonlan', 'none'], 'lan', advanced),
        flag('unsolicited', true, advanced),
    ],
    MQTT: [
        host('mqtt.example.com', { required: (get) => !!get('username') || !!get('password') || encrypted(get) }),
        mqttPort,
        text('username', { required: (get) => !!get('password'), ...security }),
        secret('password', security),
        ...tls,
        text('time_path', { example: 'ts', when: (get) => !decoded(get), place: 'message' }),
        text('quality_path', { example: 'data.q', when: (get) => !decoded(get), place: 'message' }),
        text('quality_good', { default: 'good', when: (get) => !decoded(get) && !!get('quality_path'), place: 'message' }),
        flag('alarms_on_history', false, { when: decoded, place: 'message' }),
        text('write_topic_suffix', { default: '/set', emptyCounts: true, ...advanced }),
        text('client_id', advanced),
        flag('write_retained', false, advanced),
    ],
    REDIS: [
        host('192.168.0.30'),
        port(6379),
        number('db', 0, 2147483647, 0),
        text('username', security),
        secret('password', { required: (get) => !!get('username'), ...security }),
        ...tls,
    ],
    LORAWAN: [
        { key: 'server_type', kind: 'segments', options: ['ttn_v3', 'chirpstack'], default: 'ttn_v3' },
        host('', { example: (get) => (get('server_type') === 'chirpstack' ? '192.168.0.40' : 'eu1.cloud.thethings.network') }),
        mqttPort,
        text('application_id', {
            required: true, size: 'wide', name: (get) => `application_id_${String(get('server_type'))}`,
            example: (get) => (get('server_type') === 'chirpstack' ? '17c82e96-be03-4f38-aef3-f83d48582d97' : 'my-app'),
        }),
        text('username', { example: (get) => (get('server_type') === 'chirpstack' ? '' : 'my-app@ttn'), ...security }),
        secret('password', { name: (get) => (get('server_type') === 'chirpstack' ? 'password' : 'api_key'), ...security }),
        ...tls,
    ],
    SNMP: [
        host('192.168.1.40'),
        port(161),
        choice('version', ['1', '2c', '3'], '2c'),
        text('community', { default: 'public', when: (get) => !snmp3(get) }),
        text('username', { required: true, when: snmp3 }),
        choice('security_level', ['noAuthNoPriv', 'authNoPriv', 'authPriv'],
            (get) => (get('priv_passphrase') ? 'authPriv' : get('auth_passphrase') ? 'authNoPriv' : 'noAuthNoPriv'),
            { start: 'authPriv', when: snmp3, size: 'wide' }),
        choice('auth_protocol', ['MD5', 'SHA', 'SHA224', 'SHA256', 'SHA384', 'SHA512'], 'SHA', { when: snmpKeys }),
        secret('auth_passphrase', { required: true, when: snmpKeys }),
        choice('priv_protocol', ['DES', 'AES', 'AES192', 'AES256', 'AES192C', 'AES256C'], 'AES', { when: snmpCipher }),
        secret('priv_passphrase', { required: true, when: snmpCipher }),
        commands,
        text('write_community', { when: (get) => !snmp3(get), under: 'writes_enabled' }),
        timeout(100, 30000, 2000),
        number('retries', 0, 5, 1, advanced),
        number('max_oids', 1, 100, 30, { size: 'half', ...advanced }),
        number('max_repetitions', 1, 100, 20, { size: 'half', ...advanced }),
        text('context_name', { when: snmp3, ...advanced }),
        number('trap_port', 0, 65535, undefined, { size: 'half', example: '1162', own: receivesTraps, ...advanced }),
        text('trap_community', { when: receivesTraps, ...advanced }),
        { key: 'trap_sources', kind: 'list', example: '192.168.1.40\n10.1.0.0/16', when: receivesTraps, ...advanced },
        flag('standard_traps', true, { when: receivesTraps, ...advanced }),
    ],
};

/** Every driver has these. */
const COMMON: FieldSpec[] = [
    number('stale_after_s', 0, 2592000, undefined, { unit: 's', size: 'half', ...advanced }),
    flag('simulation', false, advanced),
];
/** A radio meter that goes silent says nothing: without a limit its last value stays good forever. */
const STALE_START: Partial<Record<DriverType, number>> = { WMBUS: 900 };

const ALL = Object.fromEntries(Object.entries(DRIVER_FIELDS).map(([driver, fields]) => [
    driver, [...fields, ...COMMON.map((f) => (f.key === 'stale_after_s' ? { ...f, start: STALE_START[driver as DriverType] } : f))],
])) as Record<DriverType, FieldSpec[]>;

export const driverFields = (driver: string): FieldSpec[] => ALL[driver as DriverType] ?? [];
