import { describe, expect, it } from 'vitest';
import { axesThatFit, laneLayout, LANE_MIN, scaleKey, scaleRange, STATE_LANE, widest, type LanePen } from './trendLanes';
import { tickLabels, valueTicks } from './trendAxis';

const pen = (id: number, unit: string, o: Partial<LanePen> = {}): LanePen => ({ id, unit, hidden: false, own: false, state: false, ...o });

describe('lanes', () => {
    const pens = [pen(1, '°C'), pen(2, '°C'), pen(3, 'bar'), pen(4, '', { state: true }), pen(5, '°C', { own: true })];
    it('are one per unit, one per state, one for a pen with its own scale', () => {
        const { lanes, total } = laneLayout(pens, 'unit', 600);
        expect(lanes.map(l => [l.key, l.pens])).toEqual([['°C', [1, 2]], ['bar', [3]], ['=4', [4]], ['#5', [5]]]);
        expect(lanes[2].height).toBe(STATE_LANE);
        expect(total).toBeLessThanOrEqual(600);
        for (let i = 1; i < lanes.length; i++) expect(lanes[i].top).toBe(lanes[i - 1].top + lanes[i - 1].height);
    });
    it('or one per pen, or all laid over each other', () => {
        expect(laneLayout(pens, 'pen', 600).lanes.map(l => l.key)).toEqual(['#1', '#2', '#3', '=4', '#5']);
        const { lanes } = laneLayout(pens, 'overlay', 600);
        expect(lanes.map(l => [l.pens, l.scales])).toEqual([[[1, 2, 3, 5], ['°C', 'bar', '#5']], [[4], []]]);
    });
    it('without a unit two pens have nothing in common', () => {
        expect(scaleKey(pen(1, ''), 'unit')).not.toBe(scaleKey(pen(2, ''), 'unit'));
    });
    it('leave no trace of a hidden pen', () => {
        expect(laneLayout([pen(1, '°C', { hidden: true }), pen(2, 'bar')], 'unit', 400).lanes.map(l => l.key)).toEqual(['bar']);
        expect(laneLayout([pen(1, '°C', { hidden: true })], 'unit', 400)).toEqual({ lanes: [], total: 0 });
    });
    it('that do not fit make the chart longer: each keeps its scale', () => {
        const many = Array.from({ length: 12 }, (_, i) => pen(i + 1, `u${i}`));
        const { lanes, total } = laneLayout(many, 'unit', 500);
        expect(lanes.every(l => l.height === LANE_MIN)).toBe(true);
        expect(total).toBe(12 * LANE_MIN);
    });
    it('of states never leave less than half of the chart to curves laid over each other', () => {
        const { lanes, total } = laneLayout([pen(1, '°C'), ...Array.from({ length: 6 }, (_, i) => pen(i + 2, '', { state: true }))], 'overlay', 340);
        expect(lanes[0].height).toBe(170);
        expect(total).toBe(170 + 6 * STATE_LANE);
    });
});

describe('a scale', () => {
    it('is wide enough, ends on round numbers and stays put', () => {
        const a = scaleRange(undefined, [20.13, 24.87], null, 300);
        expect(a[0]).toBeLessThan(20.13);
        expect(a[1]).toBeGreaterThan(24.87);
        expect(scaleRange(undefined, [20.12, 24.86], null, 300)).toEqual(a);
    });
    it('from zero, of the tag, or typed', () => {
        expect(scaleRange('zero', [20, 24], null, 300)[0]).toBe(0);
        expect(scaleRange('zero', [-24, -20], null, 300)[1]).toBe(0);
        expect(scaleRange('range', [20, 24], [0, 100], 300)).toEqual([0, 100]);
        expect(scaleRange('range', [20, 24], null, 300)).toEqual(scaleRange(undefined, [20, 24], null, 300));
        expect(scaleRange({ min: -1, max: 7.5 }, [20, 24], [0, 100], 300)).toEqual([-1, 7.5]);
    });
    it('of a flat value has it inside, whatever its size', () => {
        for (const v of [0, 50, -3e-6, 123456789.12]) {
            const [lo, hi] = scaleRange(undefined, [v, v], null, 200);
            expect(lo).toBeLessThan(v);
            expect(hi).toBeGreaterThan(v);
            const labels = tickLabels(valueTicks(lo, hi, 200), 'it');
            expect(new Set(labels).size).toBe(labels.length);
        }
        expect(scaleRange(undefined, null, null, 200)[1]).toBeGreaterThan(0);
        expect(widest([null, [1, 2], [0, 1.5]])).toEqual([0, 2]);
    });
    it('is written while there is room, the one looked at first', () => {
        const c = ['a', 'b', 'c', 'd'].map(scale => ({ scale, width: 50 }));
        expect(axesThatFit(c, 'd', 160).map(x => x.scale)).toEqual(['a', 'b', 'd']);
        expect(axesThatFit(c, null, 10).map(x => x.scale)).toEqual(['a']);
    });
});
