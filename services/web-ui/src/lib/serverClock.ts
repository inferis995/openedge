/**
 * The server's clock. A panel PC may be minutes off: the right edge of a live
 * chart, and up to when a value holds, are the server's now and not its own.
 */
let offset = 0;

/**
 * An answer said what time it was there, at some moment between asked and heard
 * (this machine's). Kept as it was while that can be true: how long an answer
 * takes is the journey, not the clock.
 */
export function heardClock(now: number, asked: number, heard: number): void {
    if (!Number.isFinite(now) || now <= 0) return;
    const least = now - heard, most = now - asked;
    if (offset < least || offset > most) offset = Math.round((least + most) / 2);
}

export const serverNow = (): number => Date.now() + offset;
