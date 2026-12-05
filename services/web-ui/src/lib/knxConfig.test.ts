import { describe, expect, it } from 'vitest';
import { cleanKnxConfig, knxConfigForForm } from './knxConfig';
import { guessDpt } from '@/api/knx';

describe('knxConfig', () => {
  it('leaves out empty fields, and the interface address when routing', () => {
    expect(cleanKnxConfig({ mode: 'tunnel', gateway_ip: ' 192.168.1.10 ', local_ip: '', writes_enabled: false }))
      .toEqual({ mode: 'tunnel', gateway_ip: '192.168.1.10', writes_enabled: false });
    expect(cleanKnxConfig({ mode: 'routing', gateway_ip: '192.168.1.10' })).toEqual({ mode: 'routing' });
  });
  it('fills the defaults for editing', () => {
    expect(knxConfigForForm({ gateway_ip: '10.0.0.5' })).toMatchObject({ mode: 'tunnel', gateway_ip: '10.0.0.5', read_on_start: true });
  });
});

describe('guessDpt', () => {
  it('guesses from the size of the last value', () => {
    expect(guessDpt({ small: true, last_raw: '01' })).toBe('1.001');
    expect(guessDpt({ small: false, last_raw: '80' })).toBe('5.001');
    expect(guessDpt({ small: false, last_raw: '0c33' })).toBe('9.001');
    expect(guessDpt({ small: false, last_raw: '449a5000' })).toBe('14.056');
  });
});
