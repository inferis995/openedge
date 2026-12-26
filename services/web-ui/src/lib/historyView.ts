import { MAX_ANALYSED } from '@/lib/historyAnalysis';
import { isPreset, type TrendPeriod } from '@/lib/trendPeriod';

export const HISTORY_TABS = ['readings', 'connections', 'users'] as const;
export type HistoryTab = (typeof HISTORY_TABS)[number];

/** What the history page shows: kept in its address, and remembered for the next time. */
export interface HistoryView { tab: HistoryTab; tags: number[]; period: TrendPeriod }

/** As many tags as the server describes at once. */
export const MAX_SHOWN = MAX_ANALYSED;

const usual = (): HistoryView => ({ tab: 'readings', tags: [], period: { preset: '24h' } });

function readPeriod(q: URLSearchParams, now: number): TrendPeriod | null {
    const preset = q.get('range');
    if (isPreset(preset)) return { preset };
    const from = Date.parse(q.get('from') ?? ''), to = q.has('to') ? Date.parse(q.get('to') ?? '') : now;
    return to > from ? { from, to } : null;
}

function writePeriod(q: URLSearchParams, p: TrendPeriod) {
    if ('preset' in p) q.set('range', p.preset);
    else {
        q.set('from', new Date(p.from).toISOString());
        q.set('to', new Date(p.to).toISOString());
    }
}

// Commas and colons are allowed in an address, and a link stays readable.
const text = (q: URLSearchParams) => q.toString().replace(/%2C/g, ',').replace(/%3A/g, ':');

export function encodeHistory(v: HistoryView): string {
    const q = new URLSearchParams();
    if (v.tab !== 'readings') q.set('tab', v.tab);
    if (v.tags.length) q.set('tags', v.tags.join(','));
    writePeriod(q, v.period);
    return text(q);
}

/** What the address says; what it does not say is as the last time. */
export function decodeHistory(q: URLSearchParams, last: HistoryView | null = null, now = Date.now()): HistoryView {
    const other = last ?? usual();
    const tab = HISTORY_TABS.find((x) => x === q.get('tab')) ?? 'readings';
    const ids = (q.get('tags') ?? '').split(',').map(Number).filter((n) => Number.isSafeInteger(n) && n > 0);
    const period = readPeriod(q, now);
    return { tab, tags: q.has('tags') || period ? [...new Set(ids)].slice(0, MAX_SHOWN) : other.tags, period: period ?? other.period };
}

const KEY = 'openedge.history.view.';

export function rememberHistory(orgId: number, v: HistoryView) {
    try { localStorage.setItem(KEY + orgId, encodeHistory({ ...v, tab: 'readings' })); } catch { /* storage blocked */ }
}

export function rememberedHistory(orgId: number): HistoryView | null {
    try {
        const s = localStorage.getItem(KEY + orgId);
        return s === null ? null : decodeHistory(new URLSearchParams(s));
    } catch {
        return null;
    }
}

/** The same tags and period on the trend page, on one of its tabs. */
export function trendAddress(tags: number[], period: TrendPeriod, tab?: 'stats'): string {
    const q = new URLSearchParams();
    if (tags.length) q.set('pens', tags.join(','));
    writePeriod(q, period);
    if (tab) q.set('tab', tab);
    return `/trend?${text(q)}`;
}
