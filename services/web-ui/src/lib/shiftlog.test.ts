import { describe, expect, it } from 'vitest';

import type { LogEntry } from '@/api/shiftlog';
import { groupByShift, parseItems, parseLinks } from './shiftlog';

const entry = (id: number, shift: string, start: string | undefined, at: string): LogEntry => ({
    id, seq: id, kind: 'note', category: 'nota', shift_name: shift, shift_start: start, shift_id: start ? 1 : undefined, text: 't',
    links: [], open_items: [], via: 'web', author: 'mario', occurred_at: at, at, prev_hash: '', hash: '',
});

describe('shift logbook helpers', () => {
    it('reads links', () => {
        expect(parseLinks('tag:12, alarm:345 work_order:4')).toEqual([{ type: 'tag', id: 12 }, { type: 'alarm', id: 345 }, { type: 'work_order', id: 4 }]);
        expect(parseLinks('')).toEqual([]);
        expect(parseLinks('valve:3')).toBeNull();
        expect(parseLinks('tag:x')).toBeNull();
    });
    it('reads open items one per line', () => {
        expect(parseItems(' Verificare P3 \n\nOrdine 42 ')).toEqual(['Verificare P3', 'Ordine 42']);
    });
    it('groups consecutive entries by shift', () => {
        const g = groupByShift([
            entry(3, 'Notte', '2026-12-11T21:00:00Z', '2026-12-11T23:00:00Z'),
            entry(2, 'Notte', '2026-12-11T21:00:00Z', '2026-12-11T22:00:00Z'),
            entry(1, 'Pomeriggio', '2026-12-11T13:00:00Z', '2026-12-11T15:00:00Z'),
            entry(0, '', undefined, '2026-12-10T08:00:00Z'),
        ]);
        expect(g.map((x) => [x.shift, x.entries.length])).toEqual([['Notte', 2], ['Pomeriggio', 1], ['', 1]]);
    });
});
