import { describe, expect, it } from 'vitest';
import { checkMove, fmtDuration, indexPlan, makeScale, snap, ticks, WorkCalendar, HOUR } from './gantt';
import { at, days, iso, op, planView, span } from './testFixtures';

describe('WorkCalendar', () => {
    const cal = new WorkCalendar(days);
    it('skips the night', () => {
        expect(cal.addWork(at(14), 4 * HOUR)).toEqual({ start: at(14), end: at(26) });
        expect(cal.addWork(at(-2), HOUR)).toEqual({ start: at(0), end: at(1) });
        expect(cal.addWork(at(0), 16 * HOUR)?.end).toBe(at(16));
        expect(cal.addWork(at(0), 40 * HOUR)).toBeNull();
    });
    it('knows when it works and what is off', () => {
        expect(cal.working(at(5))).toBe(true);
        expect(cal.working(at(17))).toBe(false);
        expect(cal.offIn(at(-6), at(30))).toEqual([[at(-6), at(0)], [at(16), at(24)]]);
    });
    it('merges overlapping spans', () => {
        expect(new WorkCalendar([span(0, 4), span(2, 6), span(6, 8)]).spans).toEqual([[at(0), at(8)]]);
    });
});

describe('checkMove', () => {
    const ops = [
        op({ key: 'a10', start: iso(0), end: iso(1) }),
        op({ key: 'a20', stage: 20, start: iso(2), end: iso(3), candidates: [1, 2], transfer_s: 1800 }),
        op({ key: 'b', order_id: 2, start: iso(4), end: iso(6), run_s: 7200 }),
        op({ key: 'run', order_id: 2, stage: 5, status: 'running', locked: true, start: iso(-1), end: iso(0) }),
    ];
    const v = planView(ops);
    const idx = indexPlan(v);
    const kinds = (r: ReturnType<typeof checkMove>) => r.conflicts.map((c) => `${c.severity}:${c.kind}`);

    it('accepts a free slot after the previous stage and its transfer', () => {
        const r = checkMove(v, idx, 'a20', 1, at(1.5));
        expect(r.ok).toBe(true);
        expect(r.end).toBe(at(2.5));
    });
    it('refuses an overlap, an early start, a machine that cannot, off-shift time and running work', () => {
        expect(kinds(checkMove(v, idx, 'a20', 1, at(4.5)))).toEqual(['error:capacity']);
        expect(kinds(checkMove(v, idx, 'a20', 1, at(1.25)))).toEqual(['error:precedence']);
        expect(kinds(checkMove(v, idx, 'b', 2, at(8)))).toEqual(['error:resource']);
        expect(kinds(checkMove(v, idx, 'a20', 2, at(18)))).toContain('error:calendar');
        expect(kinds(checkMove(v, idx, 'run', 1, at(8)))).toEqual(['error:locked']);
        expect(kinds(checkMove(v, idx, 'a10', 1, at(2.5)))).toEqual(['error:capacity', 'error:precedence']);
    });
    it('reads the machine speed and warns of lateness', () => {
        // Pressa 2 runs at half speed: 2 h, ending after the 10:00 due date (16:00 UTC is at(10)).
        const r = checkMove(v, idx, 'a20', 2, at(9));
        expect(r.end).toBe(at(11));
        expect(r.ok).toBe(true);
        expect(kinds(r)).toEqual(['warning:late']);
    });
    it('refuses the past', () => {
        expect(kinds(checkMove(v, idx, 'b', 1, at(-0.5)))).toContain('error:past');
    });
});

describe('time scale', () => {
    it('maps time to pixels and back', () => {
        const s = makeScale(at(0), at(24), 'day');
        expect(s.x(at(1))).toBeCloseTo(6);
        expect(s.t(12)).toBe(at(2));
        expect(s.width).toBeCloseTo(144);
    });
    it('snaps to the zoom step', () => {
        expect(snap(at(1) + 7 * 60_000, 'hour')).toBe(at(1));
        expect(snap(at(1) + 8 * 60_000, 'hour')).toBe(at(1.25));
    });
    it('marks days as major ticks', () => {
        const list = ticks(at(-6), at(30), 'day', 'en');
        expect(list.filter((t) => t.major).length).toBe(2);
        expect(list.length).toBeGreaterThan(4);
    });
    it('formats durations', () => {
        expect(fmtDuration(45 * 60)).toBe('45 min');
        expect(fmtDuration(2 * 3600 + 5 * 60)).toBe('2 h 05 min');
        expect(fmtDuration(3 * 3600)).toBe('3 h');
    });
});
