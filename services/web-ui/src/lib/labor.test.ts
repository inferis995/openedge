import { describe, expect, it } from 'vitest';
import { decHours, efficiencyTone, fmtHours, isLaborCode, parseScan, shiftEndsIn } from './labor';

describe('labor helpers', () => {
    it('writes hours and minutes', () => {
        expect(fmtHours(5400)).toBe('1:30');
        expect(fmtHours(59)).toBe('0:01');
        expect(fmtHours(0)).toBe('0:00');
        expect(fmtHours(-5)).toBe('0:00');
        expect(fmtHours(undefined)).toBe('–');
        expect(decHours(5400)).toBe(1.5);
    });

    it('knows the codes the server takes', () => {
        for (const ok of ['a', 'setup', 'line_2', 'x'.repeat(40)]) expect(isLaborCode(ok)).toBe(true);
        for (const no of [undefined, '', '2nd', '_a', 'pulizia linea', 'è', 'Setup', 'x'.repeat(41)]) expect(isLaborCode(no)).toBe(false);
    });

    it('reads a scanned code: the OE: prefixes, a badge reader\'s Enter, a plain code', () => {
        expect(parseScan('OE:OP:42')).toEqual({ kind: 'operation', value: '42' });
        expect(parseScan('oe:ord:OP-77')).toEqual({ kind: 'order', value: 'OP-77' });
        expect(parseScan('OE:WO:WO-2026-00001')).toEqual({ kind: 'work_order', value: 'WO-2026-00001' });
        expect(parseScan('OE:B:0042\r\n')).toEqual({ kind: 'operator', value: '0042' });
        expect(parseScan('  OP-77 ')).toEqual({ kind: 'code', value: 'OP-77' });
    });

    it('warns of the shift end only near it, and only for a running entry', () => {
        const now = Date.parse('2026-12-07T13:51:00Z');
        const e = { open: true, shift_end: '2026-12-07T14:00:00Z' };
        expect(shiftEndsIn(e, 10, now)).toBe(9);
        expect(shiftEndsIn(e, 5, now)).toBeNull();
        expect(shiftEndsIn({ ...e, open: false }, 10, now)).toBeNull();
        expect(shiftEndsIn({ open: true }, 10, now)).toBeNull();
        expect(shiftEndsIn(e, 10, Date.parse('2026-12-07T14:05:00Z'))).toBe(0);
    });

    it('colours efficiency', () => {
        expect(efficiencyTone(101)).toBe('good');
        expect(efficiencyTone(85)).toBe('warning');
        expect(efficiencyTone(16.7)).toBe('critical');
        expect(efficiencyTone(null)).toBe('neutral');
    });
});
