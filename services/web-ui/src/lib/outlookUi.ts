import type { StatusTone } from '@/lib/status';
import type { TFunction } from 'i18next';
import type { Outlook, OutlookTrust, Question, QuestionInput } from '@/api/outlook';

/** Words and numbers of the predictions weeks ahead, shared by the cards, the list and the guided question. */

const HOUR = 3600e3;
const DAY = 24 * HOUR;

export const outlookKeys = {
    upcoming: (org: number | null) => ['forecast-upcoming', org] as const,
    questions: (org: number | null) => ['forecast-questions', org] as const,
};

/** The word says how far to trust it; colour is left for what asks for somebody. */
export const TRUST_TONE: Record<OutlookTrust, StatusTone> = {
    high: 'good', medium: 'neutral', low: 'neutral',
};

/** An amount as a person says it: no more digits than it deserves. */
export function amount(v: number | undefined, unit: string | undefined, lang: string): string {
    if (v === undefined || !Number.isFinite(v)) return '–';
    const a = Math.abs(v);
    const n = v.toLocaleString(lang, a > 0 && a < 1 ? { maximumSignificantDigits: 2 } : { maximumFractionDigits: a >= 100 ? 0 : a >= 10 ? 1 : 2 });
    return unit ? `${n} ${unit === 'EUR' ? '€' : unit}` : n;
}

/** A target as it was asked: every digit of it. */
export const exactly = (v: number, unit: string | undefined, lang: string) =>
    `${v.toLocaleString(lang, { maximumFractionDigits: 6 })}${unit ? ` ${unit === 'EUR' ? '€' : unit}` : ''}`;

/** An amount of money; the currency is free text in the tariffs ("€" as well as "EUR"). */
export function money(v: number | undefined, currency: string, lang: string): string {
    if (v === undefined || !/^[A-Za-z]{3}$/.test(currency)) return amount(v, currency, lang);
    return v.toLocaleString(lang, { style: 'currency', currency: currency.toUpperCase(), maximumFractionDigits: 0 });
}

/**
 * A number as people type it in their language: "10.000" is ten thousand in
 * Italian and "10,000" in English, but "12.5" and "12,5" are twelve and a half
 * in both. null when it is not a number.
 */
