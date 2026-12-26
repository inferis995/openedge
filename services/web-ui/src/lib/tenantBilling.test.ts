import { describe, expect, it } from 'vitest';

import i18n from '@/i18n';
import { periodOf, previousPeriod, sharesTotal, statementNote, statementTone } from './tenantBilling';

describe('tenant billing helpers', () => {
    it('cuts the billing periods like the server', () => {
        expect(periodOf('monthly', '2026-02-14')).toEqual({ from: '2026-02-01', to: '2026-02-28' });
        expect(periodOf('bimonthly', '2026-04-30')).toEqual({ from: '2026-03-01', to: '2026-04-30' });
        expect(periodOf('quarterly', '2026-12-12')).toEqual({ from: '2026-10-01', to: '2026-12-31' });
        expect(periodOf('monthly', '2028-02-03').to).toBe('2028-02-29');
    });
    it('gives the period before', () => {
        expect(previousPeriod('monthly', '2026-01-10')).toEqual({ from: '2025-12-01', to: '2025-12-31' });
        expect(previousPeriod('bimonthly', '2026-03-05')).toEqual({ from: '2026-01-01', to: '2026-02-28' });
    });
    it('checks the shares', () => {
        expect(sharesTotal([{ tenant_id: 1, pct: 60 }, { tenant_id: 2, pct: 40 }])).toEqual({ total: 100, ok: true });
        expect(sharesTotal([{ tenant_id: 1, pct: 60 }, { tenant_id: 2, pct: 50 }]).ok).toBe(false);
        expect(sharesTotal([]).ok).toBe(false);
    });
    it('tones a statement', () => {
        expect(statementTone({ status: 'draft', kind: 'statement', estimated: true })).toBe('warning');
        expect(statementTone({ status: 'issued', kind: 'credit_note', estimated: false })).toBe('info');
    });
    it('recognizes the notes of the server', () => {
        expect(statementNote('tariff "Uffici" ends on 2026-03-31, before the period: its prices are used for the whole period')).toEqual({ key: 'tb.note_tariff_ended', a: 'Uffici', b: '31/03/2026' });
        expect(statementNote('rule "Comuni" (water) uses meter "Generale" of electricity')).toEqual({ key: 'tb.note_other_utility', a: 'Comuni', b: 'Generale' });
        expect(statementNote('something new')).toBeNull();
    });
    it('still says in the language of the page the notes of statements issued before', () => {
        expect(statementNote('a reading is missing: estimated at the daily average of the 30 days before')).toEqual({ key: 'tb.note_estimated', a: '30', b: undefined });
        for (const note of ['no power data in the period', 'the counter went down without a recorded replacement: counted from zero', 'readings missing and nothing to estimate from: add a manual reading']) {
            expect(i18n.exists(statementNote(note)?.key ?? '')).toBe(true);
        }
        // What the server writes now says more, and stays as it came.
        expect(statementNote('the counter went down without a recorded replacement: counted from zero, what it counted before is not known')).toBeNull();
    });
});
