import { describe, expect, it } from 'vitest';

import { safeLink, stateTone, worstState } from './specialSystems';

describe('special systems helpers', () => {
    it('tones the states', () => {
        expect(stateTone('alarm')).toBe('critical');
        expect(stateTone('fault')).toBe('warning');
        expect(stateTone('isolated')).toBe('info');
        expect(stateTone(undefined)).toBe('neutral');
    });
    it('finds the worst state', () => {
        expect(worstState(['normal', 'fault', 'test'])).toBe('fault');
        expect(worstState(['normal', 'alarm', 'fault'])).toBe('alarm');
        expect(worstState([])).toBe('unknown');
    });
    it('opens only http links', () => {
        expect(safeLink('https://vms.local/cam/3')).toBe('https://vms.local/cam/3');
        expect(safeLink('javascript:alert(1)')).toBeUndefined();
        expect(safeLink('rtsp://cam/stream')).toBeUndefined();
    });
});
