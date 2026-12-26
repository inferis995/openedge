// When a work order is due and how long it took: what the lists sort by and
// the technician's phone shows. Days are the reader's local days.
import type { WorkOrder } from '@/api/buildings';
import { isActive, PRIORITY_ORDER } from '@/lib/buildings';

const DAY = 24 * 3600_000;
const startOfDay = (ms: number) => { const d = new Date(ms); return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime(); };

export type DueState = 'none' | 'past' | 'late' | 'today' | 'tomorrow' | 'later';

/** Where a due date stands. `past`: gone by, but the order is no longer waiting for work. */
export function dueState(due: string | undefined, active: boolean, now = Date.now()): { state: DueState; days: number } {
    const at = due ? Date.parse(due) : NaN;
    if (Number.isNaN(at)) return { state: 'none', days: 0 };
    // Rounded: a day with the change of the clocks is 23 or 25 hours long.
    const days = Math.round((startOfDay(at) - startOfDay(now)) / DAY);
    if (at < now) return { state: active ? 'late' : 'past', days: Math.max(0, -days) };
    return { state: days === 0 ? 'today' : days === 1 ? 'tomorrow' : 'later', days };
}

export const isLate = (w: Pick<WorkOrder, 'due_at' | 'status'>, now = Date.now()): boolean =>
    dueState(w.due_at, isActive(w.status), now).state === 'late';

/** What to do first: the nearest due date, then the priority; the finished ones after, latest first. */
export function byDue(a: WorkOrder, b: WorkOrder): number {
    const active = Number(isActive(b.status)) - Number(isActive(a.status));
    if (active !== 0) return active;
    if (!isActive(a.status)) {
        const end = (w: WorkOrder) => Date.parse(w.completed_at ?? w.closed_at ?? w.created_at);
        return end(b) - end(a);
    }
    const at = (w: WorkOrder) => (w.due_at ? Date.parse(w.due_at) : Infinity);
    const [x, y] = [at(a), at(b)];
    if (x !== y) return x < y ? -1 : 1;
    return PRIORITY_ORDER.indexOf(a.priority) - PRIORITY_ORDER.indexOf(b.priority) || Date.parse(a.created_at) - Date.parse(b.created_at);
}

export type DueGroup = 'now' | 'late' | 'today' | 'later' | 'none';

/** The technician's list, in the order of the day: the job in hand, then by due date. */
export function groupByDue(list: WorkOrder[], now = Date.now()): { key: DueGroup; items: WorkOrder[] }[] {
    const groups: Record<DueGroup, WorkOrder[]> = { now: [], late: [], today: [], later: [], none: [] };
    for (const w of [...list].sort(byDue)) {
        const { state } = dueState(w.due_at, true, now);
        groups[w.status === 'in_progress' ? 'now' : state === 'none' || state === 'late' || state === 'today' ? state : 'later'].push(w);
    }
    return (Object.keys(groups) as DueGroup[]).map((key) => ({ key, items: groups[key] })).filter((g) => g.items.length > 0);
}

/** How long the work went on, pauses left out, from the order's own history. */
export function workedMs(events: WorkOrder['events'], now = Date.now()): number {
    let total = 0;
    let since: number | null = null;
    for (const e of events ?? []) {
        if (e.to === 'in_progress' && since === null) since = Date.parse(e.at);
        if (e.to !== 'in_progress' && since !== null) { total += Date.parse(e.at) - since; since = null; }
    }
    if (since !== null) total += Math.max(0, now - since);
    return total;
}

/** A day picked in a form means until its end. */
export const endOfDay = (day: string): string => new Date(`${day}T23:59:00`).toISOString();
