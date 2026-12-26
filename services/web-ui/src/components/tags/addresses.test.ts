import { expect, it } from 'vitest';
import en from '@/i18n/en';
import { ADDRESS_EXAMPLES, isReadOnlyAddress } from './addresses';

it('says what every example is', () => {
    const texts = en.tagAddress as Record<string, Record<string, string>>;
    for (const [driver, list] of Object.entries(ADDRESS_EXAMPLES)) {
        expect(texts[driver]?.hint, driver).toBeTruthy();
        expect(Object.keys(texts[driver]).sort(), driver).toEqual(['hint', ...list.map((e) => e.key)].sort());
    }
});

it.each([
    ['MODBUS_TCP', ['30001', '3/300001', 'IR5', '10001', 'DI3', '30010.2'], ['40001', '00001', '1', 'HR1', 'CO3', '3/40001', '40010.3', '400001']],
    ['S7', ['I0.0', 'IW64', 'EB2', 'T5', 'C5', 'Z5'], ['DB10.DBW4', 'M10.0', 'Q0.0', 'QW80', 'V10.0']],
    ['BACNET_IP', ['1001/AI:3', 'BI:2', '1001/AV:3/description', '7/LSP:1', 'analog-input:1'], ['1001/AV:3', 'BV:7', '1/MSV:2/present-value', 'analog-value:1']],
    ['DNP3', ['1/0', '30/5', '20/0'], ['1/0>12/0', '10/4', '40/1:float', '12/7']],
    ['IEC_104', ['1/3001:it'], ['1/1001:sp', '1/1001']],
    ['SNMP', ['trap:linkDown/3'], ['1.3.6.1.2.1.1.5.0']],
    ['MBUS', ['5/0'], []],
    ['OPC_UA', [], ['ns=2;s=Line1.Speed']],
])('knows the addresses of %s nobody writes to', (driver, readOnly, writable) => {
    expect(readOnly.filter((a) => !isReadOnlyAddress(driver, a))).toEqual([]);
    expect(writable.filter((a) => isReadOnlyAddress(driver, a))).toEqual([]);
});
