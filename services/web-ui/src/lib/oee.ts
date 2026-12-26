import type { OEEFactor, OEEFigures, OEEHistoryRow, OEENote, OEESnapshot, OEESource } from '@/api/dashboard';
import type { StatusTone } from '@/lib/status';
import { fromWall, toWall } from '@/lib/trendPeriod';

/** How the OEE is read and written. The server works the figures out: here they are only told. */

export const OEE_FACTORS: OEEFactor[] = ['availability', 'performance', 'quality'];

/** Where the notch goes when no target is set. */
export const OEE_REFERENCE = 85;

/** Below this the figures are about too little of the time to be taken as they are. */
const WELL_KNOWN = 95;

export const MISSING = '–';

const locale = (lang: string | undefined) => (lang?.startsWith('it') ? 'it-IT' : 'en-GB');

export function formatNumber(v: number | null | undefined, decimals: number, lang: string): string {
    if (v === null || v === undefined || !Number.isFinite(v)) return MISSING;
    return v.toLocaleString(locale(lang), { minimumFractionDigits: decimals, maximumFractionDigits: decimals });
}

/** "76,7%"; a dash when it is not known. */
export function formatPercent(v: number | null | undefined, decimals: number, lang: string): string {
    const n = formatNumber(v, decimals, lang);
    return n === MISSING ? n : `${n}%`;
}

/** A window in hours for a translation: `count` picks the form, `hours` is what is written ("1,5"). */
export function windowHours(minutes: number, lang: string): { count: number; hours: string } {
    const count = minutes / 60;
    return { count, hours: formatNumber(count, Number.isInteger(count) ? 0 : 1, lang) };
}

/** "45 min", "4 h 53 min", "2 g 3 h": a time in minutes, in its two largest units. */
export function formatMinutes(minutes: number | null | undefined, lang: string): string {
    if (minutes === null || minutes === undefined || !Number.isFinite(minutes)) return MISSING;
    const day = lang.startsWith('it') ? 'g' : 'd';
    const two = (n: number, per: number, big: string, small: string) =>
        `${Math.floor(n / per)} ${big}${n % per ? ` ${n % per} ${small}` : ''}`;
    const whole = Math.round(minutes);
    if (whole < 60) return minutes > 0 && whole === 0 ? '< 1 min' : `${whole} min`;
    if (whole < 48 * 60) return two(whole, 60, 'h', 'min');
    return two(Math.round(minutes / 60), 24, day, 'h');
}

/** Grey while it is where it should be, or while nobody said where that is. */
export const oeeTone = (oee: number | null | undefined, target: number | undefined): StatusTone =>
    (oee === null || oee === undefined || target === undefined || oee >= target ? 'neutral' : 'warning');

/** The factor that costs the most, when something is lost at all. */
export function worstFactor(o: Pick<OEEFigures, OEEFactor>): OEEFactor | null {
    let worst: OEEFactor | null = null;
    for (const f of OEE_FACTORS) {
        const v = o[f];
        if (v !== null && (worst === null || v < (o[worst] ?? 100))) worst = f;
    }
    return worst !== null && (o[worst] ?? 100) < 95 ? worst : null;
}

/** Why there is no OEE, as the end of a translation key. */
export function whyNoOee(o: { oee: number | null; unplanned?: boolean; planned_min?: number } & Partial<Record<`${OEEFactor}_source`, OEESource>>): 'off_shift' | 'not_set' | 'no_data' | null {
    if (o.unplanned || o.planned_min === 0) return 'off_shift';
    if (o.oee !== null) return null;
    // The quality alone is no OEE.
    const set = [o.availability_source, o.performance_source].some((s) => s && s !== 'none');
    return set ? 'no_data' : 'not_set';
}

/** What has to be told with the figures of a line: how much is known of its time, and what the server found odd. */
export function oeeRemarks(o: Pick<OEESnapshot, 'coverage' | 'notes' | 'oee' | 'unplanned'>): (OEENote | 'coverage')[] {
    if (o.unplanned || o.oee === null) return [];
    const partly = o.coverage !== null && o.coverage < WELL_KNOWN;
    return [...(partly ? ['coverage' as const] : []), ...(o.notes ?? [])];
}

/** How many pieces the good ones are out of, when it is known for part of the produced ones only. */
export function partlyChecked(o: Pick<OEEFigures, 'pieces_produced' | 'pieces_checked'>): number | null {
    if (!o.pieces_checked || o.pieces_produced === null) return null;
    return o.pieces_checked < 0.99 * o.pieces_produced ? o.pieces_checked : null;
}

export interface OEETrendPoint extends Record<'oee' | OEEFactor, number | null> {
    at: number;
    /** null: a stretch the history says nothing about, such as a night without a shift. */
    row: OEEHistoryRow | null;
}

/** The rows of a history as the points of a chart: what is not known, or not there, is a hole in the line. */
export function trendPoints(rows: OEEHistoryRow[]): OEETrendPoint[] {
    const out: OEETrendPoint[] = [];
    let end = Infinity;
    for (const row of rows) {
        const at = Date.parse(row.bucket_start);
        if (at > end) out.push({ at: end, row: null, oee: null, availability: null, performance: null, quality: null });
        out.push({ at, row, oee: row.oee, availability: row.availability, performance: row.performance, quality: row.quality });
        end = row.bucket_end ? Date.parse(row.bucket_end) : Infinity;
    }
    return out;
}

