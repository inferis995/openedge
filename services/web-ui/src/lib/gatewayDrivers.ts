import type { Gateway } from '@/types';
import { telecontrolSummary } from '@/lib/telecontrolConfig';

export type DriverType = Gateway['driver_type'];

/**
 * How a gateway's points are found without typing them: the panel that
 * scans the network or the bus (BACnet, KNX, M-Bus…), the OPC UA browser on
 * the tags page, the LoRaWAN device list. Null when there is none: the
 * points are added by hand or imported from a sheet.
 */
export type DiscoveryKind =
    | 'bacnet' | 'knx' | 'mbus' | 'snmp' | 'enip' | 'wmbus' | 'telecontrol' | 'sunspec' | 'lorawan' | 'opcua';

export interface DriverInfo {
    type: DriverType;
    /** The protocol's own name: not translated. */
    label: string;
    /** Families the wizard groups drivers by. */
    family: 'plc' | 'building' | 'meter' | 'iot' | 'telecontrol' | 'it';
    /**
     * Whether "Prova connessione" can reach the device from the server:
     * the API opens a TCP connection for S7 and Modbus TCP and an OPC UA
     * session; for the others it can only say what is configured.
     */
    test: boolean;
    discovery?: DiscoveryKind;
}

/** Every driver, in the order the gateway form lists them. */
export const DRIVERS: DriverInfo[] = [
    { type: 'S7', label: 'Siemens S7', family: 'plc', test: true },
    { type: 'MODBUS_TCP', label: 'Modbus TCP / RTU', family: 'plc', test: true, discovery: 'sunspec' },
    { type: 'OPC_UA', label: 'OPC UA', family: 'plc', test: true, discovery: 'opcua' },
    { type: 'ETHERNET_IP', label: 'EtherNet/IP (CIP, Logix)', family: 'plc', test: false, discovery: 'enip' },
    { type: 'MQTT', label: 'MQTT', family: 'iot', test: false },
    { type: 'LORAWAN', label: 'LoRaWAN (TTN / ChirpStack)', family: 'iot', test: false, discovery: 'lorawan' },
    { type: 'BACNET_IP', label: 'BACnet/IP', family: 'building', test: false, discovery: 'bacnet' },
    { type: 'KNX_IP', label: 'KNX/IP', family: 'building', test: false, discovery: 'knx' },
    { type: 'MBUS', label: 'M-Bus', family: 'meter', test: false, discovery: 'mbus' },
    { type: 'WMBUS', label: 'Wireless M-Bus', family: 'meter', test: false, discovery: 'wmbus' },
    { type: 'SNMP', label: 'SNMP', family: 'it', test: false, discovery: 'snmp' },
    { type: 'IEC_104', label: 'IEC 60870-5-104', family: 'telecontrol', test: false, discovery: 'telecontrol' },
    { type: 'DNP3', label: 'DNP3 (TCP)', family: 'telecontrol', test: false, discovery: 'telecontrol' },
];

export const driverInfo = (type: string): DriverInfo | undefined => DRIVERS.find((d) => d.type === type);

export const driverLabel = (type: string): string => driverInfo(type)?.label ?? type;

/**
 * The scan a gateway offers, if any. SunSpec (inverters, meters on Modbus)
 * belongs to the renewables module and is offered only where it is on; the
 * OPC UA browser lives on the tags page, not in a panel.
 */
export function discoveryFor(type: string, opts: { renewables?: boolean } = {}): Exclude<DiscoveryKind, 'opcua'> | null {
    const d = driverInfo(type)?.discovery;
    if (!d || d === 'opcua') return null;
    if (d === 'sunspec' && !opts.renewables) return null;
    return d;
}

const num = (v: unknown, fb: number) => (typeof v === 'number' ? v : fb);
const str = (v: unknown, fb = '—') => (typeof v === 'string' && v ? v : fb);

/**
 * Where the gateway connects, in one line: address, port, the protocol's
 * own parameters. Untranslated technical text, plus the two phrases a
 * caller passes already translated.
 */
export function gatewayConfigSummary(
    gw: Pick<Gateway, 'driver_type' | 'connection_config'>,
    words: { noEndpoint: string; internalBroker: string; modbus: (port: number, slave: number) => string },
): string {
    const c = gw.connection_config ?? {};
    switch (gw.driver_type) {
        case 'S7':
            return `${str(c.ip_address)} · Rack ${num(c.rack, 0)}, Slot ${num(c.slot, 0)}`;
        case 'MODBUS_TCP':
            if (c.transport === 'rtu') return `${str(c.device)} · RTU · slave ${num(c.slave_id, 1)}`;
            return `${str(c.ip_address)} · ${words.modbus(num(c.port, 502), num(c.slave_id, 1))}`;
        case 'OPC_UA':
            return str(c.endpoint, words.noEndpoint);
        case 'MQTT':
            return typeof c.broker_host === 'string' && c.broker_host ? `${c.broker_host}:${num(c.broker_port, 1883)}` : words.internalBroker;
        case 'LORAWAN':
            return `${str(c.server_type, 'ttn_v3')} · ${str(c.server_host)}`;
        case 'BACNET_IP':
            return `UDP ${num(c.local_port, 47808)}${c.bbmd_address ? ` · BBMD ${String(c.bbmd_address)}` : ''}${c.cov_enabled ? ' · COV' : ''}`;
        case 'KNX_IP':
            return c.mode === 'routing' ? 'routing 224.0.23.12' : `tunnel ${str(c.gateway_ip)}:${num(c.gateway_port, 3671)}`;
        case 'MBUS':
            return c.transport === 'serial'
                ? `${str(c.device)} · ${num(c.baud, 2400)} baud`
                : `${str(c.host)}:${num(c.port, 10001)} · ${num(c.baud, 2400)} baud`;
        case 'SNMP':
            return `${str(c.host)}:${num(c.port, 161)} · v${str(c.version, '2c')}${c.trap_port ? ` · traps ${num(c.trap_port, 162)}` : ''}`;
        case 'ETHERNET_IP':
            return `${str(c.host)}:${num(c.port, 44818)} · path ${str(c.path, '1,0')}`;
        case 'WMBUS':
            return `${c.transport === 'tcp' ? `${str(c.host)}:${num(c.port, 0)}` : str(c.device)} · ${str(c.mode, 'T1')}`;
        case 'IEC_104':
        case 'DNP3':
            return telecontrolSummary(gw.driver_type, c);
        default:
            return '—';
    }
}

/** Drivers that poll on a cycle (the others are pushed to, or listen). */
export const isPolled = (type: string) => !['MQTT', 'LORAWAN', 'KNX_IP', 'WMBUS'].includes(type);

/** A scan cycle as text: 1000 → "1s", 250 → "250ms". */
export const formatScanRate = (ms: number) => (ms >= 1000 ? `${ms / 1000}s` : `${ms}ms`);
