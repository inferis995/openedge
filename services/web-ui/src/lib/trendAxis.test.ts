import { describe, expect, it } from 'vitest';
import { tickLabels, timeAxis, valueTicks } from './trendAxis';
import { fineness, formatInstant, formatInterval, formatSpan, formatValue, formatWindow, isRepeatedHour, parseNumber, stateName } from './trendFormat';

const ROME = 'Europe/Rome';
const at = (s: string) => Date.parse(s);
const now = at('2026-12-24T05:00:00Z');
const labels = (from: string, to: string, px = 1000, lang = 'it') => timeAxis(at(from), at(to), px, ROME, lang, now).ticks.map(t => t.label);

describe('the numbers of a scale', () => {
    const l = (min: number, max: number, px = 300) => tickLabels(valueTicks(min, max, px), 'it');
    it('are all different, whatever their size', () => {
        for (const [a, b] of [[123456, 123477], [0.0002, 0.0008], [9000, 9003], [-1e-7, 3e-7], [0, 1e7], [59.4, 67.3], [1e12, 1e12 + 4]]) {
            const x = l(a, b);
            expect(new Set(x).size).toBe(x.length);
            expect(x.length).toBeGreaterThan(2);
        }
    });
    it('have the decimals of their step, and no thousands left out', () => {
        expect(l(123456, 123477)).toEqual(['123.460', '123.465', '123.470', '123.475']);
        expect(l(0.0002, 0.0008)[0]).toBe('0,0002');
        expect(l(0, 1, 100)).toEqual(['0,00', '0,25', '0,50', '0,75', '1,00']);
        expect(tickLabels(valueTicks(0, 1, 60), 'en')).toEqual(['0.0', '0.5', '1.0']);
    });
    it('are none for a scale that is none', () => {
        expect(valueTicks(5, 5, 100).at).toEqual([]);
        expect(valueTicks(NaN, 1, 100).at).toEqual([]);
    });
});

describe('the time axis', () => {
    it('is on round times of the plant', () => {
        expect(labels('2026-12-24T04:00:00Z', '2026-12-24T05:00:00Z', 700)).toEqual(['05:00', '05:10', '05:20', '05:30', '05:40', '05:50', '06:00']);
        const day = timeAxis(at('2026-12-23T05:30:00Z'), at('2026-12-24T05:30:00Z'), 1000, ROME, 'it', now);
        expect(day.ticks.filter(t => t.strong).map(t => t.label)).toEqual(['00:00']);
        expect(day.groups.map(g => g.label)).toEqual(['mer 23 dic', 'gio 24 dic']);
        expect(day.groups[0].to).toBe(at('2026-12-23T23:00:00Z'));
    });
    it('always says the day, also of five minutes, and the year when it is another', () => {
        expect(timeAxis(at('2026-12-24T05:00:00Z'), at('2026-12-24T05:05:00Z'), 800, ROME, 'it', now).groups.map(g => g.label)).toEqual(['gio 24 dic']);
        expect(timeAxis(at('2025-12-24T05:00:00Z'), at('2025-12-24T05:05:00Z'), 800, ROME, 'it', now).groups.map(g => g.label)).toEqual(['mer 24 dic 2025']);
        expect(timeAxis(at('2025-12-24T05:00:00Z'), now, 1000, ROME, 'it', now).groups.map(g => g.label)).toEqual(['2025', '2026']);
    });
    it('never writes the same day twice', () => {
        const x = labels('2026-12-20T05:00:00Z', '2026-12-30T05:00:00Z');
        expect(new Set(x).size).toBe(x.length);
        expect(x[0]).toBe('21 dic');
    });
    it('goes down to the millisecond', () => {
        const x = labels('2026-12-24T05:00:00.000Z', '2026-12-24T05:00:01.000Z', 700);
        expect(x[0]).toBe('06:00:00,000');
        expect(new Set(x).size).toBe(x.length);
    });
    it('has 24 different hours when the clocks go back, and says which 2 o’clock it is', () => {
        const x = labels('2026-10-24T23:00:00Z', '2026-10-25T04:00:00Z', 400);
        expect(x).toEqual(['01:00', '02:00 CEST', '02:00 CET', '03:00', '04:00', '05:00']);
        const spring = labels('2026-03-29T00:00:00Z', '2026-03-29T03:00:00Z', 250);
        expect(spring).toEqual(['01:00', '03:00', '04:00', '05:00']);
        expect(labels('2026-10-24T22:00:00Z', '2026-10-26T23:00:00Z', 600)).toContain('06:00');
    });
    it('weeks begin on Monday, months on the first', () => {
        const w = timeAxis(at('2026-09-01T00:00:00Z'), at('2026-12-24T00:00:00Z'), 1100, ROME, 'it', now);
        expect(w.ticks[0].label).toBe('7 set');
        const y = timeAxis(at('2025-12-24T05:00:00Z'), now, 900, ROME, 'it', now);
        expect(y.ticks.map(t => t.label).slice(0, 2)).toEqual(['gen', 'feb']);
        expect(y.ticks[0]).toMatchObject({ strong: true, at: at('2025-12-31T23:00:00Z') });
        expect(timeAxis(at('1990-01-01T00:00:00Z'), now, 300, ROME, 'it', now).ticks.length).toBeLessThan(8);
    });
    it('is empty when there is no room', () => {
        expect(timeAxis(1, 1, 100, ROME, 'it')).toEqual({ ticks: [], groups: [] });
        expect(timeAxis(1, 2, 0, ROME, 'it')).toEqual({ ticks: [], groups: [] });
    });
});

