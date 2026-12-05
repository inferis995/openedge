import { describe, expect, it } from 'vitest';
import { cleanMbusConfig } from './mbusConfig';
import { recordLabel } from '@/api/mbus';

describe('mbusConfig', () => {
  it('keeps only the transport in use', () => {
    expect(cleanMbusConfig({ transport: 'tcp', host: ' 10.0.0.9 ', port: 10001, device: '/dev/ttyUSB0', baud: 2400 }))
      .toEqual({ transport: 'tcp', host: '10.0.0.9', port: 10001, baud: 2400 });
    expect(cleanMbusConfig({ transport: 'serial', host: 'x', port: 1, device: '/dev/ttyUSB0' }))
      .toEqual({ transport: 'serial', device: '/dev/ttyUSB0' });
  });
  it('labels a record with what kind of value it is', () => {
    const r = { index: 1, quantity: 'energy', description: 'Energy', unit: 'kWh', value: 1, function: 'instantaneous', storage: 1, tariff: 0, subunit: 0, data_type: 'REAL' };
    expect(recordLabel(r)).toBe('Energy (storage 1)');
    expect(recordLabel({ ...r, storage: 0 })).toBe('Energy');
  });
});
