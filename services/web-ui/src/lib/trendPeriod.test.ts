import { describe, expect, it } from 'vitest';
import { followsNow, fromWall, isPreset, resolvePeriod, shiftPeriod, toWall } from './trendPeriod';

const ROME = 'Europe/Rome';
const at = (s: string) => Date.parse(s);
const wall = (year: number, month: number, day: number, hour = 0, minute = 0, second = 0) => ({ year, month, day, hour, minute, second });

describe('the clocks of the plant', () => {
    it('go to instants and back', () => {
        expect(toWall(at('2026-07-01T22:30:15Z'), ROME)).toEqual(wall(2026, 7, 2, 0, 30, 15));
        expect(fromWall(wall(2026, 7, 2, 0, 30, 15), ROME)).toBe(at('2026-07-01T22:30:15Z'));
        expect(fromWall(wall(2026, 12, 24, 18), ROME)).toBe(at('2026-12-24T17:00:00Z'));
        expect(fromWall(wall(2026, 12, 24, 18), 'Pacific/Auckland')).toBe(at('2026-12-24T05:00:00Z'));
        expect(fromWall(wall(2026, 12, 24, 18), 'UTC')).toBe(at('2026-12-24T18:00:00Z'));
    });
    it('change twice a year', () => {
        // 29 March 2026: 02:00 becomes 03:00. 25 October: 03:00 becomes 02:00.
        expect(fromWall(wall(2026, 3, 29, 1, 59), ROME)).toBe(at('2026-03-29T00:59:00Z'));
        expect(fromWall(wall(2026, 3, 29, 2, 30), ROME)).toBe(at('2026-03-29T01:30:00Z')); // shown as 03:30
        expect(fromWall(wall(2026, 3, 29, 3), ROME)).toBe(at('2026-03-29T01:00:00Z'));
        expect(fromWall(wall(2026, 10, 25, 2, 30), ROME)).toBe(at('2026-10-25T00:30:00Z')); // the first of the two
        expect(fromWall(wall(2026, 10, 25, 3), ROME)).toBe(at('2026-10-25T02:00:00Z'));
    });
});

describe('a period', () => {
    const now = at('2026-12-24T05:00:00Z'); // Thursday, 6 in Rome
    const p = (preset: Parameters<typeof resolvePeriod>[0], tz = ROME, t = now) => {
        const { from, to } = resolvePeriod(preset, t, tz);
        return [new Date(from).toISOString().slice(0, 16), new Date(to).toISOString().slice(0, 16)];
    };
    it('begins at the plant\'s midnight', () => {
        expect(p({ preset: '8h' })).toEqual(['2026-12-23T21:00', '2026-12-24T05:00']);
        expect(p({ preset: 'today' })).toEqual(['2026-12-23T23:00', '2026-12-24T05:00']);
        expect(p({ preset: 'today' }, 'America/New_York')).toEqual(['2026-12-24T05:00', '2026-12-24T05:00']);
        expect(p({ preset: 'yesterday' })).toEqual(['2026-12-22T23:00', '2026-12-23T23:00']);
        expect(p({ preset: 'week' })).toEqual(['2026-12-20T23:00', '2026-12-24T05:00']);
        expect(p({ preset: 'lastweek' })).toEqual(['2026-12-13T23:00', '2026-12-20T23:00']);
        expect(p({ preset: 'month' })).toEqual(['2026-11-30T23:00', '2026-12-24T05:00']);
        expect(p({ preset: 'lastmonth' })).toEqual(['2026-10-31T23:00', '2026-11-30T23:00']);
        // In January, December of the year before.
        expect(p({ preset: 'lastmonth' }, ROME, at('2027-01-10T10:00:00Z'))).toEqual(['2026-11-30T23:00', '2026-12-31T23:00']);
    });
    it('of 23 hours when the clocks change', () => {
        const { from, to } = resolvePeriod({ preset: 'yesterday' }, at('2026-03-30T10:00:00Z'), ROME);
        expect((to - from) / 3600e3).toBe(23);
        const back = shiftPeriod({ from, to }, -1, at('2026-03-30T10:00:00Z'), ROME);
        expect(new Date(back.from).toISOString()).toBe('2026-03-27T23:00:00.000Z');
        expect(back.to).toBe(from);
    });
    it('does not go beyond now', () => {
        const q = { from: now - 3 * 3600e3, to: now - 3600e3 };
        expect(shiftPeriod(q, 1, now, ROME)).toEqual({ from: now - 2 * 3600e3, to: now });
        expect(shiftPeriod(q, -1, now, ROME)).toEqual({ from: now - 5 * 3600e3, to: now - 3 * 3600e3 });
    });
    it('is live only when it ends now', () => {
        expect(followsNow({ preset: 'today' })).toBe(true);
        expect(followsNow({ preset: 'yesterday' })).toBe(false);
        expect(followsNow({ from: 1, to: 2 })).toBe(false);
        expect(isPreset('constructor')).toBe(false);
        expect(isPreset('365d')).toBe(true);
    });
});