describe('figures and times', () => {
    it('in the language, with the decimals of the tag', () => {
        expect(formatValue(60.593, 1, 'it')).toBe('60,6');
        expect(formatValue(6027.101, 0, 'it')).toBe('6027');
        expect(formatValue(123456.7, 1, 'en')).toBe('123,456.7');
        expect(formatValue(0.00042, 2, 'it')).toBe('0,00042');
        expect(formatValue(0, 2, 'it')).toBe('0,00');
        expect(formatValue(-0, 1, 'it')).toBe('0,0');
        expect(formatValue(null, 2, 'it')).toBe('–');
    });
    it('are read with a comma or a point', () => {
        expect(parseNumber('123480,5')).toBe(123480.5);
        expect(parseNumber('123480.5')).toBe(123480.5);
        expect(parseNumber('1.234,5')).toBe(1234.5);
        expect(parseNumber('1,234.5')).toBe(1234.5);
        expect(parseNumber(' -3 ')).toBe(-3);
        for (const bad of ['', 'abc', '1,2,3', '-']) expect(parseNumber(bad)).toBeNull();
    });
    it('states by name', () => {
        const words = { yes: 'Vero', no: 'Falso' };
        expect(stateName({ data_type: 'INT', decimals: 2, value_labels: { 2: 'Attesa' } }, 2, [], words, 'it')).toBe('Attesa');
        expect(stateName({ data_type: 'INT', decimals: 2, value_labels: { 2: 'Attesa' } }, 7, [], words, 'it')).toBe('7');
        expect(stateName({ data_type: 'BOOL', decimals: 0 }, 1, [], words, 'it')).toBe('Vero');
        expect(stateName({ data_type: 'STRING', decimals: 0 }, 0, ['Rossa 12'], words, 'it')).toBe('Rossa 12');
    });
    it('instants on the plant’s clock', () => {
        expect(formatInstant(at('2026-12-24T05:10:32Z'), ROME, 'it', 'second', now)).toBe('24/12, 06:10:32');
        expect(formatInstant(at('2025-12-24T05:10:32.250Z'), ROME, 'it', 'ms', now)).toBe('24/12/2025, 06:10:32,250');
        expect(isRepeatedHour(at('2026-10-25T00:30:00Z'), ROME)).toBe(true);
        expect(isRepeatedHour(at('2026-10-25T01:30:00Z'), ROME)).toBe(true);
        expect(isRepeatedHour(at('2026-10-25T02:30:00Z'), ROME)).toBe(false);
        expect(isRepeatedHour(at('2026-10-24T23:30:00Z'), ROME)).toBe(false);
        expect(formatInstant(at('2026-10-25T00:30:00Z'), ROME, 'it', 'minute', now)).toBe('25/10, 02:30 CEST');
        expect(formatWindow(at('2026-12-24T04:00:00Z'), at('2026-12-24T05:00:00Z'), ROME, 'it', now)).toBe('24/12, 05:00 – 06:00');
        expect(formatWindow(at('2025-12-24T05:00:00Z'), now, ROME, 'it', now)).toBe('24/12/2025, 06:00 – 24/12, 06:00');
    });
    it('lengths of time', () => {
        expect(formatSpan(5400e3, 'it')).toBe('1 h 30 min');
        expect(formatSpan(45e3, 'it')).toBe('45 s');
        expect(formatSpan(120, 'it')).toBe('120 ms');
        expect(formatSpan(-2 * 86400e3 - 3 * 3600e3, 'it')).toMatch(/^2 .+ 3 h$/);
        expect(['500ms', '2m', '1h', '1d', '1mo', '?'].map(x => formatInterval(x, 'it'))).toEqual(['500 ms', '2 min', '1 h', '1 giorno', '1 mese', '?']);
        expect(fineness(60e3)).toBe('ms');
        expect(fineness(8 * 3600e3)).toBe('second');
        expect(fineness(8 * 3600e3, 100)).toBe('ms');
    });
});
