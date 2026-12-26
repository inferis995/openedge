import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { heardClock, serverNow } from './serverClock';

const T = 1_800_000_000_000;
beforeEach(() => { vi.useFakeTimers(); vi.setSystemTime(T); });
afterEach(() => { vi.useRealTimers(); });

it('the server\'s now, whatever this machine\'s clock says and however long an answer takes', () => {
    expect(serverNow()).toBe(T);
    heardClock(T + 100, T, T + 4000); // slow, and the same clock
    expect(serverNow()).toBe(T);
    heardClock(T + 180_020, T, T + 40); // this machine is three minutes behind
    expect(serverNow()).toBe(T + 180_000);
    heardClock(T + 180_100, T, T + 9000);
    expect(serverNow()).toBe(T + 180_000);
    heardClock(Number.NaN, T, T);
    expect(serverNow()).toBe(T + 180_000);
    heardClock(T + 20, T, T + 40); // put right
    expect(serverNow()).toBe(T);
});
