import { describe, expect, it } from 'vitest';
import en from '@/i18n/locales/en/gateway-fields.json';
import it_ from '@/i18n/locales/it/gateway-fields.json';
import { changed, cleanConnection, connectionForForm, connectionProblems, copyConnection, fieldNamed, newConnection, ownFields } from './gatewayConfig';
import { driverFields, type Connection, type DriverType } from './gatewayFields';
import { DRIVERS } from './gatewayDrivers';

const COMMON = { stale_after_s: 60, simulation: false };

/** For each driver a connection with much of it set, as the API gives it back. */
const SAVED: Record<DriverType, Connection> = {
    S7: { host: '10.0.0.1', rack: 0, slot: 2, port: 102, timeout_ms: 3000, connection_type: 'op', backup: { host: '10.0.0.2', slot: 3 } },
    MODBUS_TCP: { transport: 'rtu', device: '/dev/ttyS1', slave_id: 7, baud_rate: 9600, parity: 'E', stop_bits: 1, byte_order: 'CDAB', write_function: '16', max_registers: 60, max_gap: 0 },
    OPC_UA: { endpoint: 'opc.tcp://10.0.0.3:4840', auth_mode: 'Username', security_mode: 'SignAndEncrypt', username: 'oe', password: '********', cert_file: '/app/certs/client.pem', key_file: '/app/certs/client.key', security_policy: 'Basic256Sha256', mode: 'poll' },
    ETHERNET_IP: { host: '10.0.0.4', port: 44818, path: '', writes_enabled: true },
    BACNET_IP: { network_mode: 'bridge', local_port: 47808, discovery_targets: ['10.0.0.5', '10.0.1.0:47808'], device_addresses: ['1001=10.0.0.5'], cov_enabled: true, writes_enabled: true, write_priority: 12, trend_recovery: false },
    KNX_IP: { mode: 'tunnel', host: '10.0.0.6', port: 3671, telegrams_per_s: 50, read_on_start: false },
    MBUS: { transport: 'tcp', host: '10.0.0.7', port: 10001, baud: 9600, time_zone: 'Europe/Rome' },
    WMBUS: { transport: 'serial', device: '/dev/ttyUSB0', mode: 'C1', stale_after_s: 900 },
    IEC_104: { host: '10.0.0.8', port: 2404, common_address: 12, writes_enabled: true, select_before_operate: false, backup_host: '10.0.0.9' },
    DNP3: { host: '10.0.0.10', port: 20000, master_address: 1, outstation_address: 4, time_sync: 'none' },
    MQTT: { host: 'broker', port: 8883, tls: true, tls_ca: '-----BEGIN CERTIFICATE-----', username: 'u', password: '********', time_path: 'ts', quality_path: 'q', quality_good: 'ok', write_topic_suffix: '', write_retained: true, decoder_state: { x: 1 } },
    REDIS: { host: '10.0.0.11', port: 6379, db: 2 },
    LORAWAN: { server_type: 'chirpstack', host: '10.0.0.12', port: 1883, application_id: 'a1', username: 'u', password: '********' },
    SNMP: { host: 'ups', port: 161, version: '3', username: 'ops', security_level: 'authPriv', auth_protocol: 'SHA256', auth_passphrase: '********', priv_protocol: 'AES', priv_passphrase: '********', trap_port: 1162, trap_community: 'c', trap_sources: ['10.1.0.0/16'], trap_alarms: [{ trap: 'x' }] },
};

