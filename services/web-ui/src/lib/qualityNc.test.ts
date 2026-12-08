import { describe, expect, it } from 'vitest';
import { capaNext, canPropose, dispositionCheck, lotPreview, ncActions } from './qualityNc';
import type { DispositionLine } from '@/api/qualityNc';

const manager = { manager: true, userId: 1 };
const owner = { manager: false, userId: 7 };
const operator = { manager: false, userId: 9 };

describe('ncActions', () => {
    it('offers the quality manager assign, approval and cancel by state', () => {
        expect(ncActions({ status: 'open', owner_id: 7, qty_affected: 20, lot_id: 3 }, manager)).toEqual(['assign', 'investigate', 'cancel']);
        expect(ncActions({ status: 'disposition', owner_id: 7, qty_affected: 20, lot_id: 3 }, manager)).toEqual(['assign', 'approve', 'reject', 'cancel']);
        expect(ncActions({ status: 'approved', owner_id: 7, qty_affected: 20, lot_id: 3 }, manager)).toEqual(['assign', 'close']);
    });
    it('lets the owner investigate and close, never approve', () => {
        expect(ncActions({ status: 'open', owner_id: 7, qty_affected: 20 }, owner)).toEqual(['investigate']);
        expect(ncActions({ status: 'disposition', owner_id: 7, qty_affected: 20 }, owner)).toEqual([]);
        expect(ncActions({ status: 'approved', owner_id: 7, qty_affected: 20 }, owner)).toEqual(['close']);
    });
    it('closes without a disposition only when nothing physical is affected', () => {
        expect(ncActions({ status: 'investigating', owner_id: 7, qty_affected: 0 }, owner)).toEqual(['close']);
        expect(ncActions({ status: 'investigating', owner_id: 7, qty_affected: 0, lot_id: 2 }, owner)).toEqual([]);
    });
    it('gives an operator who does not own it nothing, and a closed NC nothing to anybody', () => {
        expect(ncActions({ status: 'open', owner_id: 7, qty_affected: 1 }, operator)).toEqual([]);
        expect(ncActions({ status: 'closed', owner_id: 1, qty_affected: 1 }, manager)).toEqual([]);
        expect(canPropose({ status: 'open', owner_id: 7 }, owner)).toBe(true);
        expect(canPropose({ status: 'approved', owner_id: 7 }, manager)).toBe(false);
        expect(canPropose({ status: 'open', owner_id: 7 }, operator)).toBe(false);
    });
});

describe('disposition', () => {
    const lines = (...l: [DispositionLine['decision'], number][]): DispositionLine[] => l.map(([decision, qty]) => ({ decision, qty, cost: 0 }));
    it('must add up to the quantity affected', () => {
        expect(dispositionCheck(lines(['scrap', 15], ['rework', 5]), 20)).toEqual({ sum: 20, ok: true, missing: 0 });
        expect(dispositionCheck(lines(['scrap', 15]), 20)).toMatchObject({ ok: false, missing: 5 });
        expect(dispositionCheck(lines(['use_as_is', 3]), 0).ok).toBe(true);
        expect(dispositionCheck([], 0).ok).toBe(false);
    });
    it('previews what the lot becomes, as the server decides', () => {
        expect(lotPreview(100, lines(['scrap', 15], ['rework', 5]))).toEqual({ after: 85, status: 'quarantine' });
        expect(lotPreview(100, lines(['scrap', 15], ['use_as_is', 5]))).toEqual({ after: 85, status: 'released' });
        expect(lotPreview(50, lines(['scrap', 50]))).toEqual({ after: 0, status: 'scrapped' });
        expect(lotPreview(50, lines(['return_to_supplier', 50]))).toEqual({ after: 0, status: 'returned' });
    });
});

describe('capaNext', () => {
    const base = { root_cause: '', actions_open: 0, actions_done: 0, effectiveness_result: '' as const, effectiveness_due_at: undefined };
    it('walks the 8D', () => {
        expect(capaNext({ ...base, status: 'open' })).toBe('analyze');
        expect(capaNext({ ...base, status: 'analysis' })).toBeNull();
        expect(capaNext({ ...base, status: 'analysis', root_cause: 'stampo' })).toBe('plan');
        expect(capaNext({ ...base, status: 'actions', actions_open: 1, actions_done: 1 })).toBeNull();
        expect(capaNext({ ...base, status: 'actions', actions_done: 1 })).toBe('verify');
        const now = Date.parse('2026-12-08T10:00:00Z');
        expect(capaNext({ ...base, status: 'verification', effectiveness_due_at: '2026-12-20T00:00:00Z' }, now)).toBeNull();
        expect(capaNext({ ...base, status: 'verification', effectiveness_due_at: '2026-12-01T00:00:00Z' }, now)).toBe('effectiveness');
        expect(capaNext({ ...base, status: 'verification', effectiveness_result: 'effective' }, now)).toBe('close');
        expect(capaNext({ ...base, status: 'closed' })).toBeNull();
    });
});
