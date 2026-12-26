import { describe, expect, it } from 'vitest';
import type { HistorySeries, Line } from '@/api/history';
import {
    append, common, eachSegment, extentOf, gapsOf, hasUncertain, laidOver, liveReading, lostContact, MAX_LIVE, readingsIn, renewed, statesOf, traceOf, valueAt,
    type Trace,
} from './trendData';

const H = 3600e3;
const series = (o: Partial<HistorySeries>): HistorySeries => ({
    id: 1, name: 'T1', code: '40001', path: 'Sede / Reparto / plc1', data_type: 'REAL', unit: '°C', decimals: 1, historize: true, line: 'linear',
    mode: 'raw', source: 'raw', times: [], columns: { value: [] }, ...o,
});
const raw = (pts: [number, number | null, (0 | 1 | 2)?][], o: Partial<HistorySeries> = {}, window = { start: 0, end: 100 }, line?: Line) => traceOf(series({
    times: pts.map(p => p[0]), columns: { value: pts.map(p => p[1]) }, quality: pts.map(p => p[2] ?? (p[1] === null ? 2 : 0)), known_until: window.end, ...o,
}), window, line);
const val = (tr: Trace, t: number) => valueAt(tr, t).value;
const segments = (tr: Trace, from = 0, to = 100) => {
    const out: number[][] = [];
    eachSegment(tr, from, to, (...s) => out.push([s[0], s[1], s[2], s[3]]));
    return out;
};

describe('the value at an instant', () => {
    it('of a straight line lies between the readings', () => {
        const tr = raw([[10, 0], [20, 10]]);
        expect(val(tr, 15)).toBe(5);
        expect(valueAt(tr, 15)).toMatchObject({ at: 10, between: true });
        expect(val(tr, 20)).toBe(10);
        expect(val(tr, 90)).toBe(10); // held to the end of what is known
        expect(valueAt(tr, 9)).toEqual({ value: null, why: 'none' });
    });
    it('of steps is the last reading, never one still to come', () => {
        const tr = raw([[10, 10], [20, 90]], { line: 'step' });
        expect(val(tr, 19.9)).toBe(10);
        expect(val(tr, 20)).toBe(90);
        expect(segments(tr)).toEqual([[10, 10, 20, 10], [20, 90, 100, 90]]);
    });
    it('follows the line the pen was given', () => {
        expect(val(raw([[10, 0], [20, 10]], {}, undefined, 'step'), 15)).toBe(0);
        expect(val(raw([[10, 0], [20, 10]], { line: 'step' }, undefined, 'linear'), 15)).toBe(5);
    });
    it('of a value every eight hours is there all along, from before the window', () => {
        const tr = raw([[4 * H, 7.44]], { before: { time: -4 * H, value: 7, quality: 0 }, after: { time: 12 * H, value: 8.44, quality: 0 } }, { start: 0, end: 8 * H });
        expect(val(tr, 0)).toBeCloseTo(7.22);
        expect(val(tr, 8 * H)).toBeCloseTo(7.94); // on its way to the reading after
        expect(segments(tr, 0, 8 * H).map(s => [s[0], s[2]])).toEqual([[0, 4 * H], [4 * H, 8 * H]]);
    });
    it('ends where the last value stops being known', () => {
        const tr = raw([[10, 5]], { known_until: 60 });
        expect(val(tr, 60)).toBe(5);
        expect(valueAt(tr, 61)).toEqual({ value: null, why: 'after' });
        expect(segments(tr)).toEqual([[10, 5, 60, 5]]);
    });
    it('does not exist where the reading was bad, and no line crosses it', () => {
        const tr = raw([[10, 1], [20, null], [40, 3]]);
        expect(val(tr, 15)).toBe(1); // held, not going towards a value that never came
        expect(valueAt(tr, 30)).toEqual({ value: null, why: 'bad' });
        expect(segments(tr)).toEqual([[10, 1, 20, 1], [40, 3, 100, 3]]);
        expect(gapsOf(tr, 0, 100)).toEqual([[0, 10], [20, 40]]);
    });
    it('does not exist in a window that begins inside an outage', () => {
        const tr = raw([[50, 9]], { before: { time: -10, value: null, quality: 2 } });
        expect(valueAt(tr, 5)).toEqual({ value: null, why: 'bad' });
        expect(gapsOf(tr, 0, 100)).toEqual([[0, 50]]);
    });
    it('says when it is doubtful', () => {
        const tr = raw([[10, 1], [20, 2, 1], [30, 3]]);
        expect(valueAt(tr, 25)).toMatchObject({ quality: 1 });
        expect(valueAt(tr, 35)).toMatchObject({ quality: 0 });
        expect(hasUncertain(tr, 0, 100)).toBe(true);
        expect(hasUncertain(tr, 31, 100)).toBe(false);
    });
    it('of nothing recorded', () => {
        const tr = raw([], { known_until: undefined });
        expect(val(tr, 5)).toBeNull();
        expect(gapsOf(tr, 0, 100)).toEqual([[0, 100]]);
        expect(extentOf(tr, 0, 100)).toBeNull();
    });
});

