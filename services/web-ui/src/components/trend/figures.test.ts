import { describe, expect, it } from 'vitest';
import type { HistoryAnswer, HistorySeries, HistorySpan } from '@/api/history';
import { traceOf } from '@/lib/trendData';
import { formatInstant as figureInstant } from '@/lib/historyFormat';
import { formatInstant, fromField, toField } from '@/lib/trendFormat';
import { newPen, slotOf } from '@/lib/trendView';
import type { ChartPen, Scene } from './chart/scene';
import { Stage } from './chart/stage';
import type { Mark } from './chart/types';
import { grouped } from './chart/marks';
import { readPen } from './chart/reading';
import { drawnScale, measured, penFigures, scaleText } from './penFigures';
import { cameLive, nearest, whatIsThere } from './readingsThere';
import type { PenTableProps } from './PenTable';

const H = 3600e3, T0 = Date.UTC(2026, 11, 24);

describe('the instant of a note', () => {
    it('is written on the plant\'s clock and read back', () => {
        for (const tz of ['Europe/Rome', 'America/New_York', 'Asia/Kolkata']) expect(fromField(toField(T0 + 5000, tz), tz)).toBe(T0 + 5000);
        expect(toField(T0, 'Europe/Rome')).toBe('2026-12-24T01:00:00');
        expect(fromField('2026-12-24T01:00', 'Europe/Rome')).toBe(T0);
        expect(fromField('', 'Europe/Rome')).toBeNull();
    });
});

it('writes the day before the month in both languages, on the chart as in the figures beside it', () => {
    const at = Date.UTC(2025, 10, 5, 9);
    for (const lang of ['it', 'en']) {
        expect(formatInstant(at, 'Europe/Rome', lang)).toBe('05/11/2025, 10:00:00');
        expect(figureInstant(at, 'Europe/Rome', lang)).toBe('05/11/2025 10:00');
    }
});

it('a pen given a colour already taken keeps it apart by its dash', () => {
    const pens = [newPen(1, 0), newPen(2, 1), newPen(3, 6)];
    expect(slotOf(1, pens[1], pens)).toBe(1);
    expect(slotOf(2, pens[1], pens)).toBe(2);
    expect(slotOf(0, pens[1], pens)).toBe(12);
});

describe('what is there', () => {
    const answer = (...s: Partial<HistorySeries>[]) => ({ series: s.map((x, i) => ({ id: i + 1, mode: 'raw', times: [], columns: { value: [] }, ...x })) }) as unknown as HistoryAnswer;
    it('tells a value held from before from one read, and from nothing', () => {
        expect(whatIsThere(answer({ times: [1], columns: { value: [3] } }), [1])).toEqual({ read: true, value: true });
        expect(whatIsThere(answer({ before: { time: 0, value: 3, quality: 0 } }), [1])).toEqual({ read: false, value: true });
        expect(whatIsThere(answer({ before: { time: 0, value: null, quality: 2 } }), [1])).toEqual({ read: false, value: false });
        expect(whatIsThere(answer({ times: [1], columns: { value: [3] } }, {}), [2])).toEqual({ read: false, value: false }); // the first is hidden
    });
    it('finds the nearest reading outside the window: the last before, or the first after', () => {
        const span = { tags: [{ tag_id: 1, first: 100, last: { time: 900, value: 1 } }, { tag_id: 2, first: 500, last: { time: 700, value: 1 } }] } as unknown as HistorySpan;
        expect(nearest(span, [1, 2], { from: 1000, to: 2000 })).toEqual({ at: 900, which: 'last' });
        expect(nearest(span, [2], { from: 1000, to: 2000 })).toEqual({ at: 700, which: 'last' });
        expect(nearest(span, [1, 2], { from: 0, to: 50 })).toEqual({ at: 100, which: 'first' });
        expect(nearest(span, [], { from: 0, to: 50 })).toBeNull();
        expect(nearest(undefined, [1], { from: 0, to: 50 })).toBeNull();
    });
    it('changes when something comes live, not for what was held from before', () => {
        const stage = new Stage();
        const one = { id: 1, name: 'T', code: '', path: '', data_type: 'REAL', unit: '', decimals: 1, historize: true, line: 'linear', mode: 'raw', source: 'raw', times: [], columns: { value: [] }, quality: [], known_until: T0 + H, before: { time: T0 - H, value: 3, quality: 0 } } as unknown as HistorySeries;
        stage.show(new Map([[1, traceOf(one, { start: T0, end: T0 + H })]]), true, T0 + H);
        stage.look({ from: T0, to: T0 + H });
        expect(cameLive(stage, [1])).toBe(false);
        stage.lost(T0 + H / 4);
        expect(cameLive(stage, [1])).toBe(false);
        stage.receive(new Map([[1, { value: 4, timestamp: T0 + H / 2, quality: 192 }]]));
        expect(cameLive(stage, [1])).toBe(true);
        expect(cameLive(stage, [2])).toBe(false);
    });
});

