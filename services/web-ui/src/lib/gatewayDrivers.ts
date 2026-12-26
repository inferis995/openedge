import type { Gateway } from '@/types';
import i18n from '@/i18n';
import { telecontrolConnection } from '@/lib/telecontrolConfig';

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

/** Every driver, in the order the gateway form lists them. The one map of their names. */
export const DRIVERS: DriverInfo[] = [
    { type: 'S7', label: 'Siemens S7', family: 'plc', test: true },
    { type: 'MODBUS_TCP', label: 'Modbus TCP/RTU', family: 'plc', test: true, discovery: 'sunspec' },
    { type: 'OPC_UA', label: 'OPC UA', family: 'plc', test: true, discovery: 'opcua' },
    { type: 'ETHERNET_IP', label: 'EtherNet/IP', family: 'plc', test: false, discovery: 'enip' },
    { type: 'BACNET_IP', label: 'BACnet/IP', family: 'building', test: false, discovery: 'bacnet' },
    { type: 'KNX_IP', label: 'KNX/IP', family: 'building', test: false, discovery: 'knx' },
    { type: 'MBUS', label: 'M-Bus', family: 'meter', test: false, discovery: 'mbus' },
    { type: 'WMBUS', label: 'Wireless M-Bus', family: 'meter', test: false, discovery: 'wmbus' },
    { type: 'IEC_104', label: 'IEC 60870-5-104', family: 'telecontrol', test: false, discovery: 'telecontrol' },
    { type: 'DNP3', label: 'DNP3', family: 'telecontrol', test: false, discovery: 'telecontrol' },
    { type: 'MQTT', label: 'MQTT', family: 'iot', test: false },
    { type: 'LORAWAN', label: 'LoRaWAN', family: 'iot', test: false, discovery: 'lorawan' },
    { type: 'SNMP', label: 'SNMP', family: 'it', test: false, discovery: 'snmp' },
];

const FAMILIES: DriverInfo['family'][] = ['plc', 'building', 'meter', 'telecontrol', 'iot', 'it'];
/** The drivers by family, as the pickers show them. */
export const DRIVER_GROUPS = FAMILIES.map((family) => ({ family, drivers: DRIVERS.filter((d) => d.family === family) }));

export const driverInfo = (type: string): DriverInfo | undefined => DRIVERS.find((d) => d.type === type);

/** The platform's own gateway of an area's calculated tags: no device, not in the form. */
export const isCalculated = (type: string) => type === 'CALCULATED';

export const driverLabel = (type: string): string =>
    driverInfo(type)?.label ?? (isCalculated(type) ? i18n.t('gatewaysPage.driver_calculated') : type);

/** The name to show: the server calls every calculated gateway "calculated". */
export const gatewayName = (gw: Pick<Gateway, 'name' | 'driver_type'>): string =>
    isCalculated(gw.driver_type) && gw.name === 'calculated' ? i18n.t('gatewaysPage.calculated_name') : gw.name;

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
const str = (v: unknown, fb = '–') => (typeof v === 'string' && v ? v : fb);

/**
 * Where a gateway connects: the address, copied as it is, and the protocol's
 * own parameters next to it. The address is null where there is none to show
 * (no endpoint yet, OpenEdge's own broker): the caller says it in words.
 */
export function gatewayConnection(gw: Pick<Gateway, 'driver_type' | 'connection_config'>): { address: string | null; detail: string } {
    const c = gw.connection_config ?? {};
    switch (gw.driver_type) {
        case 'S7':
            return { address: str(c.ip_address), detail: `rack ${num(c.rack, 0)}, slot ${num(c.slot, 0)}` };
        case 'MODBUS_TCP':
            if (c.transport === 'rtu') return { address: str(c.device), detail: `RTU, ${num(c.baud_rate, 9600)} baud, slave ${num(c.slave_id, 1)}` };
            return {
                address: `${str(c.ip_address)}:${num(c.port, 502)}`,
                detail: `${c.transport === 'rtuovertcp' ? 'RTU over TCP, ' : ''}slave ${num(c.slave_id, 1)}`,
            };
        case 'OPC_UA':
            return { address: typeof c.endpoint === 'string' && c.endpoint ? c.endpoint : null, detail: '' };
        case 'MQTT':
            return { address: typeof c.broker_host === 'string' && c.broker_host ? `${c.broker_host}:${num(c.broker_port, 1883)}` : null, detail: '' };
        case 'LORAWAN':
            return { address: str(c.server_host), detail: c.server_type === 'chirpstack' ? 'ChirpStack v4' : 'The Things Network v3' };
        case 'BACNET_IP':
            return {
                address: `UDP ${num(c.local_port, 47808)}`,
                detail: [c.bbmd_address && `BBMD ${String(c.bbmd_address)}`, c.cov_enabled && 'COV'].filter(Boolean).join(', '),
            };
        case 'KNX_IP':
            return c.mode === 'routing'
                ? { address: '224.0.23.12', detail: 'routing' }
                : { address: `${str(c.gateway_ip)}:${num(c.gateway_port, 3671)}`, detail: 'tunnelling' };
        case 'MBUS':
            return {
                address: c.transport === 'serial' ? str(c.device) : `${str(c.host)}:${num(c.port, 10001)}`,
                detail: `${num(c.baud, 2400)} baud`,
            };
        case 'SNMP':
            return { address: `${str(c.host)}:${num(c.port, 161)}`, detail: `v${str(c.version, '2c')}${c.trap_port ? `, trap ${num(c.trap_port, 162)}` : ''}` };
        case 'ETHERNET_IP':
            return { address: `${str(c.host)}:${num(c.port, 44818)}`, detail: c.path === '' ? '' : `path ${str(c.path, '1,0')}` };
        case 'WMBUS':
            return { address: c.transport === 'tcp' ? `${str(c.host)}:${num(c.port, 0)}` : str(c.device), detail: str(c.mode, 'T1') };
        case 'IEC_104':
        case 'DNP3':
            return telecontrolConnection(gw.driver_type, c);
        default:
            return { address: null, detail: '' };
    }
}

/**
 * Drivers that read on the gateway's scan cycle. The others are pushed to or
 * listen; IEC 104 and DNP3 have their own interrogation intervals.
 */
export const isPolled = (type: string) => ['S7', 'MODBUS_TCP', 'OPC_UA', 'ETHERNET_IP', 'BACNET_IP', 'MBUS', 'SNMP'].includes(type);

/** A scan cycle as text: 1000 is "1 s", 250 is "250 ms". */
export const formatScanRate = (ms: number) =>
    ms >= 1000 ? `${(ms / 1000).toLocaleString(i18n.language, { maximumFractionDigits: 2 })} s` : `${ms} ms`;