describe('intervals', () => {
    const tr = traceOf(series({
        mode: 'interval', interval: '10m', times: [0, 10, 20, 30], known_until: 38,
        columns: { value: [1, 2, null, 4], min: [0, 2, null, 4], max: [50, 2, null, 4] },
    }), { start: 0, end: 40 });
    it('have their average and what was in them', () => {
        expect(valueAt(tr, 5)).toEqual({ value: 1, quality: 0, at: 0, until: 10, between: false, min: 0, max: 50 });
        expect(valueAt(tr, 25)).toEqual({ value: null, why: 'bad' });
        expect(valueAt(tr, 39)).toEqual({ value: null, why: 'after' });
    });
    it('never hide a spike from the scale', () => {
        expect(extentOf(tr, 0, 40)).toEqual([0, 50]);
        expect(extentOf(tr, 12, 40)).toEqual([2, 4]);
    });
    it('leave a gap where nothing was known, not after now', () => {
        expect(gapsOf(tr, 0, 40)).toEqual([[20, 30]]);
    });
    it('go on with the live readings', () => {
        const live = renewed(tr, undefined, 40);
        expect(append(live, { time: 41, value: 6, quality: 0 })).toBe(true);
        expect(append(live, { time: 45, value: 8, quality: 0 })).toBe(true);
        live.known = 50;
        expect(val(live, 40)).toBe(4);
        expect(val(live, 43)).toBe(7);
        expect(val(live, 50)).toBe(8);
        expect(gapsOf(live, 0, 50)).toEqual([[20, 30]]);
    });
});

describe('states', () => {
    it('last until the next, whatever comes between', () => {
        const tr = raw([[10, 1], [20, 1], [30, 3], [40, null], [50, 0]], { data_type: 'INT', line: 'step' });
        expect(statesOf(tr, 0, 100)).toEqual([
            { t0: 10, t1: 30, value: 1, mixed: false, uncertain: false },
            { t0: 30, t1: 40, value: 3, mixed: false, uncertain: false },
            { t0: 50, t1: 100, value: 0, mixed: false, uncertain: false },
        ]);
    });
    it('that changed inside an interval are said to be several, not a third one', () => {
        const tr = traceOf(series({
            data_type: 'INT', line: 'step', mode: 'interval', times: [0, 10, 20], columns: { value: [1, 3, 3], min: [1, 1, 3], max: [1, 3, 3] }, known_until: 30,
        }), { start: 0, end: 30 });
        expect(statesOf(tr, 0, 30).map(s => [s.t0, s.t1, s.value, s.mixed])).toEqual([[0, 10, 1, false], [10, 20, 3, true], [20, 30, 3, false]]);
    });
});

describe('readings every tenth of a second', () => {
    it('are all there', () => {
        const start = 1798071700000;
        const pts = Array.from({ length: 100 }, (_, k): [number, number] => [start + k * 100, k]);
        const tr = raw(pts, {}, { start, end: start + 10_000 });
        const [a, z] = readingsIn(tr, start, start + 9_900);
        expect(z - a + 1).toBe(100);
        expect(val(tr, start + 1250)).toBe(12.5);
        expect(segments(tr, start, start + 10_000)).toHaveLength(100);
    });
});

