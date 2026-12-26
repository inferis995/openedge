import i18n from '@/i18n';
import type { Tag } from '@/types';

// The tags page's row logic, out of the page: what a value reads as, the
// filter and the sort. Plain functions, so the page's memos have one call to
// cache and the tests can call them directly.

export interface CurrentValue {
    value: unknown;
    timestamp: number;
    quality: number;
}

/** One state per tag, the most urgent first. */
export type TagState = 'alarm' | 'offline' | 'stale' | 'ok' | 'never';

export type TagStatusFilter = 'all' | 'fresh' | 'stale' | 'never' | 'alarm' | 'configured';

export type TagSortField = 'alias' | 'code' | 'data_type' | 'sort_order';

/**
 * The value as the plant shows it: the tag's decimals when it is scaled,
 * whole numbers for integers, booleans as On and Off, also when they come as
 * 1 and 0.
 */
export function formatTagValue(t: Tag, cv?: CurrentValue): string {
    if (!cv || cv.value === null || cv.value === undefined) return '–';
    if (typeof cv.value === 'boolean') return cv.value ? 'On' : 'Off';
    if (typeof cv.value !== 'number') return String(cv.value);
    if (t.data_type === 'BOOL' && (cv.value === 0 || cv.value === 1)) return cv.value === 1 ? 'On' : 'Off';
    if ((t.data_type === 'DINT' || t.data_type === 'INT') && !t.scaling_enabled) return Math.round(cv.value).toLocaleString(i18n.language);
    // The tag's decimals, always all of them: 2,20 under 2,15, not 2,2.
    const d = t.eu_decimals != null && t.eu_decimals >= 0 && t.eu_decimals <= 10 ? t.eu_decimals : null;
    return d !== null
        ? cv.value.toLocaleString(i18n.language, { minimumFractionDigits: d, maximumFractionDigits: d })
        : cv.value.toLocaleString(i18n.language, { maximumFractionDigits: 2 });
}

export const absoluteTime = (ms: number) =>
    new Date(ms).toLocaleString(i18n.language, { hour12: false, day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' });

/** Filter by driver and search text, then sort. */
export function filterAndSortTags(
    tags: Tag[], gateways: { id: number; driver_type: string }[], filterDriverType: string,
    searchQuery: string, sortField: string | null, sortDir: 'asc' | 'desc',
): Tag[] {
    let filtered = [...tags];
    if (filterDriverType !== 'all') {
        const gwDriverMap = new Map(gateways.map(g => [g.id, g.driver_type]));
        filtered = filtered.filter(t => gwDriverMap.get(t.gateway_id) === filterDriverType);
    }
    if (searchQuery) {
        const lower = searchQuery.toLowerCase();
        filtered = filtered.filter(t =>
            t.code.toLowerCase().includes(lower) ||
            (t.alias && t.alias.toLowerCase().includes(lower))
        );
    }
    if (sortField) {
        filtered.sort((a, b) => {
            const av = (a as unknown as Record<string, unknown>)[sortField] ?? '';
            const bv = (b as unknown as Record<string, unknown>)[sortField] ?? '';
            const cmp = String(av).localeCompare(String(bv), undefined, { numeric: true });
            return sortDir === 'asc' ? cmp : -cmp;
        });
    }
    return filtered;
}
