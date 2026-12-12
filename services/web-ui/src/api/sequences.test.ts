import { describe, expect, it } from 'vitest';

import { formatDuration, parseDuration } from './sequences';

describe('sequence durations', () => {
    it('reads what the editor accepts', () => {
        expect(parseDuration('')).toBe(0);
        expect(parseDuration('45')).toBe(45_000);
        expect(parseDuration('1m30s')).toBe(90_000);
        expect(parseDuration('2h')).toBe(7_200_000);
        expect(parseDuration('500ms')).toBe(500);
        expect(parseDuration('5 minutes')).toBeNull();
    });
    it('writes back what it reads', () => {
        for (const ms of [0, 1000, 90_000, 3_600_000, 5_430_000]) {
            expect(parseDuration(formatDuration(ms))).toBe(ms);
        }
    });
});
