import { describe, expect, it } from 'vitest';
import type { HistoryAnalysis, HistoryReport } from '@/api/history';
import { correlationWord, delayMatters, niceTicks, pairOf, pointsOf, shortInstant, statesInOrder, statistic, toTabs, usefulStatistics } from './historyAnalysis';

const at = (s: string) => Date.parse(s);
const figures = (o: Partial<HistoryAnalysis> = {}): HistoryAnalysis => ({
    id: 1, name: 'temperatura', code: '', path: '', data_type: 'REAL', unit: '°C', decimals: 1, historize: true, line: 'linear', source: 'raw',
    readings: 1234, bad_readings: 0, uncertain_readings: 0, good_seconds: 3600, bad_seconds: 0, known_seconds: 3600, percent_good: 100,
    longest_silence_seconds: 28_800, average: 60.0845, sample_average: 60, stddev: 6.72, min: 48.42, min_at: 5, max: 95.07, max_at: 9, range: 46.65,
    delta: 1.47, increase: 1_500_252, integral: 3178.65, slope_per_hour: 0.02316, r2: 0, trace: [], ...o,
});
const text = (id: Parameters<typeof statistic>[0], o?: Partial<HistoryAnalysis>) => statistic(id, figures(o), 'it', 'ore').text;
const pump = { data_type: 'BOOL', unit: '', value_labels: { 0: 'Ferma', 1: 'In marcia' }, min: 0, max: 1 };

describe('the statistics of a measure', () => {
    it('have its decimals, and more where they would say nothing', () => {
        expect(text('average')).toBe('60,1');
        expect(text('delta')).toBe('+1,5');
        expect(text('slope')).toBe('+0,023');
        expect(text('silence')).toBe('8 h');
        expect(text('readings')).toBe('1234');
        expect(statistic('min', figures(), 'it', 'ore')).toEqual({ text: '48,4', at: 5 });
    });
    it('have a total in the unit it is asked in', () => {
        expect(text('integral')).toBe('3178,7\u00a0°C\u00a0×\u00a0ore');
        expect(text('integral', { unit: 'kW' })).toBe('3178,7\u00a0kWh');
        expect(text('integral', { unit: 'l/min', integral: 2, decimals: 0 })).toBe('120\u00a0l');
    });
    it('do not take the wandering of a temperature for a counter', () => {
        expect(text('increase')).toBe('–');
        expect(text('increase', { unit: 'kWh', increase: 8824.4, decimals: 0 })).toBe('8824');
        expect(text('integral', { unit: 'kWh' })).toBe('–');
        expect(usefulStatistics([figures()], 'it')).not.toContain('increase');
        expect(usefulStatistics([figures(), figures({ unit: 'kWh' })], 'it')).toContain('increase');
    });
    it('say when they cover only a part of the period', () => {
        expect(statistic('percent_good', figures({ percent_good: 31.49 }), 'it', 'ore')).toEqual({ text: '31,5%', warn: true });
        expect(statistic('readings', figures({ bad_readings: 3 }), 'it', 'ore').bad).toBe(3);
    });
});

describe('the statistics of a state', () => {
    it('are its names, and no average', () => {
        expect(text('average', pump)).toBe('–');
        expect(text('min', pump)).toBe('Ferma');
        expect(text('max', pump)).toBe('In marcia');
        expect(text('max', { data_type: 'STRING', max: null })).toBe('–');
    });
    it('keep their order whichever lasted longer', () => {
        const s = (value: number | null) => ({ value, seconds: 1, percent: 1, entries: 1, longest_seconds: 1 });
        expect(statesInOrder([s(3), s(null), s(0)]).map((x) => x.value)).toEqual([0, 3, null]);
    });
});

describe('an instant', () => {
    it('is as short as its period allows', () => {
        const t = at('2026-12-24T05:00:12Z'), day = 86400e3;
        expect(shortInstant(t, { from: t - 1000, to: t + 1000 }, 'Europe/Rome', 'it')).toBe('06:00:12');
        expect(shortInstant(t, { from: t - day, to: t }, 'Europe/Rome', 'it')).toBe('24/12 06:00:12');
        expect(shortInstant(t, { from: t - 7 * day, to: t }, 'Europe/Rome', 'it')).toBe('24/12 06:00');
        expect(shortInstant(t, { from: t - 365 * day, to: t }, 'Europe/Rome', 'it')).toBe('24/12/2026 06:00');
    });
});

describe('a table on the clipboard', () => {
    it('has tabs and lines only between its cells', () => {
        expect(toTabs([['a\tb', '1\u00a0kWh'], ['c\nd', '2']])).toBe('a b\t1 kWh\nc d\t2');
    });
});

describe('two tags', () => {
    const report = {
        times: [10, 20, 30],
        tags: [figures({ id: 1, trace: [1, null, 3] }), figures({ id: 2, trace: [4, 5, 6] })],
        correlations: [{ a: 1, b: 2, r: -0.5, points: 2, best_lag_seconds: 3600, best_r: -0.9 }],
    } as unknown as HistoryReport;
    it('are the same pair whichever comes first', () => {
        expect(pairOf(report, 1, 2)).toEqual({ r: -0.5, points: 2, best_r: -0.9, lag: 3600 });
        expect(pairOf(report, 2, 1)?.lag).toBe(-3600);
        expect(pairOf(report, 1, 3)).toBeUndefined();
    });
    it('are compared where both have a value', () => {
        expect(pointsOf(report, 2, 1)).toEqual([{ time: 10, x: 4, y: 1 }, { time: 30, x: 6, y: 3 }]);
    });
    it('are alike in words', () => {
        expect([0.1, -0.3, 0.5, -0.8, 0.95].map(correlationWord)).toEqual(['none', 'weak', 'moderate', 'strong', 'very_strong']);
        expect(delayMatters({ r: 0.3, best_r: 0.74, lag: 60 })).toBe(true);
        expect(delayMatters({ r: 0.72, best_r: 0.74, lag: 60 })).toBe(false);
        expect(delayMatters({ r: 0.1, best_r: 0.3, lag: 60 })).toBe(false);
    });
});

describe('the ticks of an axis', () => {
    it('are round and cover the values', () => {
        expect(niceTicks(50.2, 69.8)).toEqual([50, 55, 60, 65, 70]);
        expect(niceTicks(-0.3, 0.3)).toEqual([-0.4, -0.2, 0, 0.2, 0.4]);
        expect(niceTicks(42, 42)[0]).toBeLessThan(42);
    });
});
