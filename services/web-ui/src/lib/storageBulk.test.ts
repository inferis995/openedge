import { describe, expect, it } from 'vitest';
import type { TagStorage } from '@/api/history';
import { MAX_AT_ONCE, previewOf, requestsFor } from './storageBulk';

const tag = (id: number, o: Partial<TagStorage> = {}): TagStorage => ({
    id, name: `t${id}`, code: `4000${id}`, path: 'Sede / Reparto / plc', data_type: 'REAL', unit: '°C',
    historize: true, mode: 'change', deadband: 0, min_interval_ms: 0, max_interval_s: null, trend_line: 'auto', line: 'linear', readings_24h: 10, last_at: 1, ...o,
});
const words = (v: { mode: string; deadband: number }) => `${v.mode} ${v.deadband}`;

describe('the change of many tags', () => {
    it('is told by groups of tags that go the same way, those that stay as they are apart', () => {
        const p = previewOf([tag(1), tag(2, { deadband: 0.5 }), tag(3, { deadband: 2 }), tag(4), tag(5, { data_type: 'BOOL', unit: '' })], { deadband: 0.5 }, words);
        expect(p.changed.map((x) => x.id)).toEqual([1, 3, 4]);
        expect(p.same).toBe(2);
        expect(p.groups.map((g) => [g.tags.map((x) => x.id), g.before, g.after])).toEqual([[[1, 4], 'change 0', 'change 0.5'], [[3], 'change 2', 'change 0.5']]);
        expect(p.errors).toEqual([]);
    });
    it('says in which tags it cannot be done', () => {
        const p = previewOf([tag(1), tag(2, { min_interval_ms: 5000 })], { mode: 'interval' }, words);
        expect(p.errors).toEqual([{ error: 'interval_missing', tags: [expect.objectContaining({ id: 1 })] }]);
        const q = previewOf([tag(1, { max_interval_s: 60 }), tag(2)], { min_interval_ms: 120_000 }, words);
        expect(q.errors.map((e) => [e.error, e.tags.length])).toEqual([['max_below_min', 1]]);
    });
    it('is asked for in as many requests as it takes', () => {
        const all = Array.from({ length: MAX_AT_ONCE + 1 }, (_, i) => ({ id: i + 1 }));
        const r = requestsFor(all, { historize: false });
        expect(r.map((x) => x.tag_ids.length)).toEqual([1000, 1]);
        expect(r[1]).toEqual({ tag_ids: [1001], historize: false });
    });
});
