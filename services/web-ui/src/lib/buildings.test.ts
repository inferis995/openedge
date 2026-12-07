import { describe, expect, it } from 'vitest';
import type { FddFault, HvacAction } from '@/api/buildings';
import { activeCost, duration, isActive, openSteps, parseRoles, runSegments, sortFaults, windowSegments } from './buildings';
import { airportState } from './airportState';

describe('airport systems on the synoptic', () => {
    it('colours a state by its fault and warning values', () => {
        expect(airportState(1, 0)).toBe('ok');
        expect(airportState(2, 0)).toBe('warning');
        expect(airportState(3, 0)).toBe('fault');
        expect(airportState(5, 0, [5, 6], [])).toBe('fault');
        expect(airportState(2, 0, [5], [])).toBe('ok');
        expect(airportState(true, 0, [1])).toBe('fault');
        expect(airportState(3, 2)).toBe('unknown');
        expect(airportState(undefined, 0)).toBe('unknown');
    });
});

const t0 = Date.parse('2026-06-10T08:00:00Z');
const iso = (h: number) => new Date(t0 + h * 3600_000).toISOString();

describe('gate timeline', () => {
    it('lays the windows on the span, clipped', () => {
        const s = windowSegments([{ start: iso(-1), end: iso(2), flights: [1] }, { start: iso(6), end: iso(9), flights: [2] }], t0, t0 + 8 * 3600_000);
        expect(s).toHaveLength(2);
        expect(s[0]).toEqual({ left: 0, width: 25 });
        expect(s[1].left).toBe(75);
        expect(s[1].width).toBe(25);
    });
    it('turns the commands into the stretches the HVAC ran', () => {
        const a: HvacAction[] = [
            { id: 1, gate_id: 1, gate: 'G1', action: 'on', reason: 'flight', ok: true, detail: '', at: iso(1) },
            { id: 2, gate_id: 1, gate: 'G1', action: 'off', reason: 'flight', ok: false, detail: 'refused', at: iso(2) },
            { id: 3, gate_id: 1, gate: 'G1', action: 'off', reason: 'flight', ok: true, detail: '', at: iso(3) },
            { id: 4, gate_id: 1, gate: 'G1', action: 'on', reason: 'manual', ok: true, detail: '', at: iso(6) },
        ];
        const s = runSegments(a, t0, t0 + 8 * 3600_000, t0 + 7 * 3600_000);
        expect(s.map(x => [x.left, x.width])).toEqual([[12.5, 25], [75, 12.5]]);
    });
});

describe('faults', () => {
    const f = (id: number, status: 'active' | 'cleared', cost: number, h: number) =>
        ({ id, status, cost_per_hour: cost, started_at: iso(h) }) as FddFault;
    it('puts the costliest active fault first', () => {
        const list = sortFaults([f(1, 'cleared', 9, 5), f(2, 'active', 1.5, 1), f(3, 'active', 3, 0), f(4, 'cleared', 1, 6)]);
        expect(list.map(x => x.id)).toEqual([3, 2, 4, 1]);
        expect(activeCost(list)).toBe(4.5);
    });
});

describe('work orders and forms', () => {
    it('knows the active states and the open steps', () => {
        expect(isActive('on_hold')).toBe(true);
        expect(isActive('completed')).toBe(false);
        expect(openSteps([{ done: true }, { done: false }])).toBe(1);
        expect(openSteps(undefined)).toBe(0);
    });
    it('reads the roles of a unit', () => {
        expect(parseRoles('supply_temp=12, heating_valve = 14\nbad=x,fan=0')).toEqual({ supply_temp: 12, heating_valve: 14 });
    });
    it('says a duration', () => {
        expect(duration(0.25)).toBe('15 min');
        expect(duration(2)).toBe('2 h');
        expect(duration(2.5)).toBe('2 h 30 min');
    });
});
