import { describe, expect, it } from 'vitest';
import type { HistorySeries } from '@/api/history';
import { traceOf } from '@/lib/trendData';
import { newPen, type PenView } from '@/lib/trendView';
import { paint } from './paint';
import { dashOf, layScene, rangeOf, timeOf, xOf, yOf, type ChartPen, type ChartSpec, type SceneData } from './scene';

const H = 3600e3, FROM = Date.UTC(2026, 11, 23), TO = FROM + 8 * H;
const size = { width: 1000, height: 500, scroll: 0 };
const measure = (s: string) => s.length * 6;

const pen = (id: number, unit: string, o: Partial<PenView> = {}, tag: Partial<ChartPen['tag']> = {}): ChartPen =>
    ({ ...newPen(id, id), label: `T${id}`, tag: { name: `T${id}`, unit, data_type: 'REAL', decimals: 1, ...tag }, ...o });
const spec = (pens: ChartPen[], o: Partial<ChartSpec> = {}): ChartSpec => ({
    pens, layout: 'unit', scales: {}, highlighted: null, tz: 'Europe/Rome', lang: 'it',
    words: { yes: 'acceso', no: 'spento', none: 'nessuna lettura', doubtful: 'a puntini', hatched: 'a tratteggio' } as unknown as ChartSpec['words'],
    theme: { series: ['a', 'b', 'c', 'd', 'e', 'f'] } as unknown as ChartSpec['theme'], ...o,
});
const trace = (id: number, values: (number | null)[], o: Partial<HistorySeries> = {}) => traceOf({
    id, name: `T${id}`, code: '', path: '', data_type: 'REAL', unit: '', decimals: 1, historize: true, line: 'linear', mode: 'raw', source: 'raw',
    times: values.map((_, i) => FROM + i * H), columns: { value: values }, quality: values.map(v => (v === null ? 2 : 0)), known_until: TO, ...o,
}, { start: FROM, end: TO });
const data = (o: Partial<SceneData> = {}): SceneData => ({ window: { from: FROM, to: TO }, now: TO, traces: new Map(), others: new Map(), forecasts: new Map(), ...o });

describe('a scene', () => {
    it('has a scale only where there is something to measure', () => {
        const s = layScene(spec([pen(1, '°C'), pen(2, 'bar')]), data({ traces: new Map([[1, trace(1, [20, 24])]]) }), size, measure);
        const [a, b] = s.lanes.map(l => l.ranges[0]);
        expect(a.ticks.at.length).toBeGreaterThanOrEqual(3);
        expect(b.ticks.at).toEqual([]);
        expect(b.labels).toEqual([]);
    });
    it('makes room for the numbers beside it, the same for every lane', () => {
        const traces = new Map([[1, trace(1, [0, 1])], [2, trace(2, [100_000, 250_000])]]);
        const s = layScene(spec([pen(1, '°C'), pen(2, 'kWh')]), data({ traces }), size, measure);
        expect(new Set(s.columns.map(c => c.width))).toEqual(new Set([s.left]));
        expect(s.left).toBeGreaterThanOrEqual(measure('250.000'));
        expect(s.left + s.plotWidth).toBeLessThan(size.width);
    });
    it('writes one scale per unit beside the other when all is overlaid, and never more than fit', () => {
        const pens = Array.from({ length: 12 }, (_, i) => pen(i + 1, `u${i}`));
        const traces = new Map(pens.map(p => [p.id, trace(p.id, [1, 1000])]));
        const s = layScene(spec(pens, { layout: 'overlay', highlighted: 12 }), data({ traces }), size, measure);
        expect(s.lanes).toHaveLength(1);
        expect(s.lanes[0].ranges).toHaveLength(12);
        expect(s.left).toBeLessThanOrEqual(size.width * 0.35);
        expect(s.columns.map(c => c.scale)).toContain('u11'); // the one looked at
        for (const p of pens) expect(rangeOf(s.lanes[0], p.id)?.pens).toEqual([p.id]);
    });
    it('has the thresholds, the other period and the forecast inside its scale', () => {
        const lines = [{ value: 85, label: 'H 85', tone: 'warning' as const }];
        const one = (o: Partial<SceneData>, p = pen(1, '°C')) => layScene(spec([p]), data({ traces: new Map([[1, trace(1, [20, 24])]]), ...o }), size, measure).lanes[0].ranges[0];
        expect(one({}).max).toBeLessThan(40);
        expect(one({}, { ...pen(1, '°C', { limits: true }), lines }).max).toBeGreaterThanOrEqual(85);
        expect(one({}, { ...pen(1, '°C', { limits: false }), lines }).max).toBeLessThan(40);
        expect(one({ others: new Map([[1, trace(1, [-10, 24])]]) }).min).toBeLessThanOrEqual(-10);
        expect(one({ forecasts: new Map([[1, { t: [TO], v: [50], lo: [44], hi: [61] } as never]]) }).max).toBeGreaterThanOrEqual(61);
    });
    it('gives a state a lane without numbers', () => {
        const s = layScene(spec([pen(1, '', {}, { data_type: 'BOOL' })]), data({ traces: new Map([[1, trace(1, [0, 1], { data_type: 'BOOL', line: 'step' })]]) }), size, measure);
        expect(s.lanes[0].states).toBe(true);
        expect(s.lanes[0].ranges).toEqual([]);
        expect(s.columns).toEqual([]);
    });
    it('goes from instants and values to places and back', () => {
        const s = layScene(spec([pen(1, '°C')]), data({ traces: new Map([[1, trace(1, [20, 24])]]) }), size, measure);
        expect(xOf(s, FROM)).toBe(s.left);
        expect(xOf(s, TO)).toBe(s.left + s.plotWidth);
        expect(timeOf(s, xOf(s, FROM + 3 * H))).toBeCloseTo(FROM + 3 * H, 3);
        const l = s.lanes[0], r = l.ranges[0];
        expect(yOf(l, r, r.min)).toBe(l.y + l.plotTop + l.plotHeight);
        expect(yOf(l, r, r.max)).toBe(l.y + l.plotTop);
    });
    it('scrolls its lanes and not its time axis', () => {
        const pens = Array.from({ length: 12 }, (_, i) => pen(i + 1, `u${i}`));
        const at = (scroll: number) => layScene(spec(pens), data(), { ...size, scroll }, measure);
        expect(at(0).total).toBeGreaterThan(at(0).axisTop);
        expect(at(50).lanes[3].y).toBe(at(0).lanes[3].y - 50);
        expect(at(50).axisTop).toBe(at(0).axisTop);
    });
    it('gives the seventh pen the first colour and another dash', () => {
        expect(dashOf(0)).toEqual([]);
        expect(dashOf(6)).not.toEqual([]);
        expect(new Set(Array.from({ length: 30 }, (_, i) => `${i % 6} ${dashOf(i).join()}`)).size).toBe(30);
    });
});

