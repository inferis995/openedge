import { describe, expect, it } from 'vitest';

import { formatDelta, formatMicro, isoToLocalInput, localInputToIso, microDigits } from './soe';

describe('sequence of events times', () => {
    it('keeps the microseconds a Date loses', () => {
        expect(microDigits('2026-12-12T09:00:00.00025Z')).toBe('000250');
        expect(microDigits('2026-12-12T09:00:00.123456789Z')).toBe('123456');
        expect(microDigits('2026-12-12T09:00:00Z')).toBe('000000');
        expect(formatMicro('2026-12-12T09:00:00.00025Z', false)).toMatch(/^\d\d:00:00\.000250$/);
    });
    it('writes delays in milliseconds', () => {
        expect(formatDelta(1250)).toBe('+1.250 ms');
        expect(formatDelta(0)).toBe('+0.000 ms');
    });
    it('round-trips the window inputs', () => {
        const d = new Date(2026, 11, 12, 9, 30, 15);
        expect(new Date(localInputToIso(isoToLocalInput(d))).getTime()).toBe(d.getTime());
        expect(localInputToIso('not a date')).toBe('');
    });
});
