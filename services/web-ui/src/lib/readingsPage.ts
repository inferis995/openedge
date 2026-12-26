import type { HistoryAnswer, HistorySeries, Quality, Reading } from '@/api/history';

/**
 * A page of the readings of some tags, side by side: a row for each instant at
 * which at least one of them was read. The server gives readings from a time
 * onwards; pages from the newest back are made of the same question.
 */

export interface ReadingsRow {
    time: number;
    /** By tag, in the order asked: undefined where the tag was not read then. */
    cells: ({ value: number | null; quality: Quality } | undefined)[];
}

export interface ReadingsPage {
    rows: ReadingsRow[];
    /** What the tags are, with the texts of this page. */
    tags: HistorySeries[];
    /** Of each tag, the last reading before the earliest of the page. */
    before: (Reading | undefined)[];
    /** Where the next page begins (oldest first) or ends (newest first); undefined: this is the last. */
    next?: number;
    /** Until when the latest reading of the page lasts: the next one, or the end of the period. */
    end: number;
    tz: string;
    now: number;
}

type Ask = (start: number, end: number, limit: number) => Promise<HistoryAnswer>;

/** The rows of an answer that are before `cut`, each with what was read then. */
function rowsOf(series: HistorySeries[], cut: number): ReadingsRow[] {
    const byTime = new Map<number, ReadingsRow>();
    series.forEach((s, i) => {
        s.times.forEach((time, k) => {
            if (time >= cut) return;
            let row = byTime.get(time);
            if (!row) byTime.set(time, row = { time, cells: Array(series.length).fill(undefined) });
            row.cells[i] = { value: s.columns.value[k], quality: s.quality?.[k] ?? 0 };
        });
    });
    return [...byTime.values()].sort((a, b) => a.time - b.time);
}

/** The instant from which a tag has more readings than were given: beyond it the rows would have holes. */
const cutOf = (series: HistorySeries[], end: number) => Math.min(end, ...series.map((s) => (s.truncated ? s.next : undefined) ?? end));

export async function oldestPage(ask: Ask, from: number, to: number, size: number): Promise<ReadingsPage> {
    const a = await ask(from, to, size);
    const cut = cutOf(a.series, to);
    let rows = rowsOf(a.series, cut), next = cut < to ? cut : undefined;
    if (rows.length > size) {
        next = rows[size].time;
        rows = rows.slice(0, size);
    }
    return { rows, tags: a.series, before: a.series.map((s) => s.before), next, end: next ?? to, tz: a.tz, now: a.now };
}

/** More than a page is asked at once: how dense the readings are is known only afterwards. */
const AT_ONCE = 5;

/** Makes the texts of an answer indexes in those collected so far. */
function mergeTexts(all: string[][], series: HistorySeries[]): HistorySeries[] {
    return series.map((s, i) => {
        if (!s.texts) return s;
        const known = all[i] ??= [];
        const at = s.texts.map((text) => {
            const k = known.indexOf(text);
            return k >= 0 ? k : known.push(text) - 1;
        });
        const moved = (v: number | null) => (v === null ? null : at[v]);
        return {
            ...s, texts: known, columns: { ...s.columns, value: s.columns.value.map(moved) },
            ...(s.before && { before: { ...s.before, value: moved(s.before.value) } }),
        };
    });
}

/**
 * The page that ends at `to`, newest first. It goes back a stretch at a time:
 * a shorter one where there are more readings than an answer takes, and
 * straight to the reading before, which every answer names, across a silence.
 * `span` is how long to begin with, such as the time the page before took.
 */
export async function newestPage(ask: Ask, from: number, to: number, size: number, span = 3600e3): Promise<ReadingsPage> {
    const texts: string[][] = [];
    let rows: ReadingsRow[] = []; // oldest first
    let until = to, back = Math.max(1, Math.round(span));
    let expected: number | undefined;
    for (;;) {
        const start = Math.max(from, until - back);
        const a = await ask(start, until, size * AT_ONCE);
        const cut = cutOf(a.series, until);
        if (cut < until && until - start > 1) {
            // As long as a page and a half takes, going by the readings that came.
            back = Math.max(1, Math.floor(Math.min((until - start) / 2, ((cut - start) * 1.5) / AT_ONCE)));
            continue;
        }
        const series = mergeTexts(texts, a.series);
        rows = [...rowsOf(series, until), ...rows];
        const previous = Math.max(...series.map((s) => s.before?.time ?? -Infinity));
        // Named by the answer before, and not among the readings: it is known only from the figures of
        // its day, and so is everything older. It would go on a day at a time to find nothing.
        const gone = expected !== undefined && !rows.some((r) => r.time === expected);
        if (rows.length < size && previous >= from && !gone) {
            // The spacing so far, the silence before the first of them included.
            const spacing = (to - previous) / (rows.length + 1);
            back = Math.max(1, Math.ceil(spacing * (size - rows.length) * 1.5));
            until = previous + 1;
            expected = previous;
            continue;
        }
        const older = rows.slice(0, -size);
        const shown = rows.slice(-size).reverse();
        return {
            rows: shown, tags: series, tz: a.tz, now: a.now, end: to,
            next: older.length > 0 || (previous >= from && !gone) ? shown[shown.length - 1]?.time : undefined,
            before: series.map((s, k) => {
                for (let j = older.length - 1; j >= 0; j--) {
                    const c = older[j].cells[k];
                    if (c) return { time: older[j].time, ...c };
                }
                return s.before;
            }),
        };
    }
}

/**
 * For each row of a page about one tag: the seconds since the reading before
 * it and, for a reading without a usable value, until when there was none.
 */
export function describeRows(page: ReadingsPage, newestFirst: boolean, tag = 0): { since: number | null; gapUntil: number | null }[] {
    const inTime = newestFirst ? [...page.rows].reverse() : page.rows;
    let last = page.before[tag]?.time ?? null;
    const out = inTime.map((r, i) => {
        const since = last === null ? null : (r.time - last) / 1000;
        last = r.time;
        return { since, gapUntil: r.cells[tag]?.value === null ? inTime[i + 1]?.time ?? page.end : null };
    });
    return newestFirst ? out.reverse() : out;
}

/** Two readings of the page are less than a second apart: the times need their thousandths. */
export const needsMs = (rows: { time: number }[]) =>
    rows.some((r, i) => i > 0 && Math.abs(r.time - rows[i - 1].time) < 1000);