export function readNumber(text: string, lang: string): number | null {
    const s = text.replace(/[\s'’]/g, '');
    const decimal = (1.5).toLocaleString(lang).includes(',') ? ',' : '.';
    const [g, d] = decimal === ',' ? ['\\.', ','] : [',', '\\.'];
    if (new RegExp(`^[-+]?[1-9]\\d{0,2}(${g}\\d{3})+(${d}\\d*)?$`).test(s)) {
        return Number(s.replace(new RegExp(g, 'g'), '').replace(',', '.'));
    }
    return /^[-+]?(\d+[.,]?\d*|[.,]\d+)$/.test(s) ? Number(s.replace(',', '.')) : null;
}

const startOfDay = (ms: number) => new Date(ms).setHours(0, 0, 0, 0);
/** Midnights between two moments, counted on the calendar (clock changes included). */
const daysBetween = (from: number, to: number) => Math.round((startOfDay(to) - startOfDay(from)) / DAY);

/** "in 3 hours", "tomorrow", "in 5 days", "in 3 weeks", "in 4 months": as precise as a prediction can be. */
export function inWords(iso: string, lang: string, now: number): string {
    const ms = Date.parse(iso) - now;
    const rtf = new Intl.RelativeTimeFormat(lang, { numeric: 'auto' });
    if (Math.abs(ms) < HOUR) return rtf.format(Math.round(ms / 60e3), 'minute');
    if (Math.abs(ms) < DAY) return rtf.format(Math.round(ms / HOUR), 'hour');
    const days = daysBetween(now, now + ms);
    if (Math.abs(days) < 14) return rtf.format(days, 'day');
    if (Math.abs(days) < 60) return rtf.format(Math.round(days / 7), 'week');
    return rtf.format(Math.round(days / 30.4), 'month');
}

/** The date: with the hour when it is within two days, with the year when it is another one. */
export function dayText(iso: string, lang: string, now: number, long = false): string {
    const d = new Date(iso);
    const near = Math.abs(d.getTime() - now) < 2 * DAY;
    return d.toLocaleString(lang, {
        weekday: long || near ? (long ? 'long' : 'short') : undefined,
        day: 'numeric', month: long ? 'long' : 'short',
        year: d.getFullYear() === new Date(now).getFullYear() ? undefined : 'numeric',
        ...(near ? { hour: '2-digit', minute: '2-digit' } : {}),
    });
}

/** Two days as one span: "19–21 gen 2027", "28 Dec – 2 Jan", with the hours when they are near. */
export function spanText(from: string, to: string, lang: string, now: number): string {
    const a = new Date(from), b = new Date(to);
    const near = Math.abs(b.getTime() - now) < 2 * DAY;
    const year = new Date(now).getFullYear();
    const format = new Intl.DateTimeFormat(lang, {
        weekday: near ? 'short' : undefined, day: 'numeric', month: 'short',
        year: a.getFullYear() === year && b.getFullYear() === year ? undefined : 'numeric',
        ...(near ? { hour: '2-digit', minute: '2-digit' } : {}),
    }) as Intl.DateTimeFormat & { formatRange(a: Date, b: Date): string }; // in every browser, not yet in our TypeScript lib
    return format.formatRange(a, b);
}

/** The likely span; "28 Dec at the earliest" when the late end is too far to tell; nothing for a single day. */
export function rangeText(o: { p10?: string; p90?: string }, t: TFunction, lang: string, now: number): string {
    if (!o.p10) return '';
    if (!o.p90) return t('outlook.not_before', { from: dayText(o.p10, lang, now) });
    return dayText(o.p10, lang, now) === dayText(o.p90, lang, now) ? '' : spanText(o.p10, o.p90, lang, now);
}

/** A predicted total to the digits its range allows: 356 000 when it may be 3 000 off. */
function rounded(o: Pick<Outlook, 'q10' | 'q90'>): (v?: number) => number | undefined {
    const off = ((o.q90 ?? 0) - (o.q10 ?? 0)) / 2;
    if (!(off > 0)) return v => v;
    const step = 10 ** Math.floor(Math.log10(off));
    return v => (v === undefined ? v : Math.round(v / step) * step);
}

/** The last moment of a day, or of a period, that ends at midnight belongs to that day, not to the next. */
export const lastMoment = (end: string) => new Date(Date.parse(end) - 1000).toISOString();

/** The period of a total is over: the answer is what it came to. */
export const isOver = (o: Outlook) => !!o.period_end && !!o.at && Date.parse(o.at) >= Date.parse(o.period_end);

export function periodText(q: Pick<Question, 'period' | 'from' | 'to'>, t: TFunction, lang: string): string {
    if (q.period === 'custom' && q.from && q.to) {
        return t('outlook.in_custom', { span: spanText(`${q.from}T12:00:00`, `${q.to}T12:00:00`, lang, 0) });
    }
    return t(`outlook.in_${q.period ?? 'month'}`);
}

/** The question in words, for one that was not given a name. */
export function askText(q: Pick<Question, 'kind' | 'subject' | 'target' | 'unit' | 'period' | 'from' | 'to' | 'metric' | 'direction'>, t: TFunction, lang: string): string {
    if (q.kind === 'reach') {
        return t('outlook.ask_reach', { subject: q.subject, target: q.target === undefined ? '…' : exactly(q.target, q.unit, lang) });
    }
    return t(q.metric === 'cost' ? 'outlook.ask_cost' : 'outlook.ask_total', { subject: q.subject, period: periodText(q, t, lang) });
}

export interface Told {
    /** The answer, in a few words. */
    headline: string;
    /** What goes with it, a sentence each. */
    details: string[];
    /** quiet: there is no date or amount to give. */
    tone: 'plain' | 'attention' | 'quiet';
}

const timesInTen = (p: number) => Math.min(9, Math.max(1, Math.round(p * 10)));

/** An answer in plain words. */
export function tell(kind: 'reach' | 'total', o: Outlook, unit: string, t: TFunction, lang: string, now: number): Told {
    const n = (v?: number) => amount(v, unit, lang);
    if (o.state === 'learning') {
        const why = o.reason === 'no_data' ? t(o.period_end ? 'outlook.why_not_measured' : 'outlook.why_no_data')
            : o.reason === 'changed' ? t('outlook.why_changed')
                : o.reason === 'stale' ? t(o.at ? 'outlook.why_stale' : 'outlook.why_stale_unknown', { when: o.at && dayText(o.at, lang, now) })
                    : t('outlook.why_short_history', { needed: o.needed_days ?? 3, count: Math.floor(o.history_days) });
        const stopped = o.reason === 'stale' || o.reason === 'changed' || (o.reason === 'no_data' && !!o.period_end);
        return { headline: t(stopped ? 'outlook.no_answer' : 'outlook.learning'), details: [why], tone: 'quiet' };
    }
    return kind === 'total' ? tellTotal(o, n, t, lang, now) : tellReach(o, n, t, lang, now);
}

function tellReach(o: Outlook, n: (v?: number) => string, t: TFunction, lang: string, now: number): Told {
    const details: string[] = [];
    switch (o.state) {
        case 'reached':
            return { headline: t('outlook.reached'), details: [t('outlook.now_at', { value: n(o.current) })], tone: 'attention' };
        case 'recurrent':
            return { headline: t('outlook.recurrent', { count: Math.max(1, Math.round((o.every_days ?? 1) * 2) / 2),
                every: (o.every_days ?? 1).toLocaleString(lang, { maximumFractionDigits: (o.every_days ?? 1) < 10 ? 1 : 0 }) }),
                details: [t('outlook.recurrent_detail', { count: o.times ?? 0, days: Math.round(o.history_days) })], tone: 'plain' };
        case 'expected': {
            const range = rangeText(o, t, lang, now);
            if (o.p50) details.push([dayText(o.p50, lang, now, true), range && t('outlook.eight_in_ten', { range })].filter(Boolean).join(', '));
            details.push(paceText(o, n, t));
            return { headline: o.p50 ? inWords(o.p50, lang, now) : t('outlook.expected'), details: details.filter(Boolean), tone: 'plain' };
        }
        case 'unlikely':
            details.push(t('outlook.unlikely_detail', { count: timesInTen(o.probability ?? 0), days: o.look_ahead_days ?? 0 }));
            if (o.p10) details.push(t('outlook.not_before', { from: dayText(o.p10, lang, now) }));
            return { headline: t('outlook.unlikely'), details, tone: 'quiet' };
        default: {
            const why = o.reason === 'stable' && o.low !== undefined && o.high !== undefined
                ? t('outlook.why_stable', { low: n(o.low), high: n(o.high) })
                : o.reason === 'away' ? t('outlook.why_away')
                    : t('outlook.why_beyond', { count: o.look_ahead_days ?? 0 });
            return { headline: t('outlook.not_expected'), details: [why, paceText(o, n, t)].filter(Boolean), tone: 'quiet' };
        }
    }
}

const paceText = (o: Outlook, n: (v?: number) => string, t: TFunction) => (o.per_day && o.current !== undefined && o.reason !== 'stable'
    ? t('outlook.pace', { value: n(o.current), pace: `${o.per_day > 0 ? '+' : '−'}${n(Math.abs(o.per_day))}` }) : '');

function tellTotal(o: Outlook, n: (v?: number) => string, t: TFunction, lang: string, now: number): Told {
    const details: string[] = [];
    const over = o.state === 'reached' || o.state === 'expected';
    const ended = isOver(o);
    const round = rounded(o);
    if (ended) details.push(t(o.partial ? 'outlook.ended_partial' : 'outlook.ended'));
    if (o.q10 !== undefined && o.q90 !== undefined && o.q90 > o.q10) details.push(t('outlook.between_amounts', { from: n(round(o.q10)), to: n(round(o.q90)) }));
    if (o.target !== undefined) {
        const target = n(o.target);
        if (ended) details.push(t(o.state === 'reached' ? 'outlook.ended_over' : o.partial ? 'outlook.ended_unknown' : 'outlook.ended_within', { target }));
        else if (o.state === 'reached') details.push(t('outlook.over_already', { target }));
        else if (o.state === 'expected') details.push(o.p50 ? t('outlook.over_on', { target, day: dayText(o.p50, lang, now) }) : t('outlook.over', { target }));
        else if (o.state === 'unlikely') details.push(t('outlook.over_maybe', { target, count: timesInTen(o.probability ?? 0) }));
        else details.push(t('outlook.within', { target }));
    }
    if (o.current !== undefined && !ended) details.push(t('outlook.so_far', { value: n(o.current) }));
    const change = o.q50 !== undefined && o.previous ? (o.q50 / o.previous - 1) * 100 : undefined;
    if (o.previous !== undefined) {
        details.push(t('outlook.previous', { value: n(o.previous) })
            + (change !== undefined && Math.abs(change) < 1000 ? ` (${change >= 0 ? '+' : '−'}${Math.abs(change).toLocaleString(lang, { maximumFractionDigits: 0 })}%)` : ''));
    }
    if (o.partial && !ended) details.push(t('outlook.partial'));
    const final = o.partial ? t('outlook.at_least', { value: n(o.current) }) : n(o.current);
    return { headline: o.q50 !== undefined && !ended ? `≈ ${n(round(o.q50))}` : final, details, tone: over && o.target !== undefined ? 'attention' : 'plain' };
}

/** Why an answer may be believed, or not: the error it made on the past. */
export function trustText(o: Outlook, t: TFunction, lang: string): string {
    const parts = [t('outlook.history', { count: Math.round(o.history_days) })];
    if (o.typical_error !== undefined && o.tests) {
        parts.unshift(t('outlook.error', { error: o.typical_error < 0.01 ? '<1' : (o.typical_error * 100).toLocaleString(lang, { maximumFractionDigits: 0 }), count: o.tests }));
    }
    return parts.join(', ');
}

export type Bucket = 'now' | 'today' | 'week' | 'month' | 'later';
export const BUCKETS: Bucket[] = ['now', 'today', 'week', 'month', 'later'];

/** Which part of the list something is in. */
export function bucketOf(due: string | undefined, now: number): Bucket {
    if (!due) return 'later';
    const ms = Date.parse(due);
    if (ms <= now) return 'now';
    const d = daysBetween(now, ms);
    return d === 0 ? 'today' : d <= 7 ? 'week' : d <= 30 ? 'month' : 'later';
}

/** The guided question as the person fills it in: numbers are still text. */
export interface Draft {
    about: 'tag' | 'meter';
    tagId?: number;
    meterId?: number;
    kind?: 'reach' | 'total';
    target: string;
    direction?: 'up' | 'down';
    keepJumps: boolean;
    metric: 'quantity' | 'cost';
    period: 'week' | 'month' | 'quarter' | 'year' | 'custom';
    from: string;
    to: string;
    name: string;
    notify: boolean;
    notifyDays: number;
}

export const emptyDraft = (over: Partial<Draft> = {}): Draft => ({
    about: 'tag', target: '', keepJumps: false, metric: 'quantity', period: 'month', from: '', to: '', name: '', notify: false, notifyDays: 7, ...over,
});

export function draftOf(q: Question, lang: string): Draft {
    return emptyDraft({
        about: q.meter_id ? 'meter' : 'tag', tagId: q.tag_id, meterId: q.meter_id, kind: q.kind,
        target: q.target === undefined ? '' : q.target.toLocaleString(lang, { maximumFractionDigits: 10, useGrouping: false }),
        direction: q.direction, keepJumps: !!q.keep_jumps, metric: q.metric ?? 'quantity', period: q.period ?? 'month',
        from: q.from ?? '', to: q.to ?? '', name: q.name, notify: q.notify, notifyDays: q.notify_days,
    });
}

/** What is wrong with the draft, for the person to put right; undefined when nothing is (yet). */
export function mistake(d: Draft, lang: string, now: number): 'not_a_number' | 'limit_positive' | 'dates_backwards' | 'dates_too_far' | undefined {
    if (d.target.trim() !== '') {
        const target = readNumber(d.target, lang);
        if (target === null) return 'not_a_number';
        if (d.kind === 'total' && target <= 0) return 'limit_positive';
    }
    if (d.kind === 'total' && d.period === 'custom' && d.from && d.to) {
        if (d.to < d.from) return 'dates_backwards';
        const days = (a: number, b: number) => (b - a) / DAY;
        const from = Date.parse(d.from), to = Date.parse(d.to);
        if (days(now, to) > 364 || days(from, to) > 364) return 'dates_too_far';
    }
    return undefined;
}

/** What is asked, without its name and notification; undefined while something is missing or wrong. */
export function asked(d: Draft, lang: string, now: number): QuestionInput | undefined {
    const about = d.about === 'tag' ? { tag_id: d.tagId } : { meter_id: d.meterId, metric: d.metric };
    if (!d.kind || (d.about === 'tag' ? !d.tagId : !d.meterId)) return undefined;
    if (mistake(d, lang, now)) return undefined;
    const target = d.target.trim() === '' ? undefined : readNumber(d.target, lang) ?? undefined;
    if (d.kind === 'reach') {
        if (target === undefined || d.about !== 'tag') return undefined;
        return { kind: 'reach', ...about, target, direction: d.direction, keep_jumps: d.keepJumps || undefined };
    }
    if (d.period === 'custom') {
        if (!d.from || !d.to) return undefined;
        return { kind: 'total', ...about, target, period: 'custom', from: d.from, to: d.to };
    }
    return { kind: 'total', ...about, target, period: d.period };
}