describe("a gateway's connection", () => {
    it.each(Object.entries(SAVED) as [DriverType, Connection][])('%s goes to the form and back as it was', (driver, saved) => {
        const whole = { ...COMMON, ...saved };
        const form = connectionForForm(driver, whole);
        expect(connectionProblems(driver, form)).toEqual({});
        expect(cleanConnection(driver, form)).toEqual(whole);
    });

    it('has every driver in the list, with a name for each setting in both languages', () => {
        expect(DRIVERS.map((d) => d.type).sort()).toEqual(Object.keys(SAVED).sort());
        for (const locale of [en, it_]) {
            const texts = locale.gatewayFields as unknown as Record<string, Record<string, string>>;
            const has = (driver: string, key: string) => !!(texts[driver]?.[key] ?? texts.common[key]);
            for (const { type } of DRIVERS) {
                for (const f of driverFields(type)) {
                    const names = f.name ? ['ttn_v3', 'chirpstack'].map((s) => f.name?.((k) => (k === 'server_type' ? s : undefined)) ?? '') : [f.key];
                    for (const n of names) expect(has(type, n), `${type}.${n}`).toBe(true);
                }
            }
        }
    });

    it('starts a new one ready but for what only the person knows', () => {
        expect(cleanConnection('S7', newConnection('S7'))).toEqual({ rack: 0, slot: 1 });
        expect(connectionProblems('S7', newConnection('S7'))).toEqual({ host: 'required' });
        expect(cleanConnection('WMBUS', newConnection('WMBUS'))).toMatchObject({ stale_after_s: 900, device: '/dev/ttyUSB0' });
        // Without a host an MQTT gateway listens on the platform's own broker.
        expect(connectionProblems('MQTT', newConnection('MQTT'))).toEqual({});
    });

    it('saves only what counts with the choices made', () => {
        expect(cleanConnection('MODBUS_TCP', { transport: 'tcp', host: ' 10.0.0.9 ', port: '502', device: '/dev/ttyS0', parity: 'N', max_gap: '' }))
            .toEqual({ transport: 'tcp', host: '10.0.0.9', port: 502 });
        expect(cleanConnection('SNMP', { host: 'ups', version: '2c', community: 'public', username: 'ops', trap_port: 0, trap_community: 'x' }))
            .toEqual({ host: 'ups', version: '2c', community: 'public', trap_port: 0 });
        expect(cleanConnection('KNX_IP', { mode: 'routing', host: '10.0.0.1', port: 3671 })).toEqual({ mode: 'routing' });
        expect(cleanConnection('BACNET_IP', { discovery_targets: '10.0.0.5\n 10.0.1.0:47808 ,' })).toEqual({ discovery_targets: ['10.0.0.5', '10.0.1.0:47808'] });
        expect(cleanConnection('S7', { host: 'a', backup: { host: ' ' } })).toEqual({ host: 'a' });
    });

    it('keeps the settings of a switch that is off', () => {
        const off: [DriverType, Connection][] = [
            ['IEC_104', { host: 'a', writes_enabled: false, select_before_operate: false, command_timeout_s: 30 }],
            ['DNP3', { host: 'a', writes_enabled: false, select_before_operate: false, pulse_ms: 200 }],
            ['BACNET_IP', { writes_enabled: false, write_priority: 12, trend_recovery: false, trend_recovery_h: 24 }],
            ['SNMP', { host: 'a', version: '2c', writes_enabled: false, write_community: '********' }],
        ];
        for (const [driver, c] of off) expect(cleanConnection(driver, connectionForForm(driver, c)), driver).toEqual(c);
        // Not one the server would refuse, on a field that is not in sight.
        expect(cleanConnection('IEC_104', { host: 'a', writes_enabled: false, command_timeout_s: 999 })).toEqual({ host: 'a', writes_enabled: false });
        // Nor the certificates of a connection that is not encrypted: the server refuses them.
        expect(cleanConnection('REDIS', { host: 'a', tls: false, tls_ca: 'x', tls_insecure: true, tls_cert: 'y' })).toEqual({ host: 'a', tls: false });
    });

    it('reads the two ways to write a setting', () => {
        const spare = { host: 'b', slot: 3 };
        expect(connectionForForm('ETHERNET_IP', { host: 'a', slot: 2, backup: spare })).toEqual({ host: 'a', path: '1,2', backup: { host: 'b', path: '1,3' } });
        expect(spare).toEqual({ host: 'b', slot: 3 });
        // A spare without a path takes the first one's.
        expect(connectionForForm('ETHERNET_IP', { host: 'a', backup: { host: 'b' } })).toEqual({ host: 'a', path: '1,0', backup: { host: 'b' } });
        expect(connectionForForm('BACNET_IP', { device_addresses: { 7: '10.0.0.7' } }).device_addresses).toBe('7=10.0.0.7');
    });

    it.each<[DriverType, Connection, Connection]>([
        ['SNMP', { host: 'ups', version: 3, username: 'ops', security_level: 'authpriv', auth_passphrase: '********', priv_passphrase: '********' }, { version: '3', security_level: 'authPriv' }],
        ['SNMP', { host: 'ups', version: 'v3', username: 'ops' }, { version: '3' }],
        ['MODBUS_TCP', { transport: 'RTU', device: '/dev/ttyS1', baud_rate: 9600, stop_bits: '1' }, { transport: 'rtu', stop_bits: 1 }],
        ['BACNET_IP', { writes_enabled: 'true', write_priority: '12', cov_enabled: 'True', cov_lifetime_s: 600, trend_recovery: 'false' }, { writes_enabled: true, write_priority: 12, cov_enabled: true, trend_recovery: false }],
    ])('recognises a choice of %s written another way, and loses nothing', (driver, saved, spelled) => {
        const form = connectionForForm(driver, saved);
        expect(connectionProblems(driver, form)).toEqual({});
        expect(cleanConnection(driver, form)).toEqual({ ...saved, ...spelled });
    });

    it('says what is wrong with each field', () => {
        expect(connectionProblems('KNX_IP', { host: '10.0.0.1:3671', telegrams_per_s: 60 })).toEqual({ host: 'address', telegrams_per_s: [1, 50] });
        expect(connectionProblems('MBUS', { host: 'a', time_zone: 'Marte/Base' })).toEqual({ time_zone: 'zone' });
        expect(connectionProblems('S7', { host: 'a', backup: {} })).toEqual({ 'backup.host': 'required' });
        expect(connectionProblems('S7', { host: 'a', backup: { host: 'b', slot: 99 } })).toEqual({ 'backup.slot': [0, 31] });
        // Generated values reach no device.
        expect(connectionProblems('S7', { simulation: true })).toEqual({});
    });

    it("finds the field the server's answer names", () => {
        const c = { host: 'a', backup: { host: 'b' } };
        expect(fieldNamed('S7', c, 'the address (host) is missing')).toBe('host');
        expect(fieldNamed('S7', c, 'timeout_ms must be a number from 100 to 60000')).toBe('timeout_ms');
        expect(fieldNamed('S7', c, 'backup: slot must be a number from 0 to 31')).toBe('backup.slot');
        expect(fieldNamed('S7', c, 'Access denied')).toBeNull();
        expect(fieldNamed('S7', c, 'S7 has no setting dbg; it has host, port, rack, slot')).toBeNull();
        expect(fieldNamed('S7', c, 'tag P02 speed: the address (host) of another tag')).toBeNull();
    });

    it('copies to another device only what changes', () => {
        const saved = { ...SAVED.S7, password: '********' };
        expect(copyConnection('S7', saved, connectionForForm('S7', saved))).toBeNull();
        // The same device, with the port it had anyway written out: its spare stays.
        const plain = { host: 'a', backup: { host: 'b' } };
        expect(copyConnection('S7', plain, { ...plain, host: 'a ', port: 102 })).toBeNull();
        // The spare device is the original's.
        expect(copyConnection('S7', saved, { ...connectionForForm('S7', saved), host: '10.0.0.20', port: '' })).toEqual({ host: '10.0.0.20', port: null, backup: null });
        const controller = { host: 'a', slot: 2 };
        expect(copyConnection('ETHERNET_IP', controller, { ...connectionForForm('ETHERNET_IP', controller), path: '1,3' })).toEqual({ path: '1,3', slot: null });
        expect(copyConnection('IEC_104', SAVED.IEC_104, { ...SAVED.IEC_104, host: 'b' })).toEqual({ host: 'b', backup_host: null });
    });

    it('gives a copy a port of its own, where two gateways on a machine cannot share it', () => {
        const own = (driver: DriverType, c: Connection) => ownFields(driver, c).map((f) => f.key);
        expect(own('BACNET_IP', {})).toEqual(['local_port', 'local_ip']);
        expect(own('BACNET_IP', { network_mode: 'Bridge' })).toEqual([]);
        expect(own('SNMP', { host: 'a' })).toEqual([]);
        expect(own('SNMP', { host: 'a', trap_port: 1162 })).toEqual(['trap_port']);
        expect(own('S7', SAVED.S7)).toEqual([]);

        const saved = { host: 'a', device_instance: 7, local_port: 47808, backup: { host: 'b' } };
        // The device is the same: its spare too.
        expect(copyConnection('BACNET_IP', saved, { ...connectionForForm('BACNET_IP', saved), local_port: 47809 })).toEqual({ local_port: 47809 });
        // The port everyone starts from, written out, is still the original's.
        expect(changed(ownFields('BACNET_IP', {}), 'BACNET_IP', {}, { local_port: 47808 })).toBe(false);
    });
});
