import { describe, expect, it } from 'vitest';
import type { Criterion, Deadline } from '@/api/incidents';
import { deadlineTone, draftText, formatCountdown, fromLocalInput, liveState, stageNow, suggest, toLocalInput } from './incidents';

const now = Date.parse('2026-12-08T10:00:00Z');
const dl = (stage: Deadline['stage'], state: Deadline['state'], due?: string, extra: Partial<Deadline> = {}): Deadline =>
    ({ stage, state, due_at: due, basis: '', required: true, ...extra });

describe('countdown', () => {
    it('reads hours and minutes, days, and the time past a deadline', () => {
        expect(formatCountdown(23 * 3600 + 14 * 60, 'it')).toBe('23 h 14 min');
        expect(formatCountdown(2 * 86400 + 5 * 3600, 'it')).toBe('2 g 5 h');
        expect(formatCountdown(2 * 86400 + 5 * 3600, 'en')).toBe('2 d 5 h');
        expect(formatCountdown(45 * 60, 'en')).toBe('45 min');
        expect(formatCountdown(-3 * 3600 - 60, 'it')).toBe('−3 h 01 min');
    });

    it('colours a deadline by what it asks', () => {
        expect(deadlineTone(dl('early_warning', 'pending', '2026-12-09T08:00:00Z'), now)).toBe('info');
        expect(deadlineTone(dl('early_warning', 'pending', '2026-12-08T15:00:00Z'), now)).toBe('warning');
        expect(deadlineTone(dl('early_warning', 'pending', '2026-12-08T09:00:00Z'), now)).toBe('critical');
        expect(deadlineTone(dl('early_warning', 'overdue'), now)).toBe('critical');
        expect(deadlineTone(dl('early_warning', 'met'), now)).toBe('good');
        expect(deadlineTone(dl('early_warning', 'late'), now)).toBe('warning');
        expect(deadlineTone(dl('intermediate', 'waiting'), now)).toBe('neutral');
        expect(liveState(dl('notification', 'pending', '2026-12-08T09:59:00Z'), now)).toBe('overdue');
    });
});

describe('what to send now', () => {
    it('is the overdue or pending deadline due first', () => {
        const deadlines = [
            dl('early_warning', 'met'),
            dl('notification', 'pending', '2026-12-10T10:00:00Z'),
            dl('intermediate', 'overdue', '2026-12-09T10:00:00Z'),
            dl('progress', 'condition', '2027-01-10T10:00:00Z', { required: false }),
            dl('final', 'pending', '2027-01-10T10:00:00Z'),
        ];
        expect(stageNow({ deadlines, status: 'investigating', significant: true })).toBe('intermediate');
        expect(stageNow({ deadlines: deadlines.slice(0, 2), status: 'investigating', significant: null })).toBe('notification');
    });

    it('is nothing for an incident judged not significant or dismissed, the final report while it waits for the end of handling', () => {
        const deadlines = [dl('notification', 'pending', '2026-12-10T10:00:00Z')];
        expect(stageNow({ deadlines, status: 'open', significant: false })).toBeNull();
        expect(stageNow({ deadlines, status: 'dismissed', significant: null })).toBeNull();
        expect(stageNow({ deadlines: [dl('early_warning', 'met'), dl('final', 'waiting')], status: 'contained', significant: true })).toBe('final');
    });
});

describe('significance helper', () => {
    const text = { it: 'x', en: 'x' };
    const criteria: Criterion[] = [
        { key: 'op', group: 'directive', text, ref: 'Art. 23(3)(a)', binding: true },
        { key: 'acn4', group: 'acn', text, ref: 'IS-4', binding: true, uncertain: true, essential_only: true },
        { key: 'health', group: 'ir2690', text, ref: '2024/2690', binding: false, uncertain: true },
    ];
    it('reads the answers like the server', () => {
        expect(suggest(criteria, { op: 'yes' }, false).verdict).toBe('significant');
        expect(suggest(criteria, { op: 'no' }, false).verdict).toBe('not_significant');
        expect(suggest(criteria, { op: 'no' }, true)).toEqual({ verdict: 'to_assess', reasons: [], unknown: ['acn4'] });
        expect(suggest(criteria, { op: 'no', health: 'yes' }, false).verdict).toBe('to_assess');
        expect(suggest(criteria, {}, false).unknown).toEqual(['op']);
    });
});

describe('forms', () => {
    it('round-trips a time through a datetime-local field', () => {
        const iso = '2026-03-29T00:30:00.000Z';
        expect(fromLocalInput(toLocalInput(iso))).toBe(iso);
        expect(toLocalInput(undefined)).toBe('');
        expect(fromLocalInput('')).toBeUndefined();
    });

    it('writes a draft as text to paste', () => {
        const t = draftText({ stage_name: 'Pre-notifica', number: 'INC-2026-0001', reference: 'Art. 23(4)(a)',
            entity: [{ label: 'Denominazione', value: 'Acme' }], fields: [{ label: 'Titolo', value: '' }] });
        expect(t).toBe('Pre-notifica — INC-2026-0001\nArt. 23(4)(a)\n\nDenominazione: Acme\nTitolo: —');
    });
});
