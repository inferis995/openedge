/**
 * The period a trend shows. Days, weeks and months are the plant's: whoever
 * looks at it from another country sees the plant's shift, not their own
 * morning. The browser's zone is never used here.
 */

/** Presets that follow the clock (their end is now) and calendar ones. */
export const ROLLING = {
    '5m': 5 * 60e3, '15m': 15 * 60e3, '30m': 30 * 60e3, '1h': 3600e3, '4h': 4 * 3600e3, '8h': 8 * 3600e3, '12h': 12 * 3600e3,
    '24h': 24 * 3600e3, '3d': 3 * 86400e3, '7d': 7 * 86400e3, '30d': 30 * 86400e3, '90d': 90 * 86400e3, '365d': 365 * 86400e3,
} as const;
export const CALENDAR = ['today', 'yesterday', 'week', 'lastweek', 'month', 'lastmonth'] as const;

export type RollingPreset = keyof typeof ROLLING;
export type CalendarPreset = (typeof CALENDAR)[number];
export type PeriodPreset = RollingPreset | CalendarPreset;

export type TrendPeriod = { preset: PeriodPreset } | { from: number; to: number }; // epoch ms

const isRolling = (s: string): s is RollingPreset => Object.keys(ROLLING).includes(s);

export const isPreset = (s: string | null | undefined): s is PeriodPreset =>
    !!s && (isRolling(s) || (CALENDAR as readonly string[]).includes(s));

/** The period ends now and goes on: it can be followed live. */
export const followsNow = (p: TrendPeriod): boolean =>
    'preset' in p && p.preset !== 'yesterday' && p.preset !== 'lastweek' && p.preset !== 'lastmonth';

/** A wall clock: what a calendar and a clock on the plant's wall show. */
export interface Wall { year: number; month: number; day: number; hour: number; minute: number; second: number }

const clocks = new Map<string, Intl.DateTimeFormat>();

/** What the clocks of a zone show at an instant. month is 1 to 12. */
export function toWall(ms: number, tz: string): Wall {
    let f = clocks.get(tz);
    if (!f) {
        f = new Intl.DateTimeFormat('en-US', {
            timeZone: tz, hourCycle: 'h23', year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', second: 'numeric',
        });
        clocks.set(tz, f);
    }
    const w = { year: 0, month: 0, day: 0, hour: 0, minute: 0, second: 0 };
    for (const { type, value } of f.formatToParts(ms)) {
        if (type in w) w[type as keyof Wall] = Number(value);
    }
    return w;
}

const asUtc = (w: Wall) => Date.UTC(w.year, w.month - 1, w.day, w.hour, w.minute, w.second);

/**
 * The instant at which the clocks of a zone show w. The hour that comes twice
 * when the clocks go back is the first one; the one that never comes when they
 * go forward is the hour after it. Days and months out of range carry over, as
 * in Date.
 */
export function fromWall(w: Wall, tz: string): number {
    const wall = asUtc(w);
    const offset = (at: number) => asUtc(toWall(at, tz)) - Math.floor(at / 1000) * 1000;
    // The offsets in force a day before and a day after: the change, if any, is between.
    const before = wall - offset(wall - 86400e3);
    if (before + offset(before) === wall) return before;
    const after = wall - offset(wall + 86400e3);
    return after + offset(after) === wall ? after : before;
}

const midnight = (w: Wall, days: number, tz: string) =>
    fromWall({ year: w.year, month: w.month, day: w.day + days, hour: 0, minute: 0, second: 0 }, tz);

/** From when to when, now. A period under way ends now. */
export function resolvePeriod(p: TrendPeriod, now: number, tz: string): { from: number; to: number } {
    if (!('preset' in p)) return { from: p.from, to: p.to };
    if (isRolling(p.preset)) return { from: now - ROLLING[p.preset], to: now };
    const w = toWall(now, tz);
    const monday = -((new Date(Date.UTC(w.year, w.month - 1, w.day)).getUTCDay() + 6) % 7);
    switch (p.preset) {
        case 'today': return { from: midnight(w, 0, tz), to: now };
        case 'yesterday': return { from: midnight(w, -1, tz), to: midnight(w, 0, tz) };
        case 'week': return { from: midnight(w, monday, tz), to: now };
        case 'lastweek': return { from: midnight(w, monday - 7, tz), to: midnight(w, monday, tz) };
        case 'month': return { from: midnight({ ...w, day: 1 }, 0, tz), to: now };
        case 'lastmonth': return { from: midnight({ ...w, month: w.month - 1, day: 1 }, 0, tz), to: midnight({ ...w, day: 1 }, 0, tz) };
    }
}

const DAY = 86400e3;

/** One period of the same length back or forward, never beyond now; a whole number of days keeps the time of day. */
export function shiftPeriod(p: { from: number; to: number }, by: -1 | 1, now: number, tz: string): { from: number; to: number } {
    const span = p.to - p.from;
    const days = Math.round(span / DAY);
    const move = (t: number) => {
        if (days >= 1 && Math.abs(span - days * DAY) <= 3600e3) {
            const w = toWall(t, tz);
            return fromWall({ ...w, day: w.day + by * days }, tz) + (t % 1000);
        }
        return t + by * span;
    };
    const from = move(p.from), to = move(p.to);
    return by > 0 && to > now ? { from: now - span, to: now } : { from, to };
}
