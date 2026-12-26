// Days as the energy API wants them: "YYYY-MM-DD", the end of a period excluded.
import type { Period } from '@/api/energy';
import { numberOrNull } from '@/lib/numbers';

const DAY = 86_400_000;
const utc = (day: string) => new Date(`${day}T00:00:00Z`);
const iso = (d: Date) => d.toISOString().slice(0, 10);

export function addDays(day: string, n: number): string {
    return iso(new Date(utc(day).getTime() + n * DAY));
}

/**
 * The period to compare with: the months before for whole months, else as many
 * days just before. A period still running is compared with the days it has had
 * so far, or the 5th of the month would always look like a saving.
 */
export function previousPeriod(p: Period, today: string): Period {
    const from = utc(p.from);
    const to = utc(p.to);
    const wholeMonths = from.getUTCDate() === 1 && to.getUTCDate() === 1;
    const months = (to.getUTCFullYear() - from.getUTCFullYear()) * 12 + to.getUTCMonth() - from.getUTCMonth();
    const start = wholeMonths
        ? iso(new Date(Date.UTC(from.getUTCFullYear(), from.getUTCMonth() - months, 1)))
        : addDays(p.from, -Math.round((to.getTime() - from.getTime()) / DAY));
    const elapsed = Math.round((utc(today).getTime() - from.getTime()) / DAY) + 1;
    if (elapsed < 1 || addDays(p.from, elapsed) >= p.to) return { from: start, to: p.from };
    const end = addDays(start, elapsed);
    return { from: start, to: end < p.from ? end : p.from };
}

/** The change in percent, null when there is nothing to compare with. */
export function changePct(now: number | null | undefined, before: number | null | undefined): number | null {
    return now == null || !before ? null : ((now - before) / before) * 100;
}

/** "24 dic": a day of the list. */
export function dayText(day: string, lang: string, o: Intl.DateTimeFormatOptions = { day: 'numeric', month: 'short' }): string {
    const d = new Date(`${day}T00:00:00`);
    return Number.isNaN(d.getTime()) ? day : d.toLocaleDateString(lang, o);
}

/**
 * The values typed one per line, "2026-12-24 12,5": the day, then a space, a
 * semicolon or a tab, then the number with a point or a comma. `bad` is the
 * first line that is not one, so nothing half read is saved.
 */
export function parseDayValues(text: string): { rows: { day: string; value: number }[]; bad: string | null } {
    const rows: { day: string; value: number }[] = [];
    for (const line of text.split('\n').map((l) => l.trim()).filter(Boolean)) {
        const m = line.match(/^(\d{4}-\d{2}-\d{2})[\s;,]+(-?\d+(?:[.,]\d+)?)$/);
        const value = m && numberOrNull(m[2]);
        if (!m || value === null) return { rows, bad: line };
        rows.push({ day: m[1], value });
    }
    return { rows, bad: null };
}
