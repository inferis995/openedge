import { chartTheme } from '@/hooks/useChartTheme';
import { describe, expect, it } from 'vitest';
import type { ChartData, Reason, TraceNode } from '@/api/mes';
import {
    allowedActions, controlChartOptions, flattenTree, formatDuration, paretoOption, parseValues, reasonTree,
    selectableReasons, traceLevels,
} from './mes';

const reason = (id: number, code: string, parent?: number, sort = 0, active = true): Reason => ({
    id, code, name: code, parent_id: parent, category: 'unplanned', oee_loss: '', color: '', sort_order: sort, active,
});

describe('MES helpers', () => {
    it('offers the actions the state allows', () => {
        expect(allowedActions('planned')).toEqual(['release', 'start']);
        expect(allowedActions('running')).toEqual(['pause', 'complete']);
        expect(allowedActions('paused')).toEqual(['resume', 'complete']);
        expect(allowedActions('closed')).toEqual([]);
    });

    it('formats durations', () => {
        expect(formatDuration(12)).toBe('12 s');
        expect(formatDuration(270)).toBe('4 min 30 s');
        expect(formatDuration(3900)).toBe('1 h 05 min');
    });

    it('builds the reason tree and offers its leaves', () => {
        const list = [reason(3, 'BRK.ELE', 1, 2), reason(1, 'BRK', undefined, 1), reason(2, 'BRK.MEC', 1, 1), reason(4, 'SET', undefined, 0),
            reason(5, 'OLD', undefined, 9, false)];
        const tree = reasonTree(list);
        expect(tree.map((n) => n.code)).toEqual(['SET', 'BRK', 'OLD']);
        expect(flattenTree(tree).map((n) => `${n.depth}:${n.code}`)).toEqual(['0:SET', '0:BRK', '1:BRK.MEC', '1:BRK.ELE', '0:OLD']);
        expect(selectableReasons(list).map((n) => n.code)).toEqual(['SET', 'BRK.MEC', 'BRK.ELE']);
    });

    it('makes a Pareto with minutes and the cumulative share', () => {
        const o = paretoOption([
            { key: '1', label: 'Guasto', count: 2, seconds: 900, share: 75, cumulative: 75 },
            { key: 'unjustified', label: '', count: 1, seconds: 300, share: 25, cumulative: 100 },
        ], (b) => b.label || 'non giustificato', { minutes: 'min', cumulative: '%' });
        expect(o.xAxis.data).toEqual(['Guasto', 'non giustificato']);
        expect(o.series[0].data).toEqual([15, 5]);
        expect(o.series[1].data).toEqual([75, 100]);
    });

    it('marks the points that broke a rule and draws the dispersion chart', () => {
        const d: ChartData = {
            characteristic: {} as ChartData['characteristic'], trial: false, rule_names: {},
            limits: { chart: 'xbar_r', n: 3, cl: 10, ucl: 10.1, lcl: 9.9, sigma: 0.033, disp_cl: 0.05, disp_ucl: 0.13, disp_lcl: 0, subgroups: 20 },
            points: [
                { value: 10, ucl: 10.1, lcl: 9.9, z: 0, disp: 0.04, sample_id: 1, taken_at: '2026-12-07T08:00:00Z', violations: [] },
                { value: 10.4, ucl: 10.1, lcl: 9.9, z: 12, disp: 0.1, sample_id: 2, taken_at: '2026-12-07T08:10:00Z', violations: [1] },
            ],
        };
        const { main, disp } = controlChartOptions(d, { ucl: 'UCL', cl: 'CL', lcl: 'LCL', value: 'x', dispersion: 'R' });
        const pts = main.series[0].data as { itemStyle: { color: string } }[];
        expect(pts[0].itemStyle.color).toBe(chartTheme(false).series[0]);
        expect(pts[1].itemStyle.color).toBe(chartTheme(false).critical);
        expect(pts[0].itemStyle.color).not.toBe(pts[1].itemStyle.color);
        expect(disp?.series[0].data).toEqual([0.04, 0.1]);
        expect(controlChartOptions({ ...d, limits: { ...d.limits!, chart: 'p' } }, { ucl: '', cl: '', lcl: '', value: '', dispersion: '' }).disp).toBeNull();
    });

    it('groups a trace by depth', () => {
        const nodes = [{ type: 'lot', id: 1, depth: 0 }, { type: 'order', id: 10, depth: 1 }, { type: 'lot', id: 3, depth: 2 },
            { type: 'lot', id: 4, depth: 2 }] as TraceNode[];
        expect(traceLevels(nodes).map((l) => l.map((n) => n.id))).toEqual([[1], [10], [3, 4]]);
    });

    it('reads the values an operator types', () => {
        expect(parseValues('10.02 9.98; 10.01')).toEqual([10.02, 9.98, 10.01]);
        expect(parseValues('10.02,9.98,10.01')).toEqual([10.02, 9.98, 10.01]);
        expect(parseValues('9,98 10,02')).toEqual([9.98, 10.02]);
        expect(parseValues('10 abc')).toBeNull();
    });
});
