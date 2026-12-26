import { beforeEach, describe, expect, it } from 'vitest';
import { traceOf, MAX_LIVE } from '@/lib/trendData';
import { Stage } from './stage';

const S = 1000, H = 3600 * S, T0 = Date.UTC(2026, 11, 24, 6);
const trace = (id: number, now = T0) => traceOf({
    id, name: '', code: '', path: '', data_type: 'REAL', unit: '', decimals: 1, historize: true, line: 'linear', mode: 'raw', source: 'raw',
    times: [T0 - 20 * S, T0 - 10 * S], columns: { value: [1, 2] }, quality: [0, 0], known_until: now,
}, { start: T0 - H, end: now });
const batch = (id: number, timestamp: number, value: unknown, quality = 0) => new Map([[id, { value, timestamp, quality }]]);

describe('the stage', () => {
    let s: Stage;
    beforeEach(() => {
        s = new Stage();
        s.traces = new Map([[1, trace(1)], [2, trace(2)]]);
        s.window = { from: T0 - H, to: T0 };
        s.live = true;
        s.now = T0;
    });

    it('draws the values of its pens, not the others, and none twice', () => {
        expect(s.receive(batch(1, T0 + S, 3))).toBe(true);
        expect(s.receive(batch(1, T0 + S, 3))).toBe(false);
        expect(s.receive(batch(9, T0 + S, 3))).toBe(false);
        expect(s.valueAt(1, null)).toMatchObject({ value: 3 });
        expect(s.valueAt(2, null)).toMatchObject({ value: 2 });
    });
    it('holds the last value while somebody listens, and not longer', () => {
        s.tick(T0 + 60 * S, true);
        expect(s.latest(1)).toBe(T0 + 60 * S);
        expect(s.valueAt(1, T0 + 60 * S)).toMatchObject({ value: 2 });
        s.lost(T0 + 60 * S);
        s.tick(T0 + 120 * S, false);
        expect(s.latest(1)).toBe(T0 + 60 * S - 1);
        expect(s.valueAt(1, null).value).toBe(2); // the last known, of when it was
        expect(s.valueAt(1, T0 + 90 * S).value).toBeNull();
    });
    it('shows a bad reading as no value', () => {
        s.receive(batch(1, T0 + S, 7, 2));
        expect(s.valueAt(1, null)).toMatchObject({ value: null, why: 'bad' });
    });
    it('does not fill up in twelve hours of ten pens, ten values a second for one of them', () => {
        s.traces = new Map(Array.from({ length: 10 }, (_, i) => [i + 1, trace(i + 1)]));
        const length = 12 * 3600;
        for (let i = 1; i <= length; i++) {
            for (let id = 2; id <= 10; id++) s.receive(batch(id, T0 + i * S, i));
            for (let k = 0; k < 10; k++) s.receive(batch(1, T0 + i * S + k * 100, i + k / 10));
        }
        for (const tr of s.traces.values()) {
            expect(tr.r.t.length).toBeLessThanOrEqual(MAX_LIVE);
            expect(tr.r.v).toHaveLength(tr.r.t.length);
            expect(tr.r.q).toHaveLength(tr.r.t.length);
        }
        expect(s.valueAt(1, null).value).toBeCloseTo(length + 0.9);
    });
    it('tells who listens, and only when something changed', () => {
        let data = 0, cursor = 0;
        const off = s.subscribe('data', () => { data++; });
        s.subscribe('cursor', () => { cursor++; });
        s.look({ from: T0 - H, to: T0 });
        s.point(null);
        expect([data, cursor]).toEqual([0, 0]);
        s.look({ from: T0 - 2 * H, to: T0 });
        s.point({ at: T0, x: 1, y: 1 });
        s.point(null);
        expect([data, cursor]).toEqual([1, 2]);
        off();
        s.look({ from: T0 - 3 * H, to: T0 });
        expect(data).toBe(1);
    });
});
