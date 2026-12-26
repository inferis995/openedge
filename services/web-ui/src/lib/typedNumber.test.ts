import { describe, expect, it } from 'vitest';
import { numberText, typedNumber } from './typedNumber';

describe('numbers in a form', () => {
    it('reads a comma or a point as the decimals', () => {
        expect(typedNumber('0,001', 'it')).toBe(0.001);
        expect(typedNumber('0.001', 'it')).toBe(0.001);
        expect(typedNumber(' 72.5 ', 'en')).toBe(72.5);
        expect(typedNumber('72,5', 'en')).toBe(72.5);
        expect(typedNumber('-3', 'it')).toBe(-3);
    });
    it('reads the thousands of the language', () => {
        expect(typedNumber('1.200', 'it')).toBe(1200);
        expect(typedNumber('1.200,5', 'it')).toBe(1200.5);
        expect(typedNumber('1,200', 'en')).toBe(1200);
        expect(typedNumber('1.200', 'en')).toBe(1.2);
    });
    it('tells nothing typed from no number', () => {
        expect(typedNumber('  ', 'it')).toBeNull();
        for (const s of ['abc', '1,2,3', '12 kg', '-']) expect(typedNumber(s, 'it')).toBeUndefined();
    });
    it('writes what it reads', () => {
        for (const lang of ['it', 'en']) for (const n of [0, 0.001, 85, 1200, 12345.678, -3.5]) expect(typedNumber(numberText(n, lang), lang)).toBe(n);
        expect(numberText(null, 'it')).toBe('');
        expect(numberText(1.5, 'it')).toBe('1,5');
    });
});