describe('marks', () => {
    const scene = { left: 100, plotWidth: 1000, window: { from: 0, to: 1000 } } as Scene;
    const mark = (id: string, from: number, to: number | null, open = false): Mark => ({ id, kind: 'alarm', from, to, open, tone: 'warning', title: id, text: '' });
    it('too near each other are one, and those outside are not there', () => {
        const g = grouped([mark('b', 503, null), mark('a', 500, null), mark('c', 800, 900), mark('d', 2000, null), mark('e', -50, -10)], scene, 950);
        expect(g.map(x => x.marks.map(m => m.id))).toEqual([['a', 'b'], ['c']]);
        expect(g[1]).toMatchObject({ x: 900, width: 100 });
    });
    it('still going on reach now, begun before the window start with it', () => {
        expect(grouped([mark('a', -500, null, true)], scene, 950)).toMatchObject([{ x: 100, width: 950 }]);
    });
});

describe('the value under the cursor', () => {
    const one = (line: 'linear' | 'step') => ({ id: 1, name: 'T', code: '', path: '', data_type: 'REAL', unit: 'mg/l', decimals: 1, historize: true, line, mode: 'raw', source: 'raw', times: [T0, T0 + 8 * H], columns: { value: [6, 8] }, quality: [0, 0], known_until: T0 + 12 * H }) as unknown as HistorySeries;
    const pen: ChartPen = { ...newPen(1, 0), label: 'T', tag: { name: 'T', unit: 'mg/l', data_type: 'REAL', decimals: 1 } };
    const read = (at: number, line: 'linear' | 'step' = 'linear') => {
        const stage = new Stage();
        stage.show(new Map([[1, traceOf(one(line), { start: T0, end: T0 + 24 * H })]]), false, T0 + 12 * H);
        stage.look({ from: T0, to: T0 + 24 * H });
        return readPen(stage, pen, at, { lang: 'it', tz: 'Europe/Rome', words: { yes: 'Vero', no: 'Falso', none: '', doubtful: '', hatched: '' } }, ((key: string, o?: object) => `${key} ${Object.values(o ?? {}).join(' ')}`.trim()) as never);
    };
    it('on a line between two far readings says which two, and on a reading nothing', () => {
        expect(read(T0 + 4 * H)).toMatchObject({ text: '7,0', note: 'trendPage.read_between 24/12, 01:00 – 09:00' });
        expect(read(T0).note).toBeUndefined();
        expect(read(T0 + 8 * H).note).toBeUndefined();
    });
    it('held says when it was read', () => {
        expect(read(T0 + 4 * H, 'step')).toMatchObject({ text: '6,0', note: 'trendPage.read_at 24/12, 01:00:00' });
        expect(read(T0 + 11 * H)).toMatchObject({ text: '8,0', note: 'trendPage.read_at 24/12, 09:00:00' });
        expect(read(T0 + 13 * H)).toMatchObject({ text: '–', note: 'trendPage.read_after' });
    });
});

