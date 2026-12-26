// How the address of a tag is written on each driver, as the server reads it
// (internal/tagaddr; the drivers' documents are in docs/drivers). What an
// example is comes from tagAddress.<driver>.<key>.
import type { TagDataType } from '@/types';

export interface AddressExample {
    code: string;
    type: TagDataType;
    /** What it is, in the texts of its driver. */
    key: string;
    json_path?: string;
}

export const ADDRESS_EXAMPLES: Record<string, readonly AddressExample[]> = {
    S7: [
        { code: 'DB10.DBD4', type: 'REAL', key: 'dword' },
        { code: 'DB10.DBW2', type: 'INT', key: 'word' },
        { code: 'DB10.DBX0.1', type: 'BOOL', key: 'bit' },
        { code: 'DB10.DBL8', type: 'LREAL', key: 'long' },
        { code: 'DB10.STRING20.30', type: 'STRING', key: 'string' },
        { code: 'M10.0', type: 'BOOL', key: 'merker' },
        { code: 'IW64', type: 'INT', key: 'input' },
        { code: 'Q0.0', type: 'BOOL', key: 'output' },
    ],
    MODBUS_TCP: [
        { code: '40001', type: 'INT', key: 'holding' },
        { code: '30001', type: 'INT', key: 'input' },
        { code: '00001', type: 'BOOL', key: 'coil' },
        { code: '10001', type: 'BOOL', key: 'discrete' },
        { code: '40010.3', type: 'BOOL', key: 'bit' },
        { code: '40100.20', type: 'STRING', key: 'string' },
        { code: '3/40001', type: 'INT', key: 'unit' },
    ],
    OPC_UA: [
        { code: 'ns=2;s=Line1.Speed', type: 'REAL', key: 'name' },
        { code: 'ns=4;i=1042', type: 'REAL', key: 'number' },
        { code: 'nsu=http://vendor.com/plc;s=Line1.Speed', type: 'REAL', key: 'uri' },
        { code: 'ns=3;s="DB1"."Levels"[2]', type: 'REAL', key: 'element' },
    ],
    MQTT: [
        { code: 'line1/oven/temperature', type: 'REAL', key: 'plain' },
        { code: 'line1/oven', type: 'REAL', json_path: 'data.temp', key: 'json' },
        { code: 'line1/oven', type: 'REAL', json_path: 'sensors[0].temp', key: 'array' },
    ],
    REDIS: [
        { code: 'line1:oven:temp', type: 'REAL', key: 'key' },
        { code: 'line1:oven#temp', type: 'REAL', key: 'hash' },
    ],
    LORAWAN: [
        { code: 'cold-room-1/temperature', type: 'REAL', key: 'name' },
        { code: '24e124136b502217/temperature', type: 'REAL', key: 'eui' },
        { code: 'cold-room-1/history[0].t', type: 'REAL', key: 'nested' },
        { code: 'cold-room-1/@battery', type: 'REAL', key: 'battery' },
        { code: 'cold-room-1/@rssi', type: 'REAL', key: 'signal' },
        { code: '*/temperature', type: 'REAL', key: 'any' },
    ],
    BACNET_IP: [
        { code: '1001/AI:3', type: 'REAL', key: 'analog_input' },
        { code: '1001/AV:12', type: 'REAL', key: 'analog_value' },
        { code: '1001/BV:7', type: 'BOOL', key: 'binary' },
        { code: '1001/MSV:2', type: 'DINT', key: 'multistate' },
        { code: '1001/AI:3/description', type: 'STRING', key: 'property' },
    ],
    KNX_IP: [
        { code: '1/2/3:9.001', type: 'REAL', key: 'temperature' },
        { code: '1/4/1:1.001', type: 'BOOL', key: 'switch' },
        { code: '1/4/1:1.001>1/4/0', type: 'BOOL', key: 'command' },
    ],
    MBUS: [
        { code: '5/0', type: 'REAL', key: 'primary' },
        { code: '12345678/0', type: 'REAL', key: 'secondary' },
        { code: '5/0413', type: 'REAL', key: 'record' },
    ],
    WMBUS: [
        { code: '12345678/0', type: 'REAL', key: 'place' },
        { code: '12345678/0413', type: 'REAL', key: 'record' },
    ],
    SNMP: [
        { code: '1.3.6.1.2.1.33.1.2.3.0', type: 'DINT', key: 'object' },
        { code: '1.3.6.1.2.1.33.1.2.5.0*0.1', type: 'REAL', key: 'factor' },
        { code: '1.3.6.1.4.1.318.1.1.4.0:uint', type: 'UDINT', key: 'type' },
        { code: 'trap:linkDown/3', type: 'BOOL', key: 'trap' },
    ],
    ETHERNET_IP: [
        { code: 'Motor_Speed', type: 'REAL', key: 'controller' },
        { code: 'Program:Main.Counter', type: 'DINT', key: 'program' },
        { code: 'Recipe.Steps[3].Temperature', type: 'REAL', key: 'member' },
        { code: 'Status.5', type: 'BOOL', key: 'bit' },
        { code: '@1/1/7:SHORT_STRING', type: 'STRING', key: 'attribute' },
    ],
    IEC_104: [
        { code: '1/1001:sp', type: 'BOOL', key: 'single' },
        { code: '1/2001:me_nc', type: 'REAL', key: 'measure' },
        { code: '1/3001:it', type: 'DINT', key: 'total' },
        { code: '1/1001:dp>5001', type: 'INT', key: 'command' },
    ],
    DNP3: [
        { code: '1/0', type: 'BOOL', key: 'binary' },
        { code: '30/5', type: 'REAL', key: 'analog' },
        { code: '20/0', type: 'UDINT', key: 'counter' },
        { code: '1/0>12/0', type: 'BOOL', key: 'command' },
    ],
};

/** The drivers that wait for the device to speak: how often to read a tag means nothing to them. */
const LISTENERS = new Set(['MQTT', 'LORAWAN', 'WMBUS', 'IEC_104', 'DNP3', 'CALCULATED']);
export const takesScanRate = (driver: string) => !LISTENERS.has(driver);

const COMMANDABLE = /^(AO|AV|BO|BV|MO|MV|MSO|MSV|IV|PIV|LAV|CSV|analog-?(output|value)|binary-?(output|value)|multi-?state-?(output|value)|(large-?analog|integer|positive-?integer|characterstring)-?value)$/i;

/** An address nobody can write to, whoever they are: an input, a meter, a property. */
export function isReadOnlyAddress(driver: string, code: string): boolean {
    const a = code.trim();
    switch (driver) {
        case 'LORAWAN': case 'MBUS': case 'WMBUS': case 'CALCULATED': return true;
        case 'S7': return /^%?([IE][BWDL]?\d|[TCZ]\d)/i.test(a);
        case 'MODBUS_TCP': return /^(\d+\/)?((IR|DI)\d|[13]\d{4,5}(\.|$))/i.test(a);
        case 'BACNET_IP': {
            const [, type, property] = /^(?:\d+\/)?([a-z-]+):\d+(?:\/(.+))?$/i.exec(a) ?? [];
            return !!type && (!COMMANDABLE.test(type) || (!!property && !/^(present-?value|85)$/i.test(property)));
        }
        case 'SNMP': return a.startsWith('trap:');
        case 'IEC_104': return /:it$/i.test(a);
        case 'DNP3': return /^(1|3|20|21|30)\/[^>]*$/.test(a);
        default: return false;
    }
}
