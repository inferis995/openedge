import { describe, expect, it } from 'vitest';
import { systemState } from './systemState';

describe('systemState', () => {
    it('reads the usual multi-state point', () => {
        expect(systemState(0, 0)).toBe('ok');
        expect(systemState(1, 0)).toBe('ok');
        expect(systemState(2, 0)).toBe('warning');
        expect(systemState(3, 0)).toBe('fault');
    });

    it('takes the widget\'s own values', () => {
        expect(systemState(5, 0, [5, 6], [])).toBe('fault');
        expect(systemState(2, 0, [5], [])).toBe('ok');
        expect(systemState(3, 0, 3, 'x')).toBe('fault');
    });

    it('a missing or bad reading says nothing', () => {
        expect(systemState(null, 0)).toBe('unknown');
        expect(systemState(3, 2)).toBe('unknown');
        expect(systemState(1, undefined)).toBe('ok');
    });
});