describe('a state', () => {
    /** The slanted and the upright lines drawn over the states, and the names of the lanes. */
    const drawn = (one: ReturnType<typeof trace>, p = pen(1, '', {}, { data_type: 'BOOL' })) => {
        const out = { slanted: 0, upright: 0, names: [] as string[] };
        let last = 0;
        const own: Record<string, unknown> = {
            measureText: (s: string) => ({ width: measure(s) }), fillText: (s: string) => out.names.push(s),
            moveTo: (x: number) => { last = x; }, strokeStyle: '',
            lineTo: (x: number) => { if (own.strokeStyle === 'grey') out[x === last ? 'upright' : 'slanted']++; },
        };
        const ctx = new Proxy(own, { get: (o, key) => o[key as string] ?? (() => {}) }) as unknown as CanvasRenderingContext2D;
        const what = data({ traces: new Map([[1, one]]) });
        const how = spec([p], { theme: { series: ['a', 'b', 'c', 'd', 'e', 'f'], muted: 'grey', grid: 'g', axis: 'x' } as unknown as ChartSpec['theme'] });
        paint(ctx, layScene(how, what, size, measure), how, what);
        return out;
    };
    const step = { data_type: 'BOOL', line: 'step' } as const;
    it('is hatched where the readings are uncertain, and its lane says so', () => {
        const got = drawn(trace(1, [0, 1, 0], { ...step, quality: [0, 1, 0] }));
        expect(got.slanted).toBeGreaterThan(0);
        expect(got.names).toContain('T1, a tratteggio');
    });
    it('has another sign where it changed too often to be drawn', () => {
        const times = Array.from({ length: 400 }, (_, i) => FROM + H + i * 1000);
        // One of them uncertain: it does not make the others uncertain.
        const got = drawn(trace(1, times.map((_, i) => i % 2), { ...step, times, quality: times.map((_, i) => (i === 200 ? 1 : 0)) }));
        expect(got.upright).toBeGreaterThan(0);
        expect(got.slanted).toBe(0);
    });
});

describe('what is written on the chart', () => {
    const written = (pens: ChartPen[], o: Partial<ChartSpec> = {}) => {
        const said: { text: string; x: number; y: number }[] = [];
        const ctx = new Proxy({}, {
            get: (_, key) => (key === 'measureText' ? (s: string) => ({ width: measure(s) }) : key === 'fillText' ? (text: string, x: number, y: number) => { said.push({ text, x, y }); } : () => {}),
            set: () => true,
        }) as unknown as CanvasRenderingContext2D;
        const what = data({ traces: new Map(pens.map(p => [p.id, trace(p.id, [20, 24])])) });
        const one = spec(pens, o);
        paint(ctx, layScene(one, what, size, measure), one, what);
        return said.filter(s => s.text.startsWith('H '));
    };
    const limited = (id: number, unit: string, at: number) => ({ ...pen(id, unit, { limits: true }), lines: [{ value: at, label: `H ${at}`, tone: 'warning' as const }] });
    it('is whose a threshold is, when there are other curves beside it', () => {
        expect(written([limited(1, '°C', 68), limited(2, 'bar', 6)]).map(s => s.text)).toEqual(['H 68', 'H 6']);
        expect(written([limited(1, '°C', 68), limited(2, '°C', 70)]).map(s => s.text)).toEqual(['H 68 T1', 'H 70 T2']);
        expect(written([limited(1, '°C', 68), pen(2, 'bar')], { layout: 'overlay' }).map(s => s.text)).toEqual(['H 68 T1']);
    });
    it('does not lie over what is written already: thresholds near each other are named side by side', () => {
        const [a, b, c] = written([limited(1, '°C', 68), limited(2, '°C', 68.2), limited(3, '°C', 40)]);
        expect(Math.abs(a.y - b.y)).toBeLessThan(14);
        expect(b.x).toBeGreaterThan(a.x + measure(a.text));
        expect(c.x).toBe(a.x);
    });
});
