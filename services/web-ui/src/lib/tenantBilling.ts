// Pure helpers of the tenant billing pages (docs/modules/TENANT_BILLING.md).
import type { Cycle, Share, Statement } from '@/api/tenantBilling';

const pad = (n: number) => String(n).padStart(2, '0');
const ymd = (y: number, m: number, d: number) => `${y}-${pad(m)}-${pad(d)}`;

/** The period of a billing cycle containing day (YYYY-MM-DD), both days included (as the server's PeriodOf). */
export function periodOf(cycle: Cycle, day: string): { from: string; to: string } {
    const [y, m] = day.split('-').map(Number);
    const months = cycle === 'bimonthly' ? 2 : cycle === 'quarterly' ? 3 : 1;
    const m0 = Math.floor((m - 1) / months) * months + 1;
    const last = new Date(Date.UTC(y, m0 - 1 + months, 0)).getUTCDate();
    const mEnd = m0 + months - 1;
    return { from: ymd(y, m0, 1), to: ymd(y, mEnd, last) };
}

/** The period before the one containing day: what is billed at the start of a cycle. */
export function previousPeriod(cycle: Cycle, day: string): { from: string; to: string } {
    const cur = periodOf(cycle, day);
    const [y, m] = cur.from.split('-').map(Number);
    const prev = new Date(Date.UTC(y, m - 1, 0));
    return periodOf(cycle, ymd(prev.getUTCFullYear(), prev.getUTCMonth() + 1, prev.getUTCDate()));
}

/** The sum of a rule's shares and whether it is valid (more than 0, at most 100 %). */
export function sharesTotal(shares: Share[]): { total: number; ok: boolean } {
    const total = Math.round(shares.reduce((s, x) => s + (Number.isFinite(x.pct) ? x.pct : 0), 0) * 1e6) / 1e6;
    return { total, ok: shares.length > 0 && total > 0 && total <= 100 && shares.every((x) => x.pct > 0) };
}

/** Money in the language's format. */
export function money(v: number, currency: string, lang: string): string {
    return new Intl.NumberFormat(lang === 'en' ? 'en-GB' : 'it-IT', { style: 'currency', currency: currency || 'EUR' }).format(v);
}

/** The tone of a statement in the list. */
export function statementTone(s: Pick<Statement, 'status' | 'kind' | 'estimated'>): 'good' | 'warning' | 'info' | 'neutral' {
    if (s.status === 'draft') return s.estimated ? 'warning' : 'neutral';
    return s.kind === 'statement' ? 'good' : 'info';
}

/**
 * The server's notes on a statement, written in English (internal/tenantbilling), and the text that says each one.
 * The last four are only on statements already stored: the notes of a reading now come in the language of the request.
 */
const NOTES: [RegExp, string][] = [
    [/^tariff "(.*)" ends on (\S+), before the period: /, 'tariff_ended'],
    [/^tariff "(.*)": holiday calendar \d+ not found, /, 'no_calendar'],
    [/^rule "(.*)": meter \d+ is not on the site any more$/, 'meter_gone'],
    [/^rule "(.*)" \(\w+\) uses meter "(.*)" of \w+$/, 'other_utility'],
    [/^the tenant's contract covers only part of the period: /, 'part_of_period'],
    [/^no rule allocates anything to this tenant$/, 'no_rule'],
    [/^rule "(.*)": the formula is negative in band /, 'negative'],
    [/^no tariff for \w+: rule "(.*)" not priced$/, 'no_tariff'],
    [/^tariff "(.*)" has no price for band (\w+)$/, 'no_price'],
    [/^no power data in the period$/, 'no_data'],
    [/^the counter went down without a recorded replacement: counted from zero$/, 'counter_down'],
    [/^a reading is missing: estimated at the daily average of the (\d+) days before$/, 'estimated'],
    [/^readings missing and nothing to estimate from: /, 'no_readings'],
];

/** A note as the key of its text and what goes in it; null when it is not a known one, to be shown as it came. */
export function statementNote(note: string): { key: string; a?: string; b?: string } | null {
    for (const [re, key] of NOTES) {
        const m = re.exec(note);
        if (m) return { key: `tb.note_${key}`, a: m[1], b: key === 'tariff_ended' ? m[2].split('-').reverse().join('/') : m[2] };
    }
    return null;
}
