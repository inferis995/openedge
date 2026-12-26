import { describe, expect, it } from 'vitest';
import { coverageText, isPartial } from './coverage';

describe('coverage', () => {
    it('is told when a figure does not stand for its period', () => {
        expect([0, 0.4, 0.9499].map(isPartial)).toEqual([true, true, true]);
        expect([0.95, 1, null, undefined].map(isPartial)).toEqual([false, false, false, false]);
    });
    it('is not rounded up', () => {
        expect(coverageText(0.9499, 'it')).toBe('94%');
        expect(coverageText(0, 'en')).toBe('0%');
    });
});
