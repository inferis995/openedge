// Fixtures of the scheduling tests: a plan of two machines working 06–22
// (UTC) on two days, from Monday 7 December 2026 06:00.
import type { PlanView, SchedOp } from '@/api/scheduling';
import { HOUR } from './gantt';

export const T0 = Date.parse('2026-12-07T06:00:00Z');
export const at = (h: number) => T0 + h * HOUR;
export const iso = (h: number) => new Date(at(h)).toISOString();
export const span = (a: number, b: number) => ({ From: iso(a), To: iso(b) });

// Two days of 06–22.
export const days = [span(0, 16), span(24, 40)];

export function op(p: Partial<SchedOp> & { key: string }): SchedOp {
    return {
        order_id: 1, name: p.key, seq: 10, stage: 10, work_center: '', status: 'pending', quantity: 10, good: 0, progress: 0,
        alt_asset_ids: [], candidates: [1], setup_s: 0, run_s: 3600, transfer_s: 0, family: '', placed: true, resource: 1,
        plan_setup_s: 0, plan_run_s: 3600, pinned: false, locked: false, late: false, ...p,
    } as SchedOp;
}

export function planView(ops: SchedOp[], extra: Partial<PlanView> = {}): PlanView {
    return {
        plan: { id: 1, name: 'P', status: 'draft', rule: 'edd', direction: 'forward' } as PlanView['plan'],
        now: iso(0), from: iso(-12), to: iso(48),
        resources: [
            { id: 1, name: 'Pressa 1', line: 'L1', work_center: '', calendar: 'shifts', shift_ids: [], efficiency_pct: 100, active: true, configured: true, working: days, bands: [] },
            { id: 2, name: 'Pressa 2', line: 'L1', work_center: '', calendar: 'shifts', shift_ids: [], efficiency_pct: 50, active: true, configured: true, working: days, bands: [] },
        ],
        orders: [
            { id: 1, code: 'OP-A', item: 'ART', status: 'released', family: '', quantity: 10, good: 0, uom: 'pz', priority: 5, custom: {}, routing: true, due_at: iso(10) },
            { id: 2, code: 'OP-B', item: 'ART', status: 'planned', family: '', quantity: 10, good: 0, uom: 'pz', priority: 5, custom: {}, routing: false },
        ],
        ops, conflicts: [], kpi: {} as PlanView['kpi'], settings: {} as PlanView['settings'], can_plan: true,
        ...extra,
    };
}