/** Between two holes a line has nothing to join: such a point is drawn as a dot. */
export const standsAlone = (points: OEETrendPoint[], i: number, key: 'oee' | OEEFactor): boolean =>
    points[i]?.[key] != null && points[i - 1]?.[key] == null && points[i + 1]?.[key] == null;

export interface ShiftGrid {
    shifts: { id: number; name: string }[];
    /** The latest first. */
    days: { date: string; cells: (OEEHistoryRow | undefined)[] }[];
}

/** The shifts of a period by day: a column for each shift, in the order of the day they begin in. */
export function shiftGrid(rows: OEEHistoryRow[], tz: string): ShiftGrid {
    const startOf = (r: OEEHistoryRow) => {
        const w = toWall(Date.parse(r.bucket_start), tz);
        return w.hour * 60 + w.minute;
    };
    const shifts = new Map<number, { id: number; name: string; start: number }>();
    const days = new Map<string, Map<number, OEEHistoryRow>>();
    for (const r of rows) {
        const id = r.shift_id ?? 0;
        if (!shifts.has(id)) shifts.set(id, { id, name: r.shift_name ?? '', start: startOf(r) });
        let day = days.get(r.date);
        if (!day) days.set(r.date, day = new Map());
        day.set(id, r);
    }
    const columns = [...shifts.values()].sort((a, b) => a.start - b.start || a.id - b.id);
    return {
        shifts: columns.map(({ id, name }) => ({ id, name })),
        days: [...days.keys()].sort().reverse().map((date) => ({ date, cells: columns.map((c) => days.get(date)?.get(c.id)) })),
    };
}

/** "gio 24/12": a day of the plant, which has no zone. */
export const dayOf = (date: string, lang: string, options: Intl.DateTimeFormatOptions = { weekday: 'short', day: '2-digit', month: '2-digit' }): string =>
    new Date(`${date}T00:00:00Z`).toLocaleDateString(locale(lang), { ...options, timeZone: 'UTC' });

/** An instant on the plant's clock. */
export const onClock = (at: number | string, tz: string, lang: string, options: Intl.DateTimeFormatOptions): string =>
    new Intl.DateTimeFormat(locale(lang), { timeZone: tz, hourCycle: 'h23', ...options }).format(new Date(at));

/** Which hour, day or shift a row is, on the plant's clock. */
export function rowTitle(r: OEEHistoryRow, tz: string, lang: string): string {
    const day = dayOf(r.date, lang);
    if (r.bucket_size === 'day' || !r.bucket_end) return day;
    const clock = (at: string) => onClock(at, tz, lang, { hour: '2-digit', minute: '2-digit' });
    return `${day}, ${clock(r.bucket_start)}–${clock(r.bucket_end)}`;
}

/** What a factor was worked out from. */
export const factorSource = (o: OEESnapshot, f: OEEFactor): OEESource => o[`${f}_source`];

/** Whether the plant's clock and that of whoever is looking show different times. */
export function clocksDiffer(tz: string, at: number, mine = Intl.DateTimeFormat().resolvedOptions().timeZone): boolean {
    return JSON.stringify(toWall(at, tz)) !== JSON.stringify(toWall(at, mine || 'UTC'));
}

/** The periods of the analyses: their first day is a whole one of the plant, today is the last. */
export const OEE_PERIODS = {
    '24h': { from: 'now-24h', bucket: 'hour' },
    '7d': { from: 'today-6d', bucket: 'hour' },
    '30d': { from: 'today-29d', bucket: 'day' },
    '90d': { from: 'today-89d', bucket: 'day' },
} as const;

export type OEEPeriodName = keyof typeof OEE_PERIODS;

/**
 * Where the times are written under a chart, at most about so many: the
 * plant's midnights, or its round hours when the chart is of a day or so.
 */
export function timeTicks(from: number, to: number, tz: string, most: number): number[] {
    const first = toWall(from, tz);
    const hours = (to - from) / 3600e3;
    const every = hours > 36 ? 24 * Math.ceil(hours / 24 / most) : [1, 2, 3, 4, 6, 8].find((h) => hours / h <= most) ?? 12;
    const out: number[] = [];
    for (let hour = 0, at = from; at <= to; hour += every) {
        at = fromWall({ ...first, hour, minute: 0, second: 0 }, tz);
        if (at >= from && at <= to) out.push(at);
    }
    return out;
}

/** What is written at such a time: the day at midnight, else the hour. */
export const tickLabel = (at: number, tz: string, lang: string): string =>
    onClock(at, tz, lang, toWall(at, tz).hour === 0 ? { day: 'numeric', month: 'short' } : { hour: '2-digit', minute: '2-digit' });

/** A list a few at a time. */
export const pagesOf = <T>(list: T[], per: number): T[][] =>
    Array.from({ length: Math.ceil(list.length / per) }, (_, i) => list.slice(i * per, (i + 1) * per));
