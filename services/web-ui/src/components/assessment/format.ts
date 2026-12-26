// How the assessment pages write what the catalogs and the server give them:
// framework names, requirement groups, dates.
import type { ActionStatus, Text } from '@/api/assessment';
import { tx } from '@/lib/assessment';

export const ACTION_STATUSES: ActionStatus[] = ['open', 'in_progress', 'done', 'cancelled'];

const capital = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

/** The catalogs name a framework "NIS2 — misure di…": its name and what it covers, apart. */
export function splitName(name: Text | undefined, lang: string): { short: string; rest: string } {
    const full = tx(name, lang);
    const i = full.indexOf(' — ');
    return i < 0 ? { short: full, rest: '' } : { short: full.slice(0, i), rest: capital(full.slice(i + 3)) };
}

/** "FR1 Identificazione…": the code goes in its own column. */
export const withoutCode = (name: string) => capital(name.replace(/^FR\d+\s*/, ''));

/** A date without a time ("2027-01-30") is a day where it is read, not midnight in London. */
export function fmtDay(ymd: string | undefined, lang: string): string {
    const [y, m, d] = (ymd ?? '').slice(0, 10).split('-').map(Number);
    if (!y || !m || !d) return '';
    return new Date(y, m - 1, d).toLocaleDateString(lang, { day: 'numeric', month: 'short', year: 'numeric' });
}

export function fmtWhen(iso: string, lang: string): string {
    return new Date(iso).toLocaleString(lang, { day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' });
}
