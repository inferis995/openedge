import type { TFunction } from 'i18next';
import { withinLimits } from '@/lib/haccp';

interface Limits { limit_min?: number | null; limit_max?: number | null }

/**
 * A reading as people write it: two decimals, a probe sends fifteen. More of
 * them when rounding would move it across a limit: 71.499 is not "71.5".
 */
export function fmtReading(v: number, lang: string, limits?: Limits): string {
    let digits = 2;
    while (limits && digits < 8 && withinLimits(limits, v) !== withinLimits(limits, Number(v.toFixed(digits)))) digits++;
    return v.toLocaleString(lang, { maximumFractionDigits: digits });
}

/** The critical limits, without the unit: "≤ 4", "da 5,1 a 5,4". */
export function fmtLimits(c: Limits, lang: string, t: TFunction): string {
    const n = (v: number) => fmtReading(v, lang);
    if (c.limit_min != null && c.limit_max != null) return t('haccp.range', { min: n(c.limit_min), max: n(c.limit_max) });
    if (c.limit_min != null) return `≥ ${n(c.limit_min)}`;
    return c.limit_max != null ? `≤ ${n(c.limit_max)}` : '';
}

/** A length of time, exact to the minute below two days: "25 min", "2 h 5 min", "3 giorni". */
export function fmtSpan(minutes: number, lang: string): string {
    const m = Math.max(0, Math.round(minutes));
    const part = (n: number, unit: string, unitDisplay: 'short' | 'long' = 'short') => new Intl.NumberFormat(lang, { style: 'unit', unit, unitDisplay }).format(n);
    if (m < 90) return part(m, 'minute');
    if (m >= 2880) return part(Math.round(m / 1440), 'day', 'long');
    return [part(Math.floor(m / 60), 'hour'), ...(m % 60 ? [part(m % 60, 'minute')] : [])].join(' ');
}

export const minutesSince = (iso: string, now = Date.now()): number => (now - new Date(iso).getTime()) / 60_000;
