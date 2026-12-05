import { describe, expect, it } from 'vitest';
import { bacnetConfigForForm, cleanBacnetConfig } from './bacnetConfig';

describe('BACnet gateway config', () => {
    it('saves lists as arrays and leaves empty fields out', () => {
        expect(cleanBacnetConfig({
            network_mode: 'host', local_port: 47808, bbmd_address: '', device_instance: '',
            discovery_targets: '10.0.0.5\n 10.0.1.0:47808 ,',
            device_addresses: '1001=10.0.0.5',
            cov_enabled: true,
        })).toEqual({
            network_mode: 'host', local_port: 47808,
            discovery_targets: ['10.0.0.5', '10.0.1.0:47808'],
            device_addresses: ['1001=10.0.0.5'],
            cov_enabled: true,
        });
    });

    it('edits what was saved, either form of the address list', () => {
        const f = bacnetConfigForForm({ discovery_targets: ['a', 'b'], device_addresses: { 7: '10.0.0.7' }, cov_enabled: false });
        expect(f.discovery_targets).toBe('a\nb');
        expect(f.device_addresses).toBe('7=10.0.0.7');
        expect(f.cov_enabled).toBe(false);
        expect(f.network_mode).toBe('host');
    });
});
