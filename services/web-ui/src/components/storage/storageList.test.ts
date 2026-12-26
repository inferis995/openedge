import { describe, expect, it } from 'vitest';
import type { TagStorage } from '@/api/history';
import { nextSort, pickRows, type StorageSort } from './storageList';

const now = Date.UTC(2026, 11, 24);
const tag = (id: number, name: string, o: Partial<TagStorage> = {}): TagStorage => ({
    id, name, code: `4000${id}`, path: 'Sede / Reparto / plc1', data_type: 'REAL', unit: '°C',
    historize: true, mode: 'change', deadband: 0, min_interval_ms: 0, max_interval_s: null, trend_line: 'auto', line: 'linear', readings_24h: 100, last_at: now - 1000, ...o,
});
const tags = [
    tag(1, 'forno 10'), tag(2, 'forno 9', { readings_24h: 200_000 }), tag(3, 'spento', { historize: false, last_at: null, readings_24h: 0 }),
    tag(4, 'nuovo', { last_at: null, readings_24h: 0, path: 'Sede / Reparto / plc2' }), tag(5, 'fermo', { last_at: now - 5 * 86400e3, readings_24h: 0 }),
];
const place: StorageSort = { by: 'place', down: false };
const ask = (o: Partial<Parameters<typeof pickRows>[1]> = {}) => pickRows(tags, { q: '', look: null, path: '', sort: place, ...o }, now, 600, 'it');
const ids = (o: Parameters<typeof ask>[0]) => ask(o).rows.map((r) => r.id);

describe('the list of the tags', () => {
    it('counts what there is to look at, whatever is being looked at', () => {
        expect(ask().counts).toEqual({ off: 1, never: 1, silent: 1, many: 1 });
        expect(ask({ look: 'never' }).counts).toEqual({ off: 1, never: 1, silent: 1, many: 1 });
        expect(ask({ path: 'Sede / Reparto / plc2' }).counts).toEqual({ off: 0, never: 1, silent: 0, many: 0 });
    });
    it('is narrowed by words, place and state', () => {
        expect(ids({ q: 'PLC1 forno' })).toEqual([1, 2]);
        expect(ids({ q: '40004' })).toEqual([4]);
        expect(ids({ look: 'many' })).toEqual([2]);
        expect(ids({ look: 'off' })).toEqual([3]);
    });
    it('is in the order asked for, numbers in names as numbers', () => {
        expect(ids({})).toEqual([1, 2, 3, 4, 5]);
        expect(ids({ q: 'forno', sort: nextSort(place, 'name') })).toEqual([2, 1]);
        const most = nextSort(place, 'readings');
        expect(ids({ sort: most })[0]).toBe(2);
        expect(ids({ sort: nextSort(most, 'readings') }).pop()).toBe(2);
        expect(ids({ q: 'f', sort: { by: 'last', down: false } })[0]).toBe(5);
    });
});
