// The band calendar (F1/F2/F3 and the like, internal/reports/bands.go) as a
// week of hours a person can paint, and back to the rules the server reads.
//
// The grid is 7 days (1 = Monday … 7 = Sunday) × 24 hours; each cell holds
// the band of that hour. Rules map to the grid when they start and end on
// the hour and apply to every month; anything finer (07:30, summer-only
// rules) is still kept exactly, in the JSON, and the grid says it cannot
// show it rather than rounding it away.
import type { BandRule, Calendar } from '@/api/reports';

export const DAYS = [1, 2, 3, 4, 5, 6, 7] as const;
export const HOURS = Array.from({ length: 24 }, (_, h) => h);

/** grid[d][h]: the band of weekday d+1 at hour h. */
export type BandGrid = string[][];

function clock(s: string): number | null {
    const m = /^(\d{1,2}):(\d{2})$/.exec(s.trim());
    if (!m) return null;
    const h = Number(m[1]);
    const min = Number(m[2]);
    if (h > 24 || min > 59 || (h === 24 && min !== 0)) return null;
    return h * 60 + min;
}

const hh = (h: number) => `${String(h).padStart(2, '0')}:00`;

/** Whether every rule fits the hourly grid (whole hours, all months). */
export function gridCompatible(cal: Calendar): boolean {
    return (cal.rules ?? []).every((r) => {
        const a = clock(r.from);
        const b = clock(r.to);
        return a !== null && b !== null && a % 60 === 0 && b % 60 === 0 && a < b && !(r.months && r.months.length > 0);
    });
}

/** The week as the server computes it: the first rule that covers an hour wins, the default band elsewhere. */
export function gridFromCalendar(cal: Calendar): BandGrid {
    const grid: BandGrid = DAYS.map(() => HOURS.map(() => cal.default_band));
    const done: boolean[][] = DAYS.map(() => HOURS.map(() => false));
    for (const r of cal.rules ?? []) {
        const a = clock(r.from);
        const b = clock(r.to);
        if (a === null || b === null) continue;
        const days = r.days && r.days.length > 0 ? r.days : [...DAYS];
        for (const d of days) {
            if (d < 1 || d > 7) continue;
            for (const h of HOURS) {
                // An hour belongs to the rule when the rule covers its first minute.
                if (h * 60 >= a && h * 60 < b && !done[d - 1][h]) {
                    grid[d - 1][h] = r.band;
                    done[d - 1][h] = true;
                }
            }
        }
    }
    return grid;
}

/**
 * The rules of a grid: each day's runs of a band other than the default,
 * then the days with the same run merged into one rule ("Mon–Fri 08–19 F1").
 */
export function rulesFromGrid(grid: BandGrid, defaultBand: string): BandRule[] {
    const runs = new Map<string, { from: number; to: number; band: string; days: number[] }>();
    const order: string[] = [];
    grid.forEach((hours, di) => {
        let h = 0;
        while (h < 24) {
            const band = hours[h];
            let end = h + 1;
            while (end < 24 && hours[end] === band) end++;
            if (band !== defaultBand) {
                const key = `${h}|${end}|${band}`;
                let run = runs.get(key);
                if (!run) {
                    run = { from: h, to: end, band, days: [] };
                    runs.set(key, run);
                    order.push(key);
                }
                run.days.push(di + 1);
            }
            h = end;
        }
    });
    return order.flatMap((k) => {
        const r = runs.get(k);
        if (!r) return [];
        const rule: BandRule = { from: hh(r.from), to: hh(r.to), band: r.band };
        if (r.days.length < 7) rule.days = r.days;
        return rule;
    });
}

/** The calendar with its rules rewritten from the grid; everything else (bands, holidays) untouched. */
export function calendarWithGrid(cal: Calendar, grid: BandGrid): Calendar {
    return { ...cal, rules: rulesFromGrid(grid, cal.default_band) };
}

/** Hours per band in a week, for the legend ("F1 55 h"). */
export function hoursByBand(grid: BandGrid): Record<string, number> {
    const out: Record<string, number> = {};
    for (const day of grid) for (const b of day) out[b] = (out[b] ?? 0) + 1;
    return out;
}

/** A date for the holidays list: "MM-DD" every year or "YYYY-MM-DD" once; null when it is neither. */
export function parseHoliday(s: string): { kind: 'fixed' | 'dates'; value: string } | null {
    const v = s.trim();
    if (/^\d{4}-\d{2}-\d{2}$/.test(v)) {
        const d = new Date(`${v}T00:00:00Z`);
        return !Number.isNaN(d.getTime()) && d.toISOString().slice(0, 10) === v ? { kind: 'dates', value: v } : null;
    }
    if (/^\d{2}-\d{2}$/.test(v)) {
        const d = new Date(`2024-${v}T00:00:00Z`);
        return !Number.isNaN(d.getTime()) && d.toISOString().slice(5, 10) === v ? { kind: 'fixed', value: v } : null;
    }
    return null;
}

/** The series of a chart, then the same lighter: as the printed report colours them (internal/reports/pdf.go). design-ok: data for the report and a colour input, which want a hex. */
const BAND_COLORS = ['#0074b9', '#d57113', '#00a692', '#64399d', '#835a00', '#af4687', '#7ab4db', '#eab282', '#78cec3', '#ad95cb', '#bea778', '#d59dc0'];

/** A default colour for a band without one, by position. */
export function bandColor(cal: Calendar, key: string): string {
    const b = cal.bands.find((x) => x.key === key);
    if (b?.color) return b.color;
    const i = Math.max(0, cal.bands.findIndex((x) => x.key === key));
    return BAND_COLORS[i % BAND_COLORS.length];
}

/** A calendar's JSON, or null when it is not one (the editor then shows the text). */
export function parseCalendar(json: string): Calendar | null {
    try {
        const c = JSON.parse(json) as Calendar;
        if (!c || !Array.isArray(c.bands) || !Array.isArray(c.rules) || c.bands.length === 0) return null;
        return { ...c, holidays: c.holidays ?? {} };
    } catch {
        return null;
    }
}
