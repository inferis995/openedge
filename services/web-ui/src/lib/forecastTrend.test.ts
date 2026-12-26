import { describe, expect, it } from 'vitest';
import type { TagForecast } from '@/api/forecast';
import { forecastAt, forecastCurve, forecastEnd, isDrawable } from './forecastTrend';

const fc = (status: TagForecast['status'], q50: (number | null)[]): TagForecast => ({
    tag_id: 7,
    status,
    points: q50.map((v, i) => ({ t: new Date(Date.UTC(2026, 9, 22, 12 + i)).toISOString(), q10: v === null ? null : v - 1, q50: v, q90: v === null ? null : v + 1 })),
    settings: { enabled: true, kind: 'auto', horizon_hours: 24, context_days: 28 },
    risks: [],
    periods: [],
});

describe('forecasts', () => {
    it('are drawn only when the forecast is reliable', () => {
        expect(isDrawable(fc('ok', [1, 2]))).toBe(true);
        expect(isDrawable(fc('unreliable', [1, 2]))).toBe(false);
        expect(isDrawable(fc('ok', [null]))).toBe(false);
        expect(isDrawable(undefined)).toBe(false);
    });
});

describe('the curve of a forecast', () => {
    it('starts from the last real value and carries the band', () => {
        const f = forecastCurve(fc('ok', [6, null, 8]), { time: Date.UTC(2026, 9, 22, 11, 40), value: 5 });
        expect(f.v).toEqual([5, 6, 8]);
        expect([f.lo[0], f.hi[0], f.lo[1], f.hi[1]]).toEqual([5, 5, 5, 7]);
    });

    it('does not begin at a value newer than itself', () => {
        expect(forecastCurve(fc('ok', [6]), { time: Date.UTC(2026, 9, 22, 13), value: 5 }).v).toEqual([6]);
    });

    it('has a value between its points, and none outside', () => {
        const f = forecastCurve(fc('ok', [6, 8]));
        expect(forecastAt(f, Date.UTC(2026, 9, 22, 12, 30))).toEqual({ value: 7, lo: 6, hi: 8 });
        expect(forecastAt(f, Date.UTC(2026, 9, 22, 13))).toEqual({ value: 8, lo: 7, hi: 9 });
        expect(forecastAt(f, Date.UTC(2026, 9, 22, 11))).toBeNull();
        expect(forecastAt(forecastCurve(fc('ok', [6])), Date.UTC(2026, 9, 22, 12))?.value).toBe(6);
        expect(forecastAt(undefined, 0)).toBeNull();
    });
});

describe('forecastEnd', () => {
    it('is the end of the furthest drawable forecast', () => {
        expect(forecastEnd([fc('ok', [1, 2, null]), fc('unreliable', [1, 2, 3, 4, 5])])).toBe(Date.UTC(2026, 9, 22, 13));
        expect(forecastEnd([undefined])).toBe(0);
    });
});
