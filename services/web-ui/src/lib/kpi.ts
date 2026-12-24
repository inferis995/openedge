import type { KPINote, KPIWidget } from '@/api/dashboard';
import { MISSING } from '@/lib/oee';

/** How the figure of a KPI is written: with the decimals it has, or as many as it takes. */
export function formatKpi(v: number | null | undefined, decimals: number | undefined, lang: string): string {
    if (v === null || v === undefined || !Number.isFinite(v)) return MISSING;
    const d = decimals ?? (Number.isInteger(v) ? 0 : 1);
    return v.toLocaleString(lang.startsWith('it') ? 'it-IT' : 'en-GB', { minimumFractionDigits: d, maximumFractionDigits: d });
}

/** Known for less than this part of its period, a KPI says so. */
const WELL_KNOWN = 95;

/** What is written under a KPI: why it has no value, how much of its period is known, or its target. */
export function kpiRemark(k: Pick<KPIWidget, 'value' | 'note' | 'coverage'>): { key: KPINote | 'unknown' | 'coverage' } | null {
    if (k.value === null || k.value === undefined) return { key: k.note ?? 'unknown' };
    if (k.coverage !== undefined && k.coverage !== null && k.coverage < WELL_KNOWN) return { key: 'coverage' };
    return null;
}

/** Which way a figure went, and whether that is the good way; null when there is nothing to compare it with. */
export function kpiChange(k: Pick<KPIWidget, 'trend' | 'delta_pct' | 'good_when'>): { up: boolean; pct: number; bad: boolean } | null {
    if (k.trend === 'flat' || k.delta_pct === null || k.delta_pct === undefined) return null;
    return { up: k.trend === 'up', pct: Math.abs(k.delta_pct), bad: k.good_when !== 'flat' && k.trend !== k.good_when };
}
