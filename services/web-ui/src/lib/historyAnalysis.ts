import type { HistoryAnalysis, HistoryReport, TimeInState } from '@/api/history';
import {
    formatClock, formatDay, formatDerived, formatDuration, formatLocale, formatNumber, formatValue, integralUnit, isState, isText,
    looksLikeCounter, MISSING, valueDecimals, withUnit,
} from '@/lib/historyFormat';

/**
 * The figures of an analysis as the panels write them. All of them come from
 * the server: here they are only put in order and in words.
 */

/** The analysis covers this many tags at once. */
export const MAX_ANALYSED = 50;

export const STATISTICS = [
    'average', 'min', 'max', 'stddev', 'delta', 'increase', 'integral', 'slope', 'percent_good', 'silence', 'readings',
] as const;
export type Statistic = (typeof STATISTICS)[number];

export interface StatisticCell {
    text: string;
    /** When it was, for the lowest and the highest value. */
    at?: number;
    /** Not to be trusted, or to look at. */
    warn?: boolean;
    /** Readings without a usable value, beside their number. */
    bad?: number;
}

const signed = (v: number | null, text: string) => (v !== null && v > 0 ? `+${text}` : text);

/** Under this part of the time with data an average speaks of something else than the period. */
const ENOUGH = 90;

export function statistic(id: Statistic, a: HistoryAnalysis, lang: string, hours: string): StatisticCell {
    const none = { text: MISSING };
    const measure = !isState(a);
    switch (id) {
        case 'average': return measure ? { text: formatDerived(a.average, a.decimals, lang) } : none;
        case 'min': return isText(a) ? none : { text: formatValue(a.min, a, lang), at: a.min === null ? undefined : a.min_at };
        case 'max': return isText(a) ? none : { text: formatValue(a.max, a, lang), at: a.max === null ? undefined : a.max_at };
        case 'stddev': return measure ? { text: formatDerived(a.stddev, a.decimals, lang) } : none;
        case 'delta': return measure ? { text: signed(a.delta, formatNumber(a.delta, valueDecimals(a), lang)) } : none;
        case 'increase': return looksLikeCounter(a, a) ? { text: formatNumber(a.increase, valueDecimals(a), lang) } : none;
        case 'integral': {
            if (!measure || looksLikeCounter(a, a) || a.integral === null) return none;
            const { unit, factor } = integralUnit(a.unit, hours);
            return { text: withUnit(formatNumber(a.integral * factor, a.decimals, lang), unit) };
        }
        case 'slope': return measure ? { text: signed(a.slope_per_hour, formatDerived(a.slope_per_hour, a.decimals, lang)) } : none;
        case 'percent_good': return a.percent_good === null ? none
            : { text: `${a.percent_good.toLocaleString(formatLocale(lang), { maximumFractionDigits: 1 })}%`, warn: a.percent_good < ENOUGH };
        case 'silence': return { text: formatDuration(a.longest_silence_seconds, lang) };
        case 'readings': return { text: formatNumber(a.readings, 0, lang), ...(a.bad_readings > 0 && { bad: a.bad_readings }) };
    }
}

/** The statistics that say something about at least one of the tags. */
export const usefulStatistics = (tags: HistoryAnalysis[], lang: string): Statistic[] =>
    STATISTICS.filter((id) => (id !== 'increase' && id !== 'integral') || tags.some((a) => statistic(id, a, lang, '').text !== MISSING));

/** An instant as short as the period allows: the day only when there is more than one. */
export function shortInstant(ms: number, p: { from: number; to: number }, tz: string, lang: string): string {
    const day = formatDay(ms, tz, lang);
    if (formatDay(p.from, tz, lang) === formatDay(p.to, tz, lang)) return formatClock(ms, tz, lang, 'second');
    const years = formatDay(p.from, tz, lang).slice(6) !== formatDay(p.to, tz, lang).slice(6);
    return `${years ? day : day.slice(0, 5)} ${formatClock(ms, tz, lang, p.to - p.from < 2 * 86400e3 ? 'second' : 'minute')}`;
}

/** Rows and columns as text a spreadsheet takes from the clipboard. */
export const toTabs = (rows: string[][]) =>
    rows.map((r) => r.map((c) => c.replace(/[\t\n\r\u00a0]+/g, ' ')).join('\t')).join('\n');

/** The states in the order of their values, so that each keeps its colour from a period to the next. */
export const statesInOrder = (states: TimeInState[]): TimeInState[] =>
    [...states].sort((a, b) => (a.value ?? Infinity) - (b.value ?? Infinity));

/** Two tags of the comparison, whichever of them the server put first. */
export function pairOf(report: HistoryReport, x: number, y: number) {
    const c = report.correlations?.find((k) => (k.a === x && k.b === y) || (k.a === y && k.b === x));
    if (!c) return undefined;
    // By how many seconds y comes after x.
    return { r: c.r, points: c.points, best_r: c.best_r, lag: c.a === x ? c.best_lag_seconds : -c.best_lag_seconds || 0 };
}

/** How strong a correlation is, in words that are keys of historyTools.analysis.compare. */
export function correlationWord(r: number): 'none' | 'weak' | 'moderate' | 'strong' | 'very_strong' {
    const a = Math.abs(r);
    return a < 0.2 ? 'none' : a < 0.4 ? 'weak' : a < 0.7 ? 'moderate' : a < 0.9 ? 'strong' : 'very_strong';
}

/** A delay is worth saying when it makes two tags clearly more alike, and alike at all. */
export const delayMatters = (p: { r: number | null; best_r: number | null; lag: number }) =>
    p.lag !== 0 && p.best_r !== null && Math.abs(p.best_r) >= 0.4 && Math.abs(p.best_r) - Math.abs(p.r ?? 0) >= 0.05;

/** The pairs of averages that both tags have, oldest first. */
export function pointsOf(report: HistoryReport, x: number, y: number): { time: number; x: number; y: number }[] {
    const a = report.tags.find((t) => t.id === x)?.trace ?? [], b = report.tags.find((t) => t.id === y)?.trace ?? [];
    return report.times.flatMap((time, i) => {
        const vx = a[i] ?? null, vy = b[i] ?? null;
        return vx === null || vy === null ? [] : [{ time, x: vx, y: vy }];
    });
}

/** Round numbers that cover a range, about `about` of them. */
export function niceTicks(lo: number, hi: number, about = 5): number[] {
    if (!(hi > lo)) {
        const pad = Math.abs(lo) * 0.05 || 1;
        return niceTicks(lo - pad, lo + pad, about);
    }
    const rough = (hi - lo) / about, base = 10 ** Math.floor(Math.log10(rough));
    const step = [1, 2, 2.5, 5, 10].map((m) => m * base).find((s) => s >= rough * 0.999) ?? 10 * base;
    const out: number[] = [];
    for (let k = Math.floor(lo / step + 1e-9); ; k++) {
        out.push(Number((k * step).toPrecision(12)));
        if (k * step >= hi - step * 1e-9) return out;
    }
}
