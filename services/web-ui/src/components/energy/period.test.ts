import { describe, expect, it } from 'vitest';
import { addDays, changePct, parseDayValues, previousPeriod } from './period';

describe('the period before', () => {
    it('is the month before for a whole month, whatever its length', () => {
        expect(previousPeriod({ from: '2026-03-01', to: '2026-04-01' }, '2026-06-10')).toEqual({ from: '2026-02-01', to: '2026-03-01' });
        expect(previousPeriod({ from: '2026-01-01', to: '2026-04-01' }, '2026-06-10')).toEqual({ from: '2025-10-01', to: '2026-01-01' });
    });

    it('has as many days as the running month has had so far', () => {
        expect(previousPeriod({ from: '2026-12-01', to: '2027-01-01' }, '2026-12-24')).toEqual({ from: '2026-11-01', to: '2026-11-25' });
        // The 30th of March has no day like it in February: the whole month, no more.
        expect(previousPeriod({ from: '2026-03-01', to: '2026-04-01' }, '2026-03-30')).toEqual({ from: '2026-02-01', to: '2026-03-01' });
    });

    it('is the same number of days just before for any other choice', () => {
        expect(previousPeriod({ from: '2026-12-17', to: '2026-12-24' }, '2026-12-30')).toEqual({ from: '2026-12-10', to: '2026-12-17' });
        expect(previousPeriod({ from: '2027-02-10', to: '2027-02-20' }, '2026-12-30')).toEqual({ from: '2027-01-31', to: '2027-02-10' });
    });

    it('has no change to show when there was nothing before', () => {
        expect(changePct(110, 100)).toBeCloseTo(10);
        expect(changePct(110, 0)).toBeNull();
        expect(changePct(undefined, 100)).toBeNull();
    });

    it('moves a day across the year', () => {
        expect(addDays('2026-12-31', 1)).toBe('2027-01-01');
    });
});

describe('values typed by hand', () => {
    it('reads the decimal comma as well as the point', () => {
        expect(parseDayValues('2026-12-23 12,5\n\n2026-12-24;13.25\n2026-12-25\t14')).toEqual({
            rows: [{ day: '2026-12-23', value: 12.5 }, { day: '2026-12-24', value: 13.25 }, { day: '2026-12-25', value: 14 }], bad: null,
        });
    });

    it('says which line it cannot read', () => {
        expect(parseDayValues('2026-12-23 12\n24/12/2026 13').bad).toBe('24/12/2026 13');
        expect(parseDayValues('2026-12-24 ').bad).toBe('2026-12-24');
        // One thousand and a half, or one and a half: whoever wrote it knows.
        expect(parseDayValues('2026-12-24 1,500').bad).toBe('2026-12-24 1,500');
    });
});
