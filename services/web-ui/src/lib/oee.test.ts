import { describe, expect, it } from 'vitest';
import type { OEEHistoryRow } from '@/api/dashboard';
import { clocksDiffer, dayOf, formatMinutes, formatPercent, oeeRemarks, oeeTone, pagesOf, partlyChecked, shiftGrid, standsAlone, tickLabel, timeTicks, trendPoints, whyNoOee, windowHours, worstFactor } from './oee';

const row = (over: Partial<OEEHistoryRow>): OEEHistoryRow => ({
    bucket_start: '2026-06-01T04:00:00Z', bucket_end: '2026-06-01T12:00:00Z', date: '2026-06-01', oee: 60, availability: 80, performance: 75, quality: 100,
    planned_min: 480, known_min: 480, run_min: 384, downtime_min: 96, coverage: 100, pieces_produced: null, pieces_good: null, notes: [], ...over,
} as OEEHistoryRow);

describe('how the OEE is told', () => {
    it('writes figures in the language, and a dash for what is not known', () => {
        expect(formatPercent(76.66, 1, 'it')).toBe('76,7%');
        expect(formatPercent(76.66, 0, 'en')).toBe('77%');
        expect(formatPercent(null, 1, 'it')).toBe('–');
    });
    it('writes a time in its two largest units', () => {
        expect([0, 0.2, 45, 59.6, 293, 480, 48 * 60, 3075].map((m) => formatMinutes(m, 'it'))).toEqual(['0 min', '< 1 min', '45 min', '1 h', '4 h 53 min', '8 h', '2 g', '2 g 3 h']);
        expect(formatMinutes(null, 'en')).toBe('–');
    });
    it('writes a window in hours, with a decimal only when it has one', () => {
        expect([60, 480, 90, 100].map((m) => windowHours(m, 'it').hours)).toEqual(['1', '8', '1,5', '1,7']);
        expect(windowHours(90, 'en')).toEqual({ count: 1.5, hours: '1.5' });
    });
    it('says how many pieces were checked, when it was not all of them', () => {
        expect(partlyChecked({ pieces_produced: 11786, pieces_checked: 7455 })).toBe(7455);
        expect(partlyChecked({ pieces_produced: 7455, pieces_checked: 7450 })).toBeNull();
        expect(partlyChecked({ pieces_produced: 7455, pieces_checked: null })).toBeNull();
        expect(partlyChecked({ pieces_produced: 0, pieces_checked: 0 })).toBeNull();
    });
    it('names the factor that costs the most, when something is lost', () => {
        expect(worstFactor({ availability: 90, performance: 60, quality: 99 })).toBe('performance');
        expect(worstFactor({ availability: 99, performance: null, quality: 98 })).toBeNull();
        expect(worstFactor({ availability: null, performance: null, quality: null })).toBeNull();
    });
    it('says why there is none: off shift, not measured, no data', () => {
        expect(whyNoOee({ oee: null, unplanned: true })).toBe('off_shift');
        expect(whyNoOee({ oee: null, planned_min: 0 })).toBe('off_shift');
        expect(whyNoOee({ oee: null, availability_source: 'none', performance_source: 'none', quality_source: 'tag' })).toBe('not_set');
        expect(whyNoOee({ oee: null, availability_source: 'no-data', performance_source: 'none' })).toBe('no_data');
        expect(whyNoOee({ oee: 0 })).toBeNull();
    });
    it('is amber only under a target somebody set', () => {
        expect(oeeTone(60, 70)).toBe('warning');
        expect(oeeTone(70, 70)).toBe('neutral');
        expect(oeeTone(60, undefined)).toBe('neutral');
        expect(oeeTone(null, 70)).toBe('neutral');
    });
    it('tells how much of the time is known, and what the server found odd', () => {
        expect(oeeRemarks({ oee: 50, coverage: 60, notes: ['above_target'] })).toEqual(['coverage', 'above_target']);
        expect(oeeRemarks({ oee: 50, coverage: 98, notes: [] })).toEqual([]);
        expect(oeeRemarks({ oee: null, coverage: 0, notes: [] })).toEqual([]);
    });
});

