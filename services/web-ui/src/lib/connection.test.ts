import { describe, expect, it } from 'vitest';
import { askAgain } from './connection';

describe('askAgain', () => {
    const answered = (status: number) => ({ response: { status } });
    it('does not repeat what the server refused', () => {
        for (const s of [400, 401, 403, 404, 409, 422]) expect(askAgain(0, answered(s))).toBe(false);
    });
    it('repeats what may pass, three times', () => {
        for (const e of [answered(500), answered(503), answered(429), answered(408), new Error('Network Error'), null]) {
            expect(askAgain(0, e)).toBe(true);
            expect(askAgain(2, e)).toBe(true);
            expect(askAgain(3, e)).toBe(false);
        }
    });
});