describe('the figures of a pen', () => {
    const pen = (data_type = 'REAL'): ChartPen => ({ ...newPen(1, 0), label: 'T', tag: { name: 'T', unit: '°C', data_type, decimals: 1 } });
    const stage = new Stage();
    stage.traces = new Map([[1, traceOf({
        id: 1, name: 'T', code: '', path: '', data_type: 'REAL', unit: '°C', decimals: 1, historize: true, line: 'linear', mode: 'raw', source: 'raw',
        times: [T0, T0 + 4 * H], columns: { value: [20, 28] }, quality: [0, 0], known_until: T0 + 4 * H,
    }, { start: T0, end: T0 + 5 * H })]]);
    const props = (o: Partial<PenTableProps>) => ({
        stage, spec: { lang: 'it', layout: 'unit', pens: [pen()], words: { on: 'acceso', off: 'spento' } }, measure: { a: null, b: null }, between: undefined, betweenError: false, stats: undefined,
        statsError: false, scales: () => null, ...o,
    }) as unknown as PenTableProps;

    it('at two instants are the values there, the difference, how fast, and the server\'s average', () => {
        const between = new Map([[1, { average: 23.25 }]]) as unknown as PenTableProps['between'];
        expect(measured(props({ measure: { a: T0 + H, b: T0 + 3 * H }, between }), pen())).toEqual({ a: '22,0', b: '26,0', delta: '+4,0', slope: '2,00', average: '23,3' });
    });
    it('say how fast in more figures than the value has: a counter in whole kWh moves by 1.4 an hour', () => {
        const counter = { ...pen('DINT'), tag: { ...pen('DINT').tag, unit: 'kWh', decimals: 0 } };
        const slow = new Stage();
        slow.traces = new Map([[1, traceOf({
            id: 1, name: 'T', code: '', path: '', data_type: 'DINT', unit: 'kWh', decimals: 0, historize: true, line: 'linear', mode: 'raw', source: 'raw',
            times: [T0, T0 + 5 * H], columns: { value: [100, 107] }, quality: [0, 0], known_until: T0 + 5 * H,
        }, { start: T0, end: T0 + 5 * H })]]);
        expect(measured(props({ stage: slow, measure: { a: T0, b: T0 + 5 * H } }), counter)).toMatchObject({ a: '100', b: '107', delta: '+7', slope: '1,40' });
    });
    it('are not made up where there is no value, or for a state', () => {
        expect(measured(props({ measure: { a: T0 + H, b: T0 + 4.5 * H } }), pen())).toMatchObject({ a: '22,0', b: '–', delta: '–', slope: '–' });
        expect(measured(props({ measure: { a: T0, b: T0 + 4 * H } }), pen('INT'))).toMatchObject({ delta: '+8,0' });
        expect(measured(props({ measure: { a: T0, b: null } }), pen())).toMatchObject({ a: '20,0', b: '–', delta: '–', average: '–' });
        const measure = { a: T0, b: T0 + H };
        expect([measured(props({ measure }), pen()).average, measured(props({ measure, betweenError: true }), pen()).average]).toEqual(['…', '–']);
        expect(penFigures(props({}), pen('BOOL')).window).toEqual({ min: '–', average: '–', max: '–' });
    });
    it('say when they are being asked for, and when they did not come', () => {
        expect(penFigures(props({}), pen()).window.average).toBe('…');
        expect(penFigures(props({ statsError: true }), pen()).window.average).toBe('–');
        const stats = new Map([[1, { min: 1, average: 2.25, max: 3 }]]) as unknown as PenTableProps['stats'];
        expect(penFigures(props({ stats }), pen()).window).toEqual({ min: '1,0', average: '2,3', max: '3,0' });
        expect(penFigures(props({ stats }), { ...pen(), id: 2 }).window.min).toBe('…'); // a pen just added
    });
    it('have the scale it is drawn on, and say when it is of others too', () => {
        const other = (o: Partial<ChartPen>) => penFigures(props({ spec: { ...props({}).spec, pens: [pen(), { ...pen(), id: 2, ...o }] } }), pen()).shares;
        expect([other({}), other({ hidden: true }), other({ own: true }), other({ tag: { ...pen().tag, unit: 'bar' } })]).toEqual([true, false, false, false]);
        const scene = { lanes: [{ ranges: [{ pens: [1], min: 58.45, max: 60, ticks: { at: [59, 60], decimals: 1 } }] }] } as unknown as Scene;
        expect(scaleText(drawnScale(scene, 1), 'it')).toBe('58,45 – 60,00');
        expect(scaleText(drawnScale(scene, 2), 'it')).toBe('–');
        expect(scaleText(drawnScale(null, 1), 'it')).toBe('–');
    });
});
