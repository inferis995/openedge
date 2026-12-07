import { cleanBacnetConfig, defaultBacnetConfig } from '@/lib/bacnetConfig';
import { cleanKnxConfig, defaultKnxConfig } from '@/lib/knxConfig';
import { cleanMbusConfig, defaultMbusConfig } from '@/lib/mbusConfig';
import { cleanSnmpConfig, defaultSnmpConfig } from '@/lib/snmpConfig';
import { cleanEnipConfig, defaultEnipConfig } from '@/lib/enipConfig';
import { cleanWmbusConfig, defaultWmbusConfig } from '@/lib/wmbusConfig';
import { cleanTelecontrolConfig, defaultTelecontrolConfig } from '@/lib/telecontrolConfig';
import type { DriverType } from '@/lib/gatewayDrivers';

// The connection of a gateway created by the new-plant wizard: its defaults,
// what the API takes, and when it is complete enough to save.

export type ConnectionConfig = Record<string, unknown>;

/** A new gateway's connection, as the gateway form would start it. */
export function defaultConnection(driver: DriverType): ConnectionConfig {
    switch (driver) {
        case 'S7': return { ip_address: '', rack: 0, slot: 1 };
        case 'MODBUS_TCP': return { transport: 'tcp', ip_address: '', port: 502, slave_id: 1 };
        case 'OPC_UA': return { endpoint: '', security_mode: 'None', security_policy: 'Auto', auth_mode: 'Anonymous' };
        case 'MQTT': return { broker_host: '', broker_port: 1883, broker_tls: false };
        case 'LORAWAN': return { server_type: 'ttn_v3', server_host: '', server_port: 1883, tls_enabled: false, application_id: '', username: '', password: '' };
        case 'BACNET_IP': return defaultBacnetConfig();
        case 'KNX_IP': return defaultKnxConfig();
        case 'MBUS': return defaultMbusConfig();
        case 'SNMP': return defaultSnmpConfig();
        case 'ETHERNET_IP': return defaultEnipConfig();
        case 'WMBUS': return defaultWmbusConfig();
        case 'IEC_104': case 'DNP3': return defaultTelecontrolConfig(driver);
        default: return {};
    }
}

/** The connection as the API takes it. */
export function cleanConnection(driver: DriverType, c: ConnectionConfig): ConnectionConfig {
    switch (driver) {
        case 'BACNET_IP': return cleanBacnetConfig(c);
        case 'KNX_IP': return cleanKnxConfig(c);
        case 'MBUS': return cleanMbusConfig(c);
        case 'SNMP': return cleanSnmpConfig(c);
        case 'ETHERNET_IP': return cleanEnipConfig(c);
        case 'WMBUS': return cleanWmbusConfig(c);
        case 'IEC_104': case 'DNP3': return cleanTelecontrolConfig(c);
        case 'S7': case 'MODBUS_TCP': return { ...c, ip_address: String(c.ip_address ?? '').trim() };
        case 'OPC_UA': return { ...c, endpoint: String(c.endpoint ?? '').trim() };
        default: return c;
    }
}

/** What the API needs before it saves: an address where there is one to give. */
export function connectionReady(driver: DriverType, c: ConnectionConfig): boolean {
    switch (driver) {
        case 'S7': case 'MODBUS_TCP': return String(c.ip_address ?? '').trim() !== '';
        case 'OPC_UA': return String(c.endpoint ?? '').trim() !== '';
        case 'LORAWAN': return String(c.server_host ?? '').trim() !== '' && String(c.application_id ?? '').trim() !== '';
        default: return true;
    }
}

