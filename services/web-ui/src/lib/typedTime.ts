import { fromWall, toWall, type Wall } from '@/lib/trendPeriod';

/**
 * Dates and times as people type them: 24/12/2026, 24/12, 24.12.26; 8, 8:30,
 * 0830. The day comes before the month and hours go from 0 to 24.
 */

export type Day = Pick<Wall, 'year' | 'month' | 'day'>;
export type Clock = Pick<Wall, 'hour' | 'minute' | 'second'>;

const two = (n: number) => String(n).padStart(2, '0');

export const typedDay = (d: Day) => `${two(d.day)}/${two(d.month)}/${d.year}`;

export const typedClock = (c: Clock, seconds = true) => `${two(c.hour)}:${two(c.minute)}${seconds && c.second ? `:${two(c.second)}` : ''}`;

const real = (year: number, month: number, day: number): Day | null => {
    const d = new Date(Date.UTC(year, month - 1, day));
    return month >= 1 && month <= 12 && d.getUTCDate() === day && d.getUTCMonth() === month - 1 ? { year, month, day } : null;
};

/** The year may be left out: it is the last such day, not one that is still to come. */
export function readDay(text: string, today: Day): Day | null {
    const s = text.trim();
    let m = /^(\d{4})-(\d{1,2})-(\d{1,2})$/.exec(s);
    if (m) return real(+m[1], +m[2], +m[3]);
    m = /^(\d{1,2})[/.\- ](\d{1,2})(?:[/.\- ](\d{2}|\d{4}))?$/.exec(s) ?? /^(\d{2})(\d{2})(\d{4}|\d{2})$/.exec(s);
    if (!m) return null;
    const day = +m[1], month = +m[2];
    if (m[3]) return real(m[3].length === 2 ? 2000 + +m[3] : +m[3], month, day);
    const later = month > today.month || (month === today.month && day > today.day);
    return real(later ? today.year - 1 : today.year, month, day);
}

export function readClock(text: string): Clock | null {
    const s = text.trim().toLowerCase();
    const m = /^(\d{1,2})(?:[:.,h ](\d{1,2}))?(?:[:.,](\d{1,2}))?h?$/.exec(s) ?? /^(\d{1,2})(\d{2})$/.exec(s) ?? /^(\d{2})(\d{2})(\d{2})$/.exec(s);
    if (!m) return null;
    const hour = +m[1], minute = +(m[2] ?? 0), second = +(m[3] ?? 0);
    if (minute > 59 || second > 59 || hour > 24 || (hour === 24 && minute + second > 0)) return null;
    return { hour, minute, second };
}

export interface TypedPeriod { startDay: string; startClock: string; endDay: string; endClock: string }
export type TypedField = keyof TypedPeriod;
/** i18n keys under historyTools.period. */
export type TypedError = 'bad_day' | 'bad_clock' | 'end_before_start' | 'too_early' | 'starts_later';

/** A period as text for the four fields; its seconds only when it is so short that they matter. */
export function typePeriod(p: { from: number; to: number }, tz: string): TypedPeriod {
    const a = toWall(p.from, tz), b = toWall(p.to, tz);
    const seconds = p.to - p.from < 3600e3;
    return { startDay: typedDay(a), startClock: typedClock(a, seconds), endDay: typedDay(b), endClock: typedClock(b, seconds) };
}

/**
 * The period that was typed, or what is wrong with it and at which field. An
 * end whose text was not touched keeps its fractions of a second (`shown` is
 * what the fields were filled with): opening and applying changes nothing.
 */
export function readPeriod(
    typed: TypedPeriod, shown: { from: number; to: number }, now: number, tz: string,
): { period: { from: number; to: number } } | { errors: Partial<Record<TypedField, TypedError>> } {
    const today = toWall(now, tz);
    const before = typePeriod(shown, tz);
    const errors: Partial<Record<TypedField, TypedError>> = {};
    const read = (day: 'startDay' | 'endDay', clock: 'startClock' | 'endClock', same: number): number => {
        if (typed[day] === before[day] && typed[clock] === before[clock]) return same;
        const d = readDay(typed[day], today), c = readClock(typed[clock]);
        if (!d) errors[day] = 'bad_day';
        else if (d.year < 1970) errors[day] = 'too_early';
        if (!c) errors[clock] = 'bad_clock';
        return d && c ? fromWall({ ...d, ...c }, tz) : NaN;
    };
    const from = read('startDay', 'startClock', shown.from), to = read('endDay', 'endClock', shown.to);
    if (Object.keys(errors).length === 0) {
        // The field to correct: the day, unless it is the same day.
        if (to <= from) errors[toWall(to, tz).day === toWall(from, tz).day && from - to < 86400e3 ? 'endClock' : 'endDay'] = 'end_before_start';
        else if (from >= now) errors.startDay = 'starts_later';
    }
    return Object.keys(errors).length ? { errors } : { period: { from, to } };
}
