import { describe, expect, it } from 'vitest';
import { comparison } from './trendCompare';
import { laidOver, valueAt, type Trace } from './trendData';
import type { Compare } from './trendView';

const ROME = 'Europe/Rome';
const at = (s: string) => Date.parse(s);
const iso = (t: number) => new Date(t).toISOString().slice(0, 16);
const now = at('2026-12-24T05:00:00Z');
const of = (mode: Compare, from: string, to: string, preset?: 'today' | 'month') => {
    const w = { from: at(from), to: at(to) };
    const c = comparison(mode, w, preset ? { preset } : w, now, ROME);
    if (!c) throw new Error('none');
    return c;
};

describe('another period', () => {
    it('is the one before, as long', () => {
        const c = of('prev', '2026-12-24T03:00:00Z', '2026-12-24T05:00:00Z');
        expect([iso(c.from), iso(c.to)]).toEqual(['2026-12-24T01:00', '2026-12-24T03:00']);
        expect(c.place(c.from)).toBe(at('2026-12-24T03:00:00Z'));
        expect(c.under(at('2026-12-24T04:00:00Z'))).toBe(at('2026-12-24T02:00:00Z'));
    });
    it('of today is yesterday, of a month the month before', () => {
        const d = of('prev', '2026-12-23T23:00:00Z', '2026-12-24T05:00:00Z', 'today');
        expect([iso(d.from), iso(d.to)]).toEqual(['2026-12-22T23:00', '2026-12-23T05:00']);
        expect(iso(of('prev', '2026-11-30T23:00:00Z', '2026-12-24T05:00:00Z', 'month').from)).toBe('2026-10-31T23:00');
    });
    it('a week before is at the same time of the day, the clocks having changed', () => {
        // Monday 26 October 08:00 (+01:00): the Monday before was at +02:00.
        const c = of('7d', '2026-10-26T07:00:00Z', '2026-10-26T15:00:00Z');
        expect(iso(c.from)).toBe('2026-10-19T06:00');
        expect(iso(c.place(c.from))).toBe('2026-10-26T07:00');
        expect(iso(c.under(at('2026-10-26T12:00:00Z')))).toBe('2026-10-19T11:00');
    });
    it('of a window in which the clocks change is right on both sides', () => {
        const c = of('7d', '2026-10-24T22:00:00Z', '2026-10-25T23:00:00Z'); // the Sunday of 25 hours
        expect((c.to - c.from) / 3600e3).toBe(24);
        expect(iso(c.place(at('2026-10-17T23:00:00Z')))).toBe('2026-10-24T23:00'); // 01:00 before
        expect(iso(c.place(at('2026-10-18T10:00:00Z')))).toBe('2026-10-25T11:00'); // 12:00 after
        const spring = of('1d', '2026-03-28T23:00:00Z', '2026-03-29T22:00:00Z');
        expect(iso(spring.place(at('2026-03-28T00:30:00Z')))).toBe('2026-03-29T00:30');
        expect(iso(spring.place(at('2026-03-28T10:00:00Z')))).toBe('2026-03-29T09:00');
    });
    it('a month, a year before, or from a date', () => {
        expect(iso(of('1mo', '2026-12-24T05:00:00Z', '2026-12-24T06:00:00Z').from)).toBe('2026-11-24T05:00');
        expect(iso(of('1mo', '2026-03-31T10:00:00Z', '2026-03-31T12:00:00Z').from)).toBe('2026-02-28T11:00');
        expect(iso(of('1y', '2026-12-24T05:00:00Z', '2026-12-24T06:00:00Z').from)).toBe('2025-12-24T05:00');
        expect(iso(of('2026-12-01', '2026-12-24T05:00:00Z', '2026-12-24T06:00:00Z').from)).toBe('2026-12-01T05:00');
        const w = { from: at('2026-12-24T03:00:00Z'), to: now };
        expect(comparison('2026-12-24', w, w, now, ROME)).toBeNull();
        expect(comparison('off', w, w, now, ROME)).toBeNull();
    });
    it('that had an hour twice is laid down once', () => {
        const from = at('2026-10-24T22:00:00Z'), hours = 25;
        const t = Array.from({ length: hours }, (_, i) => from + i * 3600e3);
        const tr = {
            tag: { id: 1, data_type: 'REAL' }, line: 'step', from, to: from + hours * 3600e3, known: from + hours * 3600e3, texts: [],
            r: { t, v: t.map((_, i) => i), q: t.map(() => 0) },
        } as unknown as Trace;
        const c = of('7d', '2026-10-31T23:00:00Z', '2026-11-01T23:00:00Z');
        const over = laidOver(tr, c.place);
        expect(over.r.t).toHaveLength(24);
        for (let i = 1; i < over.r.t.length; i++) expect(over.r.t[i]).toBeGreaterThan(over.r.t[i - 1]);
        expect(valueAt(over, at('2026-11-01T11:00:00Z')).value).toBe(13); // noon is noon
    });
});
