import { describe, expect, it } from 'vitest';

import { heatStyle, since, spaceStatus } from './occupancy';

describe('occupancy helpers', () => {
    it('shades the heatmap', () => {
        expect(heatStyle(null).backgroundColor).toBe('transparent');
        expect(heatStyle(0).backgroundColor).toContain('0.06');
        expect(heatStyle(100).backgroundColor).toContain('1.00');
    });
    it('says how long ago', () => {
        const now = Date.parse('2026-12-14T12:00:00Z');
        expect(since('2026-12-14T11:30:00Z', now)).toEqual({ n: 30, unit: 'm' });
        expect(since('2026-12-14T06:00:00Z', now)).toEqual({ n: 6, unit: 'h' });
        expect(since('2026-12-10T12:00:00Z', now)).toEqual({ n: 4, unit: 'd' });
    });
    it('names the state', () => {
        const base = { occupied: false, count: 0, booked: false, raw: false, raw_since: '', since: '', stale: false, updated_at: '' };
        expect(spaceStatus(undefined)).toBe('unknown');
        expect(spaceStatus({ ...base, booked: true })).toBe('booked');
        expect(spaceStatus({ ...base, occupied: true, booked: true })).toBe('occupied');
        expect(spaceStatus({ ...base, occupied: true, stale: true })).toBe('stale');
    });
});
