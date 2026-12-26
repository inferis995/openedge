import type { Gateway } from '@/types';
import i18n from '@/i18n';
import { fieldsInUse, reader } from '@/lib/gatewayConfig';
import type { DriverType } from '@/lib/gatewayFields';

export type { DriverType };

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
     * Whether "Prova connessione" can say something from the server: what goes
     * over TCP. The others are left to the driver and its diagnostics.
     */
    test: boolean;
    discovery?: DiscoveryKind;
}

/** Every driver, in the order the gateway form lists them. The one map of their names. */
export const DRIVERS: DriverInfo[] = [
    { type: 'S7', label: 'Siemens S7', family: 'plc', test: true },
    { type: 'MODBUS_TCP', label: 'Modbus TCP/RTU', family: 'plc', test: true, discovery: 'sunspec' },
    { type: 'OPC_UA', label: 'OPC UA', family: 'plc', test: true, discovery: 'opcua' },
    { type: 'ETHERNET_IP', label: 'EtherNet/IP', family: 'plc', test: true, discovery: 'enip' },
    { type: 'BACNET_IP', label: 'BACnet/IP', family: 'building', test: false, discovery: 'bacnet' },
    { type: 'KNX_IP', label: 'KNX/IP', family: 'building', test: false, discovery: 'knx' },
    { type: 'MBUS', label: 'M-Bus', family: 'meter', test: true, discovery: 'mbus' },
    { type: 'WMBUS', label: 'Wireless M-Bus', family: 'meter', test: false, discovery: 'wmbus' },
    { type: 'IEC_104', label: 'IEC 60870-5-104', family: 'telecontrol', test: true, discovery: 'telecontrol' },
    { type: 'DNP3', label: 'DNP3', family: 'telecontrol', test: true, discovery: 'telecontrol' },
    { type: 'MQTT', label: 'MQTT', family: 'iot', test: true },
    { type: 'LORAWAN', label: 'LoRaWAN', family: 'iot', test: true, discovery: 'lorawan' },
    { type: 'SNMP', label: 'SNMP', family: 'it', test: false, discovery: 'snmp' },
    { type: 'REDIS', label: 'Redis', family: 'it', test: true },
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

/**
 * Where a gateway connects: the address, copied as it is, and the protocol's
 * own parameters next to it. The address is null where there is none to show
 * (no endpoint yet, OpenEdge's own broker): the caller says it in words.
 */
export function gatewayConnection(gw: Pick<Gateway, 'driver_type' | 'connection_config'>): { address: string | null; detail: string } {
    const c = gw.connection_config ?? {};
    const get = reader(gw.driver_type, c);
    const uses = (key: string) => fieldsInUse(gw.driver_type, c).some((f) => f.key === key);
    const text = (key: string) => String(get(key) ?? '');
    const over = (list: (string | false)[]) => list.filter(Boolean).join(', ');
    const address = uses('device') ? text('device') : uses('host') && text('host') ? `${text('host')}:${text('port')}` : '';
    const at = (detail: string, own = address) => ({ address: own || null, detail });
    switch (gw.driver_type) {
        case 'S7': return at(`rack ${text('rack')}, slot ${text('slot')}`);
        case 'MODBUS_TCP': return at(over([
            get('transport') === 'rtu' && `RTU, ${text('baud_rate')} baud`, get('transport') === 'rtuovertcp' && 'RTU over TCP', `slave ${text('slave_id')}`]));
        case 'OPC_UA': return at('', text('endpoint'));
        case 'LORAWAN': return at(get('server_type') === 'chirpstack' ? 'ChirpStack' : 'The Things Network');
        case 'BACNET_IP': return at(over([!!get('bbmd_address') && `BBMD ${text('bbmd_address')}`, get('cov_enabled') === true && 'COV']), `UDP ${text('local_port')}`);
        case 'KNX_IP': return get('mode') === 'routing' ? at('routing', text('multicast_group')) : at('tunnelling');
        case 'MBUS': return at(`${text('baud')} baud`);
        case 'SNMP': return at(over([`v${text('version')}`, Number(get('trap_port')) > 0 && `trap ${text('trap_port')}`]));
        case 'ETHERNET_IP': return at(get('path') ? `path ${text('path')}` : '');
        case 'WMBUS': return at(text('mode'));
        case 'IEC_104': return at(`CA ${text('common_address')}`);
        case 'DNP3': return at(`master ${text('master_address')}, outstation ${text('outstation_address')}`);
        case 'REDIS': return at(`database ${text('db')}`);
        default: return at('');
    }
}

/**
 * Drivers that read on the gateway's scan cycle. The others are pushed to or
 * listen; IEC 104 and DNP3 have their own interrogation intervals.
 */
export const isPolled = (type: string) => ['S7', 'MODBUS_TCP', 'OPC_UA', 'ETHERNET_IP', 'BACNET_IP', 'MBUS', 'SNMP', 'REDIS'].includes(type);

/** A scan cycle as text: 250 is "250 ms", 1000 is "1 s", 900000 is "15 min". */
export const formatScanRate = (ms: number) => {
    const unit = ms < 1000 ? 'ms' : ms < 60_000 || ms % 60_000 ? 's' : 'min';
    return `${(ms / { ms: 1, s: 1000, min: 60_000 }[unit]).toLocaleString(i18n.language, { maximumFractionDigits: 2 })} ${unit}`;
};
