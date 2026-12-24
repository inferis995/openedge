import { describe, expect, it } from 'vitest';
import i18n from '@/i18n';
import {
    formatClock, formatDerived, formatDuration, formatFunction, formatInstant, formatNumber, formatValue, integralUnit, isoDay, looksLikeCounter,
    periodLabel, periodWords, readNumber, valueDecimals, withUnit, zoneDiffers,
} from './historyFormat';

const ROME = 'Europe/Rome';
const at = (s: string) => Date.parse(s);
const real = { data_type: 'REAL', unit: '°C', decimals: 1 };

describe('figures', () => {
    it('have the decimals of the tag, in the language of the page', () => {
        expect(formatNumber(1234.56, 1, 'it')).toBe('1234,6');
        expect(formatNumber(12345.6, 1, 'it')).toBe('12.345,6');
        expect(formatNumber(12345.6, 1, 'en')).toBe('12,345.6');
        expect(formatNumber(-0.01, 1, 'it')).toBe('0,0');
        expect(formatNumber(null, 1, 'it')).toBe('–');
        expect(formatNumber(NaN, 1, 'it')).toBe('–');
    });
    it('that are small and calculated keep two digits', () => {
        expect(formatDerived(0.00123, 1, 'it')).toBe('0,0012');
        expect(formatDerived(12.3456, 1, 'it')).toBe('12,3');
        expect(formatDerived(0, 1, 'it')).toBe('0');
    });
    it('of a tag are its value, the name of its state or its text', () => {
        expect(formatValue(21.37, real, 'it')).toBe('21,4');
        expect(formatValue(1, { data_type: 'BOOL', unit: '', value_labels: { 0: 'Ferma', 1: 'In marcia' } }, 'it')).toBe('In marcia');
        expect(formatValue(7, { data_type: 'INT', unit: '', decimals: 2 }, 'it')).toBe('7');
        expect(formatValue(1, { data_type: 'STRING', unit: '' }, 'it', ['A', 'Ricetta B'])).toBe('Ricetta B');
        expect(formatValue(null, real, 'it')).toBe('–');
        expect(valueDecimals({ data_type: 'INT', unit: 'bar', decimals: 2, range_min: 0 })).toBe(2);
    });
    it('calculated over an interval are written as what they are', () => {
        const pump = { data_type: 'BOOL', unit: '', value_labels: { 0: 'Ferma', 1: 'In marcia' } };
        const phase = { data_type: 'INT', unit: '', value_labels: { 0: 'Attesa', 3: 'Lavaggio' } };
        expect(formatFunction('average', 21.37, real, 'it')).toBe('21,4');
        expect(formatFunction('count', 1200, real, 'it')).toBe('1200');
        expect(formatFunction('percent_good', 99.5, real, 'it')).toBe('99,5%');
        expect(formatFunction('integral', 2, { data_type: 'REAL', unit: 'l/min', decimals: 0 }, 'it')).toBe('120');
        // Half of the time running, but no state is half way between two.
        expect(formatFunction('average', 0.5, pump, 'it')).toBe('0,50');
        expect(formatFunction('average', 1.5, phase, 'it')).toBe('–');
        expect(formatFunction('last', 3, phase, 'it')).toBe('Lavaggio');
        expect(formatFunction('last', 0, { data_type: 'STRING', unit: '' }, 'it', ['Ricetta A'])).toBe('Ricetta A');
        expect(formatFunction('max', 0, { data_type: 'STRING', unit: '' }, 'it', ['Ricetta A'])).toBe('–');
        expect(formatFunction('min', null, real, 'it')).toBe('–');
    });
    it('are never parted from their unit, and a dash has none', () => {
        expect(withUnit('21,4', '°C')).toBe('21,4\u00a0°C');
        expect(withUnit('–', '°C')).toBe('–');
    });
    it('are read with a comma or a point', () => {
        expect(readNumber('0,5')).toBe(0.5);
        expect(readNumber(' -12.25 ')).toBe(-12.25);
        expect(readNumber('1.000,5')).toBeNull();
        expect(readNumber('')).toBeNull();
    });
});

