/**
 * The server's clock. A panel PC may be minutes off: the right edge of a live
 * chart, and up to when a value holds, are the server's now and not its own.
 */
let offset = 0;

/** An answer said what time it was there; asked and heard are this machine's. */
export function heardClock(now: number, asked: number, heard: number): void {
    if (Number.isFinite(now) && now > 0) offset = now - (asked + heard) / 2;
}

/** A few hundred milliseconds are the journey, not the clock. */
export const serverNow = (): number => Date.now() + (Math.abs(offset) < 500 ? 0 : Math.round(offset));
