// The logic of the labor pages that does not need the server.
import type { Entry } from '@/api/labor';

/** Seconds as hours and minutes: 5400 → "1:30". */
export function fmtHours(seconds: number | undefined | null): string {
    if (seconds === undefined || seconds === null || !Number.isFinite(seconds)) return '–';
    const m = Math.round(Math.max(0, seconds) / 60);
    return `${Math.floor(m / 60)}:${String(m % 60).padStart(2, '0')}`;
}

/** Seconds as decimal hours, two decimals. */
export function decHours(seconds: number): number {
    return Math.round((seconds / 3600) * 100) / 100;
}

/** What a scanned code says on its face (the server resolves the rest):
 * OE:OP:<id>, OE:ORD:<id|code>, OE:WO:<id|number>, OE:ACT:<code>,
 * OE:M:<machine>, OE:B:<badge>; anything else is just a code. */
export function parseScan(raw: string): { kind: 'operation' | 'order' | 'work_order' | 'activity' | 'machine' | 'operator' | 'code'; value: string } {
    const code = raw.trim().replace(/[\r\n]+/g, '');
    const m = /^OE:(OP|ORD|WO|ACT|M|B):(.+)$/i.exec(code);
    if (!m) return { kind: 'code', value: code };
    const kinds = { OP: 'operation', ORD: 'order', WO: 'work_order', ACT: 'activity', M: 'machine', B: 'operator' } as const;
    return { kind: kinds[m[1].toUpperCase() as keyof typeof kinds], value: m[2] };
}

/** Minutes until the end of an open entry's shift, when it is near. */
export function shiftEndsIn(e: Pick<Entry, 'open' | 'shift_end'>, warnMin: number, now = Date.now()): number | null {
    if (!e.open || !e.shift_end) return null;
    const left = (new Date(e.shift_end).getTime() - now) / 60000;
    return left <= warnMin ? Math.max(0, Math.round(left)) : null;
}

/** What the server takes as the code of an activity or a role (internal/labor/store.go). */
export const isLaborCode = (s: string | undefined): boolean => /^[a-z][a-z0-9_]{0,39}$/.test(s ?? '');

/** Efficiency as the badge colours it: at least 95 % good, 80 % watch, below that poor. */
export function efficiencyTone(e: number | null | undefined): 'good' | 'warning' | 'critical' | 'neutral' {
    if (e === null || e === undefined) return 'neutral';
    if (e >= 95) return 'good';
    if (e >= 80) return 'warning';
    return 'critical';
}
