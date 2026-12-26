import { describe, expect, it } from 'vitest';
import { readClock, readDay, readPeriod, typePeriod } from './typedTime';

const ROME = 'Europe/Rome';
const at = (s: string) => Date.parse(s);
const now = at('2026-12-24T05:00:00Z');
const today = { year: 2026, month: 12, day: 24 };
const day = (year: number, month: number, d: number) => ({ year, month, day: d });
const clock = (hour: number, minute = 0, second = 0) => ({ hour, minute, second });

describe('a typed date', () => {
    it('has the day before the month', () => {
        expect(readDay('03/04/2026', today)).toEqual(day(2026, 4, 3));
        expect(readDay(' 3/4/26 ', today)).toEqual(day(2026, 4, 3));
        expect(readDay('3.4.2026', today)).toEqual(day(2026, 4, 3));
        expect(readDay('03042026', today)).toEqual(day(2026, 4, 3));
        expect(readDay('2026-04-03', today)).toEqual(day(2026, 4, 3));
    });
    it('without a year is the last one there was', () => {
        expect(readDay('24/12', today)).toEqual(day(2026, 12, 24));
        expect(readDay('25/12', today)).toEqual(day(2025, 12, 25));
        expect(readDay('1/3', today)).toEqual(day(2026, 3, 1));
    });
    it('must exist', () => {
        for (const s of ['31/02/2026', '29/02/2026', '12/24/2026', '0/1/2026', 'ieri', '', '24/12/202']) expect(readDay(s, today)).toBeNull();
        expect(readDay('29/02/2024', today)).toEqual(day(2024, 2, 29));
    });
});

describe('a typed time', () => {
    it('is read however it is written', () => {
        for (const s of ['8', '08', '8:00', '8.00', '0800', '800', '8h', '08:00:00']) expect(readClock(s)).toEqual(clock(8));
        expect(readClock('8:30')).toEqual(clock(8, 30));
        expect(readClock('0830')).toEqual(clock(8, 30));
        expect(readClock('830')).toEqual(clock(8, 30));
        expect(readClock('18,45')).toEqual(clock(18, 45));
        expect(readClock('18:45:12')).toEqual(clock(18, 45, 12));
        expect(readClock('184512')).toEqual(clock(18, 45, 12));
        expect(readClock('24:00')).toEqual(clock(24));
    });
    it('goes from 0 to 24', () => {
        for (const s of ['25', '8:60', '24:01', '2460', 'otto', '', '8:30 pm']) expect(readClock(s)).toBeNull();
    });
});

describe('a typed period', () => {
    const shown = { from: at('2026-12-23T21:00:00.250Z'), to: at('2026-12-24T05:00:00.750Z') };
    const typed = typePeriod(shown, ROME);

    it('is written on the clock of the plant', () => {
        expect(typed).toEqual({ startDay: '23/12/2026', startClock: '22:00', endDay: '24/12/2026', endClock: '06:00' });
        expect(typePeriod({ from: at('2026-12-24T04:59:10Z'), to: at('2026-12-24T05:00:00Z') }, ROME).startClock).toBe('05:59:10');
    });
    it('stays exactly what it was when nothing is typed', () => {
        expect(readPeriod(typed, shown, now, ROME)).toEqual({ period: shown });
    });
    it('is read on the clock of the plant', () => {
        expect(readPeriod({ startDay: '1/7/2026', startClock: '6', endDay: '1/7/2026', endClock: '1400' }, shown, now, ROME))
            .toEqual({ period: { from: at('2026-07-01T04:00:00Z'), to: at('2026-07-01T12:00:00Z') } });
        expect(readPeriod({ ...typed, endDay: '23/12/2026', endClock: '24:00' }, shown, now, ROME))
            .toEqual({ period: { from: shown.from, to: at('2026-12-23T23:00:00Z') } });
    });
    it('says which field is wrong', () => {
        expect(readPeriod({ ...typed, startDay: '31/2/2026', endClock: '27' }, shown, now, ROME)).toEqual({ errors: { startDay: 'bad_day', endClock: 'bad_clock' } });
        expect(readPeriod({ ...typed, endDay: '22/12/2026' }, shown, now, ROME)).toEqual({ errors: { endDay: 'end_before_start' } });
        expect(readPeriod({ ...typed, endDay: '23/12/2026', endClock: '21:00' }, shown, now, ROME)).toEqual({ errors: { endClock: 'end_before_start' } });
        expect(readPeriod({ ...typed, startDay: '1/1/1969' }, shown, now, ROME)).toEqual({ errors: { startDay: 'too_early' } });
        expect(readPeriod({ ...typed, startDay: '1/1/2027', endDay: '2/1/2027' }, shown, now, ROME)).toEqual({ errors: { startDay: 'starts_later' } });
    });
});
