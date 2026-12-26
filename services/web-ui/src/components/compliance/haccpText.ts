import type { TFunction } from 'i18next';

interface Limits { limit_min?: number | null; limit_max?: number | null }

/** A reading as people write it: two decimals at most, a probe sends fifteen. */
export const fmtReading = (v: number, lang: string): string => v.toLocaleString(lang, { maximumFractionDigits: 2 });

/** The critical limits, without the unit: "≤ 4", "da 5,1 a 5,4". */
export function fmtLimits(c: Limits, lang: string, t: TFunction): string {
    const n = (v: number) => fmtReading(v, lang);
    if (c.limit_min != null && c.limit_max != null) return t('haccp.range', { min: n(c.limit_min), max: n(c.limit_max) });
    if (c.limit_min != null) return `≥ ${n(c.limit_min)}`;
    return c.limit_max != null ? `≤ ${n(c.limit_max)}` : '';
}

/** A length of time in its nearest unit: "25 min", "3 h", "2 giorni". */
export function fmtSpan(minutes: number, lang: string): string {
    const m = Math.max(0, Math.round(minutes));
    const [n, unit] = m < 90 ? [m, 'minute'] : m < 2880 ? [Math.round(m / 60), 'hour'] : [Math.round(m / 1440), 'day'];
    return new Intl.NumberFormat(lang, { style: 'unit', unit: unit as string, unitDisplay: unit === 'day' ? 'long' : 'short' }).format(n as number);
}

export const minutesSince = (iso: string, now = Date.now()): number => (now - new Date(iso).getTime()) / 60_000;
