import { describe, expect, it } from 'vitest';
import { dptsFor, KNX_DPTS } from './knx';
import { snmpTrapLabel } from './snmp';
import { normalizeWmbusKey } from './wmbus';

describe('the points of the drivers', () => {
  it('offers the KNX types that fit the value seen, the likeliest first', () => {
    expect(dptsFor({ small: true, last_raw: '01' })[0]).toBe('1.001');
    expect(dptsFor({ small: false, last_raw: '80' })[0]).toBe('5.001');
    expect(dptsFor({ small: false, last_raw: '0c33' })[0]).toBe('9.001');
    expect(dptsFor({ small: false, last_raw: '449a5000' })[0]).toBe('14.056');
    expect(dptsFor({ small: false, last_raw: '0c33' })).not.toContain('14.056');
    // Only asked for so far, or of a size no type has: any of them.
    expect(dptsFor({ small: false, last_raw: null })).toBe(KNX_DPTS);
    expect(dptsFor({ small: false, last_raw: '0011223344' })).toBe(KNX_DPTS);
  });
  it('names a trap, by its OID when it has no name', () => {
    expect(snmpTrapLabel({ trap_oid: '1.3.6.1.6.3.1.1.5.3', trap_name: 'linkDown' })).toBe('linkDown');
    expect(snmpTrapLabel({ trap_oid: '1.3.6.1.4.1.9.0.1', trap_name: '' })).toBe('1.3.6.1.4.1.9.0.1');
  });
  it("reads a meter's key as it was pasted", () => {
    expect(normalizeWmbusKey('00112233-44556677 8899aabb:ccddeeff')).toBe('00112233445566778899AABBCCDDEEFF');
    expect(normalizeWmbusKey('0011')).toBeNull();
  });
});
