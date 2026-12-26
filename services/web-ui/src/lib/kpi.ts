import type { KPINote, KPIWidget } from '@/api/dashboard';
import { MISSING } from '@/lib/oee';

const locale = (lang: string) => (lang.startsWith('it') ? 'it-IT' : 'en-GB');

/** How the figure of a KPI is written: with the decimals it has, or as many as it takes. */
export function formatKpi(v: number | null | undefined, decimals: number | undefined, lang: string): string {
    if (v === null || v === undefined || !Number.isFinite(v)) return MISSING;
    const d = decimals ?? (Number.isInteger(v) ? 0 : 1);
    return v.toLocaleString(locale(lang), { minimumFractionDigits: d, maximumFractionDigits: d });
}

/** A target, as it was typed: rounded, it would not be the one the figure is compared with. */
export const formatTarget = (v: number, lang: string): string => v.toLocaleString(locale(lang), { maximumFractionDigits: 6 });

/** Known for less than this part of its period, a KPI says so. */
const WELL_KNOWN = 95;

/** What is written under a KPI: why it has no value, how much of its period is known, or its target. */
export function kpiRemark(k: { value: number | null; note?: KPINote; coverage?: number | null }): { key: KPINote | 'unknown' | 'coverage' } | null {
    if (k.value === null) return { key: k.note ?? 'unknown' };
    if (k.coverage !== undefined && k.coverage !== null && k.coverage < WELL_KNOWN) return { key: 'coverage' };
    return null;
}

/** Which way a figure went, and whether that is the good way; null when there is nothing to compare it with. */
export function kpiChange(k: Pick<KPIWidget, 'trend' | 'delta_pct' | 'good_when'>): { up: boolean; pct: number; bad: boolean } | null {
    if (k.trend === 'flat' || k.delta_pct === null || k.delta_pct === undefined) return null;
    return { up: k.trend === 'up', pct: Math.abs(k.delta_pct), bad: k.good_when !== 'flat' && k.trend !== k.good_when };
}

/** Whether a figure is what it should be; undefined without a target or a figure. */
export function onTarget(v: number | null, target: number | null | undefined, goodWhen: 'up' | 'down'): boolean | undefined {
    if (v === null || target === null || target === undefined) return undefined;
    return goodWhen === 'up' ? v >= target : v <= target;
}

/** The words for the period of a KPI: "Oggi", "Ultime 8 ore", "Ultimi 7 giorni". */
export function kpiPeriod(period: 'rolling' | 'day' | 'week' | 'month', windowMinutes: number): { key: string; count?: number } {
    if (period !== 'rolling') return { key: `customKpis.period_${period}` };
    if (windowMinutes > 1440 && windowMinutes % 1440 === 0) return { key: 'customKpis.last_days', count: windowMinutes / 1440 };
    if (windowMinutes % 60 === 0) return { key: 'customKpis.last_hours', count: windowMinutes / 60 };
    return { key: 'customKpis.last_minutes', count: windowMinutes };
}
