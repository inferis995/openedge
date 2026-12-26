import { describe, expect, it } from 'vitest';
import type { WorkOrder } from '@/api/buildings';
import { byDue, dueState, endOfDay, groupByDue, isLate, workedMs } from './workOrderDue';

const at = (day: number, h = 12, m = 0) => new Date(2026, 11, day, h, m).toISOString();
const NOW = new Date(2026, 11, 24, 10, 0).getTime();
const order = (id: number, o: Partial<WorkOrder> = {}) => ({ id, status: 'assigned', priority: 'medium', created_at: at(1), ...o }) as WorkOrder;

describe('when a work order is due', () => {
    it('counts local days', () => {
        expect(dueState(at(22, 23), true, NOW)).toEqual({ state: 'late', days: 2 });
        expect(dueState(at(24, 9), true, NOW)).toEqual({ state: 'late', days: 0 });
        expect(dueState(at(24, 18), true, NOW).state).toBe('today');
        expect(dueState(at(25, 0, 1), true, NOW).state).toBe('tomorrow');
        expect(dueState(at(27), true, NOW)).toEqual({ state: 'later', days: 3 });
        expect(dueState(undefined, true, NOW).state).toBe('none');
    });
    it('is never late once finished', () => {
        expect(dueState(at(22), false, NOW).state).toBe('past');
        expect(isLate({ due_at: at(22), status: 'closed' }, NOW)).toBe(false);
        expect(isLate({ due_at: at(22), status: 'on_hold' }, NOW)).toBe(true);
    });
    it('takes a picked day until its end', () => {
        const d = new Date(endOfDay('2026-12-24'));
        expect([d.getDate(), d.getHours(), d.getMinutes()]).toEqual([24, 23, 59]);
    });
});

describe('the order of the lists', () => {
    it('puts the nearest due date first, then the priority, then no date, then the finished', () => {
        const list = [
            order(1, { status: 'closed', completed_at: at(20) }),
            order(2),
            order(3, { due_at: at(26), priority: 'low' }),
            order(4, { due_at: at(26), priority: 'urgent' }),
            order(5, { due_at: at(22), priority: 'low' }),
            order(6, { status: 'completed', completed_at: at(23) }),
            order(7, { priority: 'urgent' }),
        ];
        expect(list.sort(byDue).map((w) => w.id)).toEqual([5, 4, 3, 7, 2, 6, 1]);
    });
    it('opens the technician\'s day with the job in hand', () => {
        const groups = groupByDue([
            order(1, { due_at: at(28) }), order(2), order(3, { due_at: at(22) }),
            order(4, { due_at: at(22), status: 'in_progress' }), order(5, { due_at: at(24, 18) }),
        ], NOW);
        expect(groups.map((g) => [g.key, g.items.map((w) => w.id)])).toEqual([['now', [4]], ['late', [3]], ['today', [5]], ['later', [1]], ['none', [2]]]);
    });
});

describe('the time worked', () => {
    const e = (from: string, to: string, h: number, m = 0) => ({ from, to, action: '', by: '', note: '', at: at(24, h, m) });
    it('leaves the pauses out and goes on while in progress', () => {
        const events = [e('', 'assigned', 7), e('assigned', 'in_progress', 8), e('in_progress', 'in_progress', 8, 10), e('in_progress', 'on_hold', 8, 30), e('on_hold', 'in_progress', 9, 30)];
        expect(workedMs(events, NOW)).toBe(60 * 60_000);
        expect(workedMs([...events, e('in_progress', 'completed', 9, 45)], NOW)).toBe(45 * 60_000);
        expect(workedMs(undefined, NOW)).toBe(0);
    });
});
