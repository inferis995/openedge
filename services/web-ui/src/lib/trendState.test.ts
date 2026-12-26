import { describe, expect, it } from 'vitest';
import { bounded, initialState, MIN_SPAN, trendReducer, zoomed, type TrendAction, type TrendState } from './trendState';
import { emptyView, MAX_PENS } from './trendView';

const now = Date.parse('2026-12-24T05:00:00Z'), H = 3600e3, tz = 'Europe/Rome';
const run = (s: TrendState, ...a: TrendAction[]) => a.reduce(trendReducer, s);
const start = () => initialState(emptyView());

describe('pens', () => {
    it('get a colour each, which they keep when another goes', () => {
        const s = run(start(), { type: 'add', ids: [5, 6, 7] }, { type: 'remove', ids: [6] }, { type: 'add', ids: [8, 5] });
        expect(s.view.pens.map(p => [p.id, p.slot])).toEqual([[5, 0], [7, 2], [8, 1]]);
    });
    it('are no more than can be asked for', () => {
        const s = run(start(), { type: 'add', ids: Array.from({ length: 40 }, (_, i) => i + 1) });
        expect(s.view.pens).toHaveLength(MAX_PENS);
        expect(trendReducer(s, { type: 'add', ids: [99] })).toBe(s);
    });
    it('are moved and changed; what was theirs goes with them', () => {
        let s = run(start(), { type: 'add', ids: [1, 2, 3] }, { type: 'move', id: 3, to: 0 }, { type: 'move', id: 1, to: 99 }, { type: 'pen', id: 2, change: { hidden: true } });
        expect(s.view.pens.map(p => p.id)).toEqual([3, 2, 1]);
        expect(s.view.pens[1].hidden).toBe(true);
        s = run(s, { type: 'scale', key: '#2', mode: 'zero' }, { type: 'xy', xy: [2, 3] }, { type: 'remove', ids: [2] });
        expect(s.view.scales).toEqual({});
        expect(s.view.xy).toBeUndefined();
    });
});

describe('periods', () => {
    it('by name are followed live, and one goes back to the last ones', () => {
        const s = run(start(), { type: 'period', period: { preset: '1h' } }, { type: 'look', from: now - 1000, to: now - 500 }, { type: 'look', from: now - 900, to: now - 800 });
        expect(s.view).toMatchObject({ live: false, period: { from: now - 900, to: now - 800 } });
        const b = run(s, { type: 'back' }, { type: 'back' });
        expect(b.view).toMatchObject({ live: true, period: { preset: '1h' } });
        expect(run(b, { type: 'forward' }).view.period).toEqual({ from: now - 1000, to: now - 500 });
        expect(run(b, { type: 'back' }, { type: 'back' }).view.period).toEqual({ preset: '24h' });
        expect(run(b, { type: 'look', from: 1, to: 1000 }).forward).toEqual([]);
    });
    it('stop where they are, and follow again', () => {
        const s = run(start(), { type: 'period', period: { preset: '8h' } }, { type: 'live', on: false, window: { from: now - 8 * H, to: now } });
        expect(s.view).toMatchObject({ live: false, period: { from: now - 8 * H, to: now } });
        expect(run(s, { type: 'live', on: true, window: { from: 0, to: 1 } }).view).toMatchObject({ live: true, period: { preset: '8h' } });
    });
    it('of the calendar step by the calendar', () => {
        const w = { from: now - H, to: now };
        const by = (s: TrendState, n: -1 | 1, window = w) => trendReducer(s, { type: 'step', by: n, window, now, tz });
        const today = run(start(), { type: 'period', period: { preset: 'today' } });
        expect(by(today, -1).view).toMatchObject({ period: { preset: 'yesterday' }, live: false });
        expect(by(by(today, -1), 1).view).toMatchObject({ period: { preset: 'today' }, live: true });
        const lastmonth = run(start(), { type: 'period', period: { preset: 'lastmonth' } });
        const november = { from: Date.parse('2026-10-31T23:00:00Z'), to: Date.parse('2026-11-30T23:00:00Z') };
        expect(by(lastmonth, -1, november).view.period).toEqual({ from: Date.parse('2026-09-30T22:00:00Z'), to: Date.parse('2026-10-31T23:00:00Z') });
    });
    it('step by their own length and end up live again', () => {
        const s = run(start(), { type: 'period', period: { preset: '1h' } });
        const back = trendReducer(s, { type: 'step', by: -1, window: { from: now - H, to: now }, now, tz });
        expect(back.view).toMatchObject({ live: false, period: { from: now - 2 * H, to: now - H } });
        const fwd = trendReducer(back, { type: 'step', by: 1, window: { from: now - 2 * H, to: now - H }, now: now + 60e3, tz });
        expect(fwd.view.period).toEqual({ from: now - H, to: now });
        expect(trendReducer(fwd, { type: 'step', by: 1, window: { from: now - H, to: now }, now: now + 60e3, tz }).view).toMatchObject({ live: true, period: { preset: '1h' } });
    });
    it('are zoomed around an instant and never too short', () => {
        expect(zoomed({ from: 0, to: 1000 }, 0.5, 200)).toEqual({ from: 100, to: 600 });
        const { from, to } = bounded(1000, 1001);
        expect(to - from).toBe(MIN_SPAN);
    });
});

it('layers, layout and scales are kept as they are set', () => {
    const s = run(start(), { type: 'layer', layer: 'limits', on: true }, { type: 'layer', layer: 'notes', on: false }, { type: 'layout', layout: 'overlay' },
        { type: 'scale', key: 'bar', mode: { min: 0, max: 5 } }, { type: 'scale', key: '°C', mode: 'zero' }, { type: 'scale', key: '°C', mode: null });
    expect(s.view).toMatchObject({ show: ['limits', 'alarms', 'outages'], layout: 'overlay', scales: { bar: { min: 0, max: 5 } } });
});
