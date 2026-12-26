import { expect, it } from 'vitest';
import type { HistoryTag } from '@/api/history';
import { newPen } from '@/lib/trendView';
import { namedPens, searchTags, type TrendTag } from './useTrendTags';

const tag = (id: number, name: string, path: string, unit = ''): TrendTag => ({
    id, name, code: `4000${id}`, path, unit, gatewayId: 1, gateway: '', area: '', site: '', historize: true,
    tag: { name, unit, data_type: 'REAL', decimals: 2 }, words: `${name} 4000${id} ${path} ${unit}`.toLowerCase(),
});
const tags = [tag(1, 'Pressione mandata', 'Sede / Pompe / plc1', 'bar'), tag(2, 'Temperatura', 'Sede / Forno / plc2', '°C'), tag(3, 'Mandata', 'Sede / Pompe / plc2', 'm³/h')];

it('a search takes every word anywhere, and puts first the names that begin so', () => {
    const found = (q: string) => searchTags(tags, q).map(x => x.id);
    expect(found('')).toEqual([1, 2, 3]);
    expect(found('mandata')).toEqual([3, 1]);
    expect(found('  POMPE   bar ')).toEqual([1]);
    expect(found('40002')).toEqual([2]);
    expect(found('forno bar')).toEqual([]);
});

it('two pens of the same name say of which gateway they are; one nobody knows has its number', () => {
    const answered = new Map([[1, { name: 'Portata', path: 'Sede / A / plc1' } as HistoryTag], [2, { name: 'Portata', path: 'Sede / A / plc2' } as HistoryTag]]);
    const listed = new Map(tags.map(x => [x.id, x]));
    expect(namedPens([1, 2, 3, 9].map((id, i) => newPen(id, i)), answered, listed).map(p => p.label)).toEqual(['Portata (plc1)', 'Portata (plc2)', 'Mandata', '#9']);
});
