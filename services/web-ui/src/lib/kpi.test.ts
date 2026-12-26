import { describe, expect, it } from 'vitest';
import { formatKpi, formatTarget, kpiChange, kpiPeriod, kpiRemark, onTarget } from './kpi';

describe('the figure of a KPI', () => {
    it('is written with its decimals, or as many as it takes', () => {
        expect(formatKpi(1234.5, 2, 'it')).toBe('1234,50');
        expect(formatKpi(12345.5, 1, 'it')).toBe('12.345,5');
        expect(formatKpi(12, undefined, 'en')).toBe('12');
        expect(formatKpi(12.34, undefined, 'en')).toBe('12.3');
        expect(formatKpi(null, 1, 'it')).toBe('–');
        expect(formatKpi(0, 0, 'it')).toBe('0');
    });
    it('has its target written as it was typed', () => {
        expect(formatTarget(12.5, 'it')).toBe('12,5');
        expect(formatTarget(0.125, 'en')).toBe('0.125');
        expect(formatTarget(85, 'it')).toBe('85');
    });
    it('says why it is not there, or how much of its period is known', () => {
        expect(kpiRemark({ value: null, note: 'offline' })).toEqual({ key: 'offline' });
        expect(kpiRemark({ value: null })).toEqual({ key: 'unknown' });
        expect(kpiRemark({ value: 3, coverage: 60 })).toEqual({ key: 'coverage' });
        expect(kpiRemark({ value: 3, coverage: 99 })).toBeNull();
        expect(kpiRemark({ value: 0 })).toBeNull();
    });
    it('is judged by the way it should go', () => {
        expect(onTarget(10, 10, 'up')).toBe(true);
        expect(onTarget(9, 10, 'up')).toBe(false);
        expect(onTarget(9, 10, 'down')).toBe(true);
        expect(onTarget(null, 10, 'up')).toBeUndefined();
        expect(onTarget(9, null, 'up')).toBeUndefined();
    });
    it('went up or down, for better or worse', () => {
        expect(kpiChange({ trend: 'up', delta_pct: 12, good_when: 'down' })).toEqual({ up: true, pct: 12, bad: true });
        expect(kpiChange({ trend: 'down', delta_pct: -12, good_when: 'down' })).toEqual({ up: false, pct: 12, bad: false });
        expect(kpiChange({ trend: 'down', delta_pct: -12, good_when: 'flat' })).toEqual({ up: false, pct: 12, bad: false });
        expect(kpiChange({ trend: 'up', delta_pct: null, good_when: 'up' })).toBeNull();
        expect(kpiChange({ trend: 'flat', delta_pct: 0, good_when: 'up' })).toBeNull();
    });
});

describe('the period of a KPI', () => {
    it('is told in the largest unit it is a whole number of', () => {
        expect(kpiPeriod('month', 60)).toEqual({ key: 'customKpis.period_month' });
        expect(kpiPeriod('rolling', 1440)).toEqual({ key: 'customKpis.last_hours', count: 24 });
        expect(kpiPeriod('rolling', 10080)).toEqual({ key: 'customKpis.last_days', count: 7 });
        expect(kpiPeriod('rolling', 90)).toEqual({ key: 'customKpis.last_minutes', count: 90 });
    });
});