describe('live', () => {
    const live = () => raw([[10, 1], [20, 2]], { known_until: 100 });
    it('takes what comes, once and in order', () => {
        const tr = live();
        expect(append(tr, { time: 110, value: 3, quality: 0 })).toBe(true);
        expect(append(tr, { time: 110, value: 4, quality: 0 })).toBe(false);
        expect(append(tr, { time: 15, value: 4, quality: 0 })).toBe(false);
        expect(tr.r.t).toEqual([10, 20, 110]);
    });
    it('reads the values of the channel', () => {
        const at = 1798089432531;
        const tr = live();
        expect(liveReading({ value: true, timestamp: at, quality: 192 }, tr)).toEqual({ time: at, value: 1, quality: 0 });
        expect(liveReading({ value: '3.5', timestamp: 1798089432, quality: 0 }, tr)).toEqual({ time: 1798089432000, value: 3.5, quality: 0 });
        expect(liveReading({ value: 7, timestamp: at, quality: 64 }, tr)).toMatchObject({ quality: 1 });
        expect(liveReading({ value: null, timestamp: at, quality: 0 }, tr)).toEqual({ time: at, value: null, quality: 2 });
        expect(liveReading({ value: 'x', timestamp: at, quality: 0 }, tr)).toBeNull();
        const text = raw([[10, 0]], { data_type: 'STRING', line: 'step', texts: ['Rossa 12'] });
        expect(liveReading({ value: 'Blu 3', timestamp: at, quality: 0 }, text)).toEqual({ time: at, value: 1, quality: 0 });
        expect(text.texts).toEqual(['Rossa 12', 'Blu 3']);
    });
    it('does not bridge the time nobody listened, and fills it when asked again', () => {
        const tr = live();
        tr.known = 100;
        lostContact(tr, 100);
        lostContact(tr, 105); // once is enough
        append(tr, { time: 5000, value: 9, quality: 0 });
        tr.known = 5010;
        expect(val(tr, 90)).toBe(2);
        expect(val(tr, 3000)).toBeNull();
        const fresh = renewed(raw([[10, 1], [20, 2], [2500, 7]], { known_until: 5005 }, { start: 0, end: 5005 }), tr, 5005);
        expect(fresh.r.t).toEqual([10, 20, 2500, 5000]);
        expect(val(fresh, 3000)).toBeCloseTo(7.4);
    });
    it('keeps what was not written yet, by its text', () => {
        const old = raw([[10, 0], [90_000, 1]], { data_type: 'STRING', line: 'step', texts: ['A', 'B'] });
        const fresh = renewed(raw([[10, 0]], { data_type: 'STRING', line: 'step', texts: ['A'], known_until: 91_000 }), old, 91_000);
        expect(fresh.texts[fresh.r.v[1] as number]).toBe('B');
    });
    it('goes on from the last reading stored, however long ago; intervals are stored up to now', () => {
        const old = raw([[10, 1], [20, 2], [30_000, 2.1], [60_000, 2.2]]);
        const one = raw([[10, 1], [20, 2]], { known_until: 91_000 });
        expect(renewed(one, old, 91_000).r.t).toEqual([10, 20, 30_000, 60_000]);
        const many = traceOf(series({ mode: 'interval', interval: '10s', times: [0, 80_000], known_until: 91_000, columns: { value: [1, 2], min: [1, 2], max: [1, 2] } }), { start: 0, end: 91_000 });
        append(old, { time: 88_000, value: 2.3, quality: 0 });
        expect(renewed(many, old, 91_000).r.t).toEqual([88_000]);
    });
    it('does not grow for ever', () => {
        const tr = live();
        for (let i = 0; i < MAX_LIVE + 10; i++) append(tr, { time: 1000 + i, value: i, quality: 0 });
        expect(tr.r.t.length).toBeLessThanOrEqual(MAX_LIVE);
        expect(tr.r.v[tr.r.v.length - 1]).toBe(MAX_LIVE + 9);
    });
});

it('a gap of a lane is where none of its pens has a value', () => {
    expect(common([[[0, 10], [20, 30]], [[5, 25]]])).toEqual([[5, 10], [20, 25]]);
    expect(common([[[0, 10]], []])).toEqual([]);
    expect(common([])).toEqual([]);
});

it('another period is laid over this one', () => {
    const tr = laidOver(raw([[10, 1], [20, 2]]), t => t + 1000);
    expect(val(tr, 1015)).toBe(1.5);
    expect(tr.known).toBe(1100);
});