describe('lengths of time', () => {
    it('have two units at most', () => {
        expect(formatDuration(0.12, 'it')).toBe('120 ms');
        expect(formatDuration(1.5, 'it')).toBe('1,5 s');
        expect(formatDuration(45, 'it')).toBe('45 s');
        expect(formatDuration(3600, 'it')).toBe('1 h');
        expect(formatDuration(7199.9, 'it')).toBe('2 h');
        expect(formatDuration(8 * 3600 + 12 * 60, 'it')).toBe('8 h 12 min');
        expect(formatDuration(3 * 86400 + 4 * 3600, 'it')).toBe('3 g 4 h');
        expect(formatDuration(3 * 86400, 'en')).toBe('3 d');
        expect(formatDuration(-90, 'it')).toBe('−1 min 30 s');
        expect(formatDuration(null, 'it')).toBe('–');
    });
});

describe('times', () => {
    const t = i18n.getFixedT('it');
    it('are those of the plant', () => {
        expect(formatInstant(at('2026-07-01T22:30:00Z'), ROME, 'it')).toBe('02/07/2026 00:30');
        expect(formatInstant(at('2026-07-01T22:30:15Z'), ROME, 'en')).toBe('02/07/2026 00:30:15');
        expect(formatClock(at('2026-07-01T22:30:15.250Z'), 'UTC', 'it', 'ms')).toBe('22:30:15,250');
        expect(formatInstant(undefined, ROME, 'it')).toBe('–');
        // Half past eleven at night in London is already tomorrow in Rome.
        expect(isoDay(at('2026-12-31T23:30:00Z'), ROME)).toBe('2027-01-01');
        expect(isoDay(at('2026-12-31T23:30:00Z'), 'America/New_York')).toBe('2026-12-31');
    });
    it('of a period are said once when the day is one', () => {
        expect(periodWords({ from: at('2026-12-24T05:00:00Z'), to: at('2026-12-24T13:00:00Z') }, ROME, 'it', t)).toBe('il 24/12/2026, dalle 06:00 alle 14:00');
        expect(periodWords({ from: at('2026-12-23T21:00:00Z'), to: at('2026-12-24T05:00:00Z') }, ROME, 'it', t)).toBe('dal 23/12/2026 22:00 al 24/12/2026 06:00');
        expect(periodLabel({ from: at('2026-12-24T05:00:10Z'), to: at('2026-12-24T05:00:40Z') }, ROME, 'it', t)).toBe('24/12/2026 06:00:10 – 06:00:40');
        expect(periodLabel({ preset: '8h' }, ROME, 'it', t)).toBe('Ultime 8 ore');
    });
    it('need the name of the zone only where the clocks differ', () => {
        const winter = at('2026-12-24T05:00:00Z');
        expect(zoneDiffers('Europe/Paris', winter, ROME)).toBe(false);
        expect(zoneDiffers('America/New_York', winter, ROME)).toBe(true);
        expect(zoneDiffers('Europe/London', winter, 'UTC')).toBe(false);
        expect(zoneDiffers('Europe/London', at('2026-07-01T05:00:00Z'), 'UTC')).toBe(true);
    });
});

describe('a total over time', () => {
    it('has the unit it is asked in', () => {
        expect(integralUnit('kW', 'ore')).toEqual({ unit: 'kWh', factor: 1 });
        expect(integralUnit('m³/h', 'ore')).toEqual({ unit: 'm³', factor: 1 });
        expect(integralUnit('l/min', 'ore')).toEqual({ unit: 'l', factor: 60 });
        expect(integralUnit('l/s', 'ore')).toEqual({ unit: 'l', factor: 3600 });
        expect(integralUnit('bar', 'ore')).toEqual({ unit: 'bar\u00a0×\u00a0ore', factor: 1 });
        expect(integralUnit('', 'ore')).toEqual({ unit: 'ore', factor: 1 });
    });
});

describe('a counter', () => {
    const climbs = { increase: 120, range: 120, delta: 120 }, wanders = { increase: 1500, range: 20, delta: 1 };
    it('is known by its unit, or by how it goes', () => {
        expect(looksLikeCounter({ data_type: 'REAL', unit: 'kWh' }, climbs)).toBe(true);
        expect(looksLikeCounter({ data_type: 'DINT', unit: 'pz' }, climbs)).toBe(true);
        expect(looksLikeCounter({ data_type: 'REAL', unit: '°C' }, climbs)).toBe(false);
        expect(looksLikeCounter({ data_type: 'DINT', unit: '' }, climbs)).toBe(true);
        expect(looksLikeCounter({ data_type: 'REAL', unit: '' }, wanders)).toBe(false);
        expect(looksLikeCounter({ data_type: 'BOOL', unit: '' }, climbs)).toBe(false);
    });
});
