// Pure helpers of the advanced buildings pages (FDD, airport, CMMS): what
// the pages compute from the API's answers, kept apart so it is tested.

import type { FddFault, GateWindow, HvacAction, WOPriority, WOStatus } from '@/api/buildings';

/** A stretch of a timeline, as left offset and width in % of the span. */
export interface Segment { left: number; width: number; label?: string }

/** The windows of a gate laid on a timeline from `from` to `to` (ms). */
export function windowSegments(windows: GateWindow[], from: number, to: number): Segment[] {
    const span = to - from;
    if (span <= 0) return [];
    const out: Segment[] = [];
    for (const w of windows) {
        const a = Math.max(from, Date.parse(w.start));
        const b = Math.min(to, Date.parse(w.end));
        if (!(b > a)) continue;
        out.push({ left: (100 * (a - from)) / span, width: (100 * (b - a)) / span });
    }
    return out;
}

/** When the HVAC actually ran, from the commands sent (ok ones), on the same timeline. */
export function runSegments(actions: HvacAction[], from: number, to: number, now = Date.now()): Segment[] {
    const sorted = actions.filter(a => a.ok).sort((x, y) => Date.parse(x.at) - Date.parse(y.at));
    const windows: GateWindow[] = [];
    let start: string | null = null;
    for (const a of sorted) {
        if (a.action === 'on' && start === null) start = a.at;
        if (a.action === 'off' && start !== null) {
            windows.push({ start, end: a.at, flights: [] });
            start = null;
        }
    }
    if (start !== null) windows.push({ start, end: new Date(Math.min(now, to)).toISOString(), flights: [] });
    return windowSegments(windows, from, to);
}

/** The active faults first, by hourly cost (highest first), then the others newest first. */
export function sortFaults(faults: FddFault[]): FddFault[] {
    return [...faults].sort((a, b) => {
        if ((a.status === 'active') !== (b.status === 'active')) return a.status === 'active' ? -1 : 1;
        if (a.status === 'active' && b.cost_per_hour !== a.cost_per_hour) return b.cost_per_hour - a.cost_per_hour;
        return Date.parse(b.started_at) - Date.parse(a.started_at);
    });
}

/** The total hourly cost of the active faults. */
export function activeCost(faults: FddFault[]): number {
    return Math.round(faults.filter(f => f.status === 'active').reduce((s, f) => s + f.cost_per_hour, 0) * 100) / 100;
}

/** A money amount in the interface's language. */
export function money(v: number | null | undefined, lang: string, currency = 'EUR'): string {
    if (v === null || v === undefined || Number.isNaN(v)) return '—';
    return v.toLocaleString(lang, { style: 'currency', currency, maximumFractionDigits: 2 });
}

/** A number with at most `dec` decimals, or a dash. */
export function num(v: number | null | undefined, lang: string, dec = 1): string {
    if (v === null || v === undefined || Number.isNaN(v)) return '—';
    return v.toLocaleString(lang, { maximumFractionDigits: dec });
}

export const PRIORITY_ORDER: WOPriority[] = ['urgent', 'high', 'medium', 'low'];

/** Badge variant of a work order's priority. */
export function priorityVariant(p: WOPriority): 'destructive' | 'default' | 'secondary' | 'outline' {
    switch (p) {
        case 'urgent': return 'destructive';
        case 'high': return 'default';
        case 'medium': return 'secondary';
        default: return 'outline';
    }
}

/** Whether a work order still waits for work. */
export function isActive(s: WOStatus): boolean {
    return s === 'open' || s === 'assigned' || s === 'in_progress' || s === 'on_hold';
}

/** The checklist steps still open: completing needs none. */
export function openSteps(checklist: { done: boolean }[] | undefined): number {
    return (checklist ?? []).filter(c => !c.done).length;
}

/** A local date-time for an <input type="datetime-local">, from an instant. */
export function toLocalInput(d: Date): string {
    const p = (n: number) => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}

/** Parses "role=tag,role=tag" (the FDD unit form's quick entry). */
export function parseRoles(s: string): Record<string, number> {
    const out: Record<string, number> = {};
    for (const part of s.split(/[,\n]/)) {
        const [k, v] = part.split('=').map(x => x?.trim());
        const id = Number(v);
        if (k && Number.isInteger(id) && id > 0) out[k] = id;
    }
    return out;
}

/** Hours as "2 h 15 min". */
export function duration(hours: number): string {
    const m = Math.round(hours * 60);
    if (m < 60) return `${m} min`;
    const h = Math.floor(m / 60);
    return m % 60 ? `${h} h ${m % 60} min` : `${h} h`;
}

/** A period of the last N days, as ISO strings. */
export function lastDays(days: number): { from: string; to: string } {
    const to = new Date();
    return { from: new Date(to.getTime() - days * 24 * 3600_000).toISOString(), to: to.toISOString() };
}

/** The API's error message, or a generic one. */
export function apiError(e: unknown): string {
    const r = (e as { response?: { data?: { error?: string } } })?.response?.data?.error;
    return r ?? (e instanceof Error ? e.message : String(e));
}
