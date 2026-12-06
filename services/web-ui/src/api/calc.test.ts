import { describe, expect, it } from 'vitest';
import { formatMs, parseDuration, tagReference } from './calc';

describe('calculated tags helpers', () => {
    it('reads durations as people write them', () => {
        expect(parseDuration('5m')).toBe(300_000);
        expect(parseDuration('1h 30m')).toBe(5_400_000);
        expect(parseDuration('90s')).toBe(90_000);
        expect(parseDuration('2d')).toBe(172_800_000);
        expect(parseDuration('0')).toBe(0);
        expect(parseDuration('')).toBe(0);
        expect(parseDuration('5 minutes')).toBeNull();
        expect(parseDuration('abc')).toBeNull();
    });

    it('writes them back', () => {
        expect(formatMs(300_000)).toBe('5m');
        expect(formatMs(5_400_000)).toBe('1h 30m');
        expect(formatMs(0)).toBe('0');
        expect(parseDuration(formatMs(93_784_000))).toBe(93_784_000);
    });

    it('names a tag the way the expression language reads it', () => {
        expect(tagReference('potenza_linea', 4)).toBe('potenza_linea');
        expect(tagReference('Pump Power', 4)).toBe('tag("Pump Power")');
        expect(tagReference('t12', 4)).toBe('tag("t12")');
        expect(tagReference('potenza', 4, false)).toBe('t4');
        expect(tagReference('', 9)).toBe('t9');
    });
});
