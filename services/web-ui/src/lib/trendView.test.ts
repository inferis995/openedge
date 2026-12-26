import { describe, expect, it } from 'vitest';
import { around, decodeView, emptyView, encodeView, freeSlot, MAX_PENS, newPen, trendUrl, viewKey, type TrendView } from './trendView';

const decode = (s: string, now?: number) => decodeView(new URLSearchParams(s), now);
const full: TrendView = {
    pens: [
        { id: 12, slot: 3, hidden: true, width: 1, line: 'step', own: true, limits: true },
        { id: 3, slot: 0, hidden: false, width: 2, own: false, limits: false },
        { id: 7, slot: 11, hidden: false, width: 3, line: 'linear', own: false, limits: false },
    ],
    period: { from: 1798000000000, to: 1798003600123 }, live: false, compare: '2026-12-01',
    scales: { 'm³/h': { min: -1.5, max: 20 }, '#12': 'zero', 'a:b,c~d': 'range' },
    layout: 'overlay', forecast: true, show: ['limits', 'notes'], tab: 'distribution', xy: [3, 7],
};

describe('a view', () => {
    it('comes back from the address as it was', () => {
        expect(decode(encodeView(full))).toEqual(full);
        const usual = { ...emptyView(), pens: [newPen(1, 0)] };
        expect(decode(encodeView(usual))).toEqual(usual);
        expect(encodeView(usual)).toBe('pens=1~c1&range=24h&live=1');
        const quiet: TrendView = { ...usual, show: [], live: false, layout: 'pen' };
        expect(decode(encodeView(quiet))).toEqual(quiet);
    });
    it('uses only the parameters the server knows, each once, every pen by its number', () => {
        const q = new URLSearchParams(encodeView(full));
        const known = ['pens', 'range', 'from', 'to', 'live', 'cmp', 'y', 'lay', 'fc', 'show', 'tab', 'xy'];
        for (const k of q.keys()) { expect(known).toContain(k); expect(q.getAll(k)).toHaveLength(1); }
        for (const p of (q.get('pens') ?? '').split(',')) expect(p).toMatch(/^\d+(~|$)/);
    });
    it('is none when the address says nothing', () => {
        expect(decode('')).toBeNull();
        expect(decode('foo=1')).toBeNull();
    });
    it('takes what makes sense of a wrong address', () => {
        const v = decode('pens=1,1,-3,x,0,1.5,2~zz.c4.c99,5~c4&range=8g&from=x&cmp=2026-13-40&lay=pie&tab=nope&y=°C:5~1,bar:1~,kWh:a~b,%2525:r,%25E0:z&xy=1&live=1&show=limits,foo');
        expect(v?.pens.map(p => [p.id, p.slot])).toEqual([[1, 0], [2, 3], [5, 1]]);
        expect(v).toMatchObject({ period: { preset: '24h' }, compare: 'off', layout: 'unit', tab: 'pens', scales: { '%': 'range' }, show: ['limits'], live: true });
        expect(v?.xy).toBeUndefined();
    });
    it('gives every pen of a link its own colour', () => {
        expect(decode('pens=73,74,75')?.pens.map(p => p.slot)).toEqual([0, 1, 2]);
        expect(decode('pens=73,74~c1,75')?.pens.map(p => p.slot)).toEqual([1, 0, 2]);
        expect(freeSlot([{ slot: 0 }, { slot: 2 }])).toBe(1);
    });
    it('holds as many pens as the page lets add', () => {
        const ids = Array.from({ length: 40 }, (_, i) => i + 1);
        expect(decode(`pens=${ids.join(',')}`)?.pens).toHaveLength(MAX_PENS);
        expect(decode(trendUrl({ pens: ids }).split('?')[1])?.pens).toHaveLength(MAX_PENS);
    });
    it('is not live over yesterday or two fixed instants', () => {
        expect(decode('pens=1&range=yesterday&live=1')?.live).toBe(false);
        expect(decode('pens=1&range=today&live=1')?.live).toBe(true);
        expect(decode('pens=1&from=2026-12-01T00:00:00Z&to=2026-12-02T00:00:00Z&live=1')?.live).toBe(false);
    });
    it('without an end goes until now', () => {
        const now = Date.parse('2026-12-24T05:00:00Z');
        expect(decode('pens=1&from=2026-12-24T04:00:00Z', now)?.period).toEqual({ from: now - 3600e3, to: now });
    });
});

describe('a link from another page', () => {
    it('names the tags and the period', () => {
        expect(trendUrl({ pens: [4, 9, 4] })).toBe('/trend?pens=4~c1,9~c2&range=24h&live=1');
        expect(trendUrl({ pens: [4], period: { preset: 'yesterday' } })).toBe('/trend?pens=4~c1&range=yesterday');
        expect(trendUrl({ pens: [4], period: { from: '2026-12-23T20:00:00Z', to: '2026-12-23T21:00:00Z' } }))
            .toBe('/trend?pens=4~c1&from=2026-12-23T20:00:00.000Z&to=2026-12-23T21:00:00.000Z');
        expect(trendUrl({ pens: [4], limits: true })).toBe('/trend?pens=4~c1.t&range=24h&live=1');
        expect(decode(trendUrl({ pens: [4], period: { from: Date.now() - 1000 } }).split('?')[1])?.period).toHaveProperty('from');
    });
    it('of an alarm shows what came before and after it', () => {
        expect(around(10 * 3600e3, 20 * 3600e3, 1e12)).toEqual({ from: 8 * 3600e3, to: 22 * 3600e3 });
        expect(around(1e9, null, 1e9 + 1000)).toEqual({ from: 1e9 - 900e3, to: 1e9 + 1000 });
    });
});

it('a view is remembered for one user in one organization', () => {
    expect(new Set([viewKey(1, 1), viewKey(1, 2), viewKey(2, 1), viewKey(null, undefined)]).size).toBe(4);
});