describe('the history of a line', () => {
    it('leaves a hole where nothing is known, and draws a point alone as a dot', () => {
        const hour = (h: number, oee: number | null) => row({ oee, bucket_start: `2026-06-01T0${h}:00:00Z`, bucket_end: `2026-06-01T0${h + 1}:00:00Z` });
        const p = trendPoints([hour(1, 60), hour(2, null), hour(3, 50), hour(4, null)]);
        expect(p.map((x) => x.oee)).toEqual([60, null, 50, null]);
        expect([0, 1, 2].map((i) => standsAlone(p, i, 'oee'))).toEqual([true, false, true]);
        expect(standsAlone(p, 0, 'availability')).toBe(false);
    });
    it('has a hole where the plant did not work, and none between two days', () => {
        const day = (date: string, end: string) => row({ date, bucket_size: 'day', bucket_start: `${date}T22:00:00Z`, bucket_end: `${end}T22:00:00Z` });
        const p = trendPoints([day('2026-06-05', '2026-06-06'), day('2026-06-06', '2026-06-07'), day('2026-06-08', '2026-06-09')]);
        expect(p.map((x) => x.oee)).toEqual([60, 60, null, 60]);
        expect(p[2]).toMatchObject({ at: Date.parse('2026-06-07T22:00:00Z'), row: null });
    });
    it('puts the shifts in columns by their hour, a night one on the day it began', () => {
        const morning = { shift_id: 1, shift_name: 'Mattina' }, night = { shift_id: 2, shift_name: 'Notte' };
        const grid = shiftGrid([
            row({ ...night, date: '2026-06-01', bucket_start: '2026-06-01T20:00:00Z' }),
            row({ ...morning, date: '2026-06-02', bucket_start: '2026-06-02T04:00:00Z' }),
            row({ ...morning, date: '2026-06-01', bucket_start: '2026-06-01T04:00:00Z' }),
        ], 'Europe/Rome');
        expect(grid.shifts.map((s) => s.name)).toEqual(['Mattina', 'Notte']);
        expect(grid.days.map((d) => d.date)).toEqual(['2026-06-02', '2026-06-01']);
        expect(grid.days[0].cells[1]).toBeUndefined();
        expect(grid.days[1].cells[1]?.bucket_start).toBe('2026-06-01T20:00:00Z');
    });
    it('marks the midnights of the plant, also when a day has 23 hours', () => {
        const ticks = timeTicks(Date.parse('2026-03-28T00:00:00Z'), Date.parse('2026-03-31T00:00:00Z'), 'Europe/Rome', 10);
        expect(ticks.map((x) => new Date(x).toISOString())).toEqual(['2026-03-28T23:00:00.000Z', '2026-03-29T22:00:00.000Z', '2026-03-30T22:00:00.000Z']);
        expect(timeTicks(0, 90 * 86400e3, 'UTC', 9).length).toBeLessThanOrEqual(10);
    });
    it('writes the hours of the plant under a chart of one day', () => {
        const ticks = timeTicks(Date.parse('2026-12-25T15:00:00Z'), Date.parse('2026-12-26T14:00:00Z'), 'Europe/Rome', 7);
        expect(ticks.map((x) => tickLabel(x, 'Europe/Rome', 'it'))).toEqual(['16:00', '20:00', '26 dic', '04:00', '08:00', '12:00']);
    });
    it('knows a day by its date, whatever the zone of the reader', () => {
        expect(dayOf('2026-12-24', 'it')).toBe('gio 24/12');
    });
    it('tells when the plant has another clock', () => {
        const at = Date.parse('2026-06-01T10:00:00Z');
        expect(clocksDiffer('Europe/Rome', at, 'Europe/Paris')).toBe(false);
        expect(clocksDiffer('Europe/Rome', at, 'Europe/London')).toBe(true);
    });
});

it('turns a list into pages', () => {
    expect(pagesOf([1, 2, 3, 4, 5], 2)).toEqual([[1, 2], [3, 4], [5]]);
    expect(pagesOf([], 2)).toEqual([]);
});
