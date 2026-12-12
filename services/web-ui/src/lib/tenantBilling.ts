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
