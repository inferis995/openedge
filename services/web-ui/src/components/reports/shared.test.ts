import { describe, expect, it } from 'vitest';
import i18n from '@/i18n';
import { dayAfter, describeCron, knownZone, periodProblem, readableCron, wrongEmail } from './shared';

describe('a cron expression', () => {
    it.each(['0 6 * * *', '*/15 8-18 * * 1-5', '0,30 6 1 1,7 ?', '5/10 * * * 7', '@daily'])('%s can be read', (cron) => expect(readableCron(cron)).toBe(true));
    it.each(['', '0 6 * *', '0 25 * * *', '60 * * * *', '0 6 0 * *', '0 6 * * mon', '0 18-8 * * *', '*/0 * * * *', 'ogni giorno'])('%s cannot', (cron) => expect(readableCron(cron)).toBe(false));
    it('has no words when it makes no sense', () => {
        expect(describeCron('0 25 * * *', i18n.t, 'it')).toBeNull();
        expect(describeCron('30 6 * * *', i18n.t, 'it')).toContain('06:30');
    });
});

it('knows the names of the time zones', () => {
    expect(['', 'UTC', 'Europe/Rome'].every(knownZone)).toBe(true);
    expect(['Roma', '+01:00'].some(knownZone)).toBe(false);
});

it('finds what is not an address', () => {
    expect(wrongEmail('a@b.it, c@d.it')).toBeUndefined();
    expect(wrongEmail('a@b.it; mario')).toBe('mario');
});

describe('two chosen dates', () => {
    const between = (from?: string, to?: string) => periodProblem({ kind: 'custom', offset: 0, from, to });
    it('end the day after the last one, also over a month and a change of hour', () => {
        expect(dayAfter('2026-10-31', 1)).toBe('2026-11-01');
        expect(dayAfter('2026-03-30', -1)).toBe('2026-03-29');
        expect(dayAfter('', 1)).toBe('');
    });
    it('are both needed, in their order, and not too far apart', () => {
        expect(between()).toBe('from');
        expect(between('2026-12-01')).toBe('to');
        expect(between('2026-12-01', '2026-12-01')).toBe('order');
        expect(between('2026-12-01', '2026-12-02')).toBeUndefined();
        expect(between('2025-01-01', '2026-12-01')).toBe('long');
        expect(periodProblem({ kind: 'day', offset: -1 })).toBeUndefined();
    });
});
