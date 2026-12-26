import { fromWall, shiftPeriod, toWall, type TrendPeriod } from './trendPeriod';
import type { Compare } from './trendView';

/**
 * Another period laid over the one on screen. "A week before" is the same time
 * of the same day of the week, also when the clocks changed in between: by the
 * calendar of the plant, not by 168 hours.
 */
export interface Comparison {
    from: number;
    to: number;
    /** Where an instant of the other period falls on this one. */
    place: (t: number) => number;
    /** The instant of the other period under one of this. */
    under: (t: number) => number;
}

const DAY = 86400e3;

export const addDays = (t: number, days: number, tz: string): number => {
    const w = toWall(t, tz);
    return fromWall({ ...w, day: w.day + days }, tz) + (((t % 1000) + 1000) % 1000);
};

const civil = (t: number, tz: string) => {
    const w = toWall(t, tz);
    return Date.UTC(w.year, w.month - 1, w.day) / DAY;
};

/** The same day some months before, or the last of that month. */
function monthsBefore(t: number, months: number, tz: string): number {
    const w = toWall(t, tz);
    const last = new Date(Date.UTC(w.year, w.month - months, 0)).getUTCDate();
    return Date.UTC(w.year, w.month - 1 - months, Math.min(w.day, last)) / DAY;
}

/** How many days earlier (negative) the other period is, null when it is not a matter of days. */
function daysOf(mode: Compare, from: number, to: number, preset: string | undefined, tz: string): number | null {
    switch (mode) {
        case 'off': return null;
        case '1d': return -1;
        case '7d': return -7;
        case '1mo': return monthsBefore(from, 1, tz) - civil(from, tz);
        case '1y': return monthsBefore(from, 12, tz) - civil(from, tz);
        case 'prev': {
            // Before today comes yesterday, up to the same hour.
            if (preset === 'today' || preset === 'yesterday') return -1;
            if (preset === 'week' || preset === 'lastweek') return -7;
            if (preset === 'month' || preset === 'lastmonth') return daysOf('1mo', from, to, undefined, tz);
            const days = Math.round((to - from) / DAY);
            return days >= 1 && Math.abs(to - from - days * DAY) <= 3600e3 ? -days : null;
        }
        default: return Date.parse(`${mode}T00:00:00Z`) / DAY - civil(from, tz);
    }
}

/**
 * The shift of every instant of [from, to] when it is moved by days: it changes
 * only where the clocks do, so it is worked out there and not for every reading.
 */
function dayShift(from: number, to: number, days: number, tz: string): (t: number) => number {
    const shift = (t: number) => addDays(t, days, tz) - t;
    const until: number[] = [], by: number[] = [shift(from)];
    const n = Math.min(2000, Math.max(1, Math.ceil((to - from) / (6 * 3600e3))));
    let a = from;
    for (let i = 1; i <= n; i++) {
        const b = from + ((to - from) * i) / n;
        const s = shift(b);
        if (s !== by[by.length - 1]) {
            let lo = a, hi = b;
            while (hi - lo > 1) {
                const mid = Math.floor((lo + hi) / 2);
                if (shift(mid) === by[by.length - 1]) lo = mid; else hi = mid;
            }
            until.push(hi);
            by.push(s);
        }
        a = b;
    }
    return t => {
        let i = 0;
        while (i < until.length && t >= until[i]) i++;
        return t + by[i];
    };
}

export function comparison(mode: Compare, window: { from: number; to: number }, period: TrendPeriod, now: number, tz: string): Comparison | null {
    if (mode === 'off') return null;
    const { from, to } = window;
    const days = daysOf(mode, from, to, 'preset' in period ? period.preset : undefined, tz);
    if (days === 0) return null;
    if (days === null) {
        const p = shiftPeriod(window, -1, now, tz);
        const by = from - p.from;
        return { ...p, place: t => t + by, under: t => t - by };
    }
    const lo = addDays(from, days, tz), hi = addDays(to, days, tz);
    const margin = 2 * 3600e3;
    return {
        from: lo, to: hi,
        place: dayShift(lo - margin, hi + margin, -days, tz),
        under: dayShift(from - margin, to + margin, days, tz),
    };
}
