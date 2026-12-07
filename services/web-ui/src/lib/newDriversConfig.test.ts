import { describe, expect, it } from 'vitest';
import { cleanSnmpConfig } from './snmpConfig';
import { cleanEnipConfig } from './enipConfig';
import { cleanWmbusConfig, normalizeWmbusKey } from './wmbusConfig';
import { snmpTrapLabel } from '@/api/snmp';

describe('snmpConfig', () => {
  it('keeps only the version in use and traps when received', () => {
    expect(cleanSnmpConfig({ host: ' 10.0.0.5 ', version: '2c', community: 'public', username: 'ops', trap_port: 0, trap_community: 'x' }))
      .toEqual({ host: '10.0.0.5', version: '2c', community: 'public' });
    expect(cleanSnmpConfig({ host: 'ups', version: '3', community: 'public', username: 'ops', auth_protocol: 'SHA256', trap_port: 1162 }))
      .toEqual({ host: 'ups', version: '3', username: 'ops', auth_protocol: 'SHA256', trap_port: 1162 });
  });
  it('names a trap', () => {
    expect(snmpTrapLabel({ trap_oid: '1.3.6.1.6.3.1.1.5.3', trap_name: 'linkDown' })).toBe('linkDown');
    expect(snmpTrapLabel({ trap_oid: '1.3.6.1.4.1.9.0.1', trap_name: '' })).toBe('1.3.6.1.4.1.9.0.1');
  });
});

describe('enipConfig', () => {
  it('keeps an empty path', () => {
    expect(cleanEnipConfig({ host: '10.0.0.7', port: 44818, path: '', slot: 2 })).toEqual({ host: '10.0.0.7', port: 44818, path: '' });
  });
});

describe('wmbusConfig', () => {
  it('keeps only the transport in use', () => {
    expect(cleanWmbusConfig({ transport: 'serial', device: '/dev/ttyUSB0', host: 'x', port: 1, mode: 'T1' }))
      .toEqual({ transport: 'serial', device: '/dev/ttyUSB0', mode: 'T1' });
    expect(cleanWmbusConfig({ transport: 'tcp', device: '/dev/ttyUSB0', host: '10.0.0.4', port: 4001 }))
      .toEqual({ transport: 'tcp', host: '10.0.0.4', port: 4001 });
  });
  it('reads a key as pasted', () => {
    expect(normalizeWmbusKey('00112233-44556677 8899aabb:ccddeeff')).toBe('00112233445566778899AABBCCDDEEFF');
    expect(normalizeWmbusKey('0011')).toBeNull();
  });
});
