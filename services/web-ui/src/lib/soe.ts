// Helpers of the sequence of events (docs/modules/SOE.md): its times are at
// microsecond resolution, which a JavaScript Date (milliseconds) loses, so
// the sub-second digits are read from the timestamp's text.

/** The fraction of a second of an RFC 3339 time, as six digits (µs). */
export function microDigits(iso: string): string {
    const m = /\.(\d+)/.exec(iso);
    return ((m?.[1] ?? '') + '000000').slice(0, 6);
}

const pad = (n: number, w = 2) => String(n).padStart(w, '0');

/** A time on the browser's clock to the microsecond: 2026-12-12 10:00:00.000250. */
export function formatMicro(iso: string, withDate = true): string {
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return iso;
    const time = `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${microDigits(iso)}`;
    return withDate ? `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${time}` : time;
}

/** A delay in µs as milliseconds with three decimals: +1.250 ms. */
export function formatDelta(us: number): string {
    return `+${(us / 1000).toFixed(3)} ms`;
}

/** A datetime-local input's value (local clock) as RFC 3339 in UTC. */
export function localInputToIso(v: string): string {
    const d = new Date(v);
    return Number.isNaN(d.getTime()) ? '' : d.toISOString();
}

/** An instant as a datetime-local input's value (local clock, seconds). */
export function isoToLocalInput(d: Date): string {
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}
