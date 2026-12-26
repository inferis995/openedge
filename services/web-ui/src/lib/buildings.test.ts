import { describe, expect, it } from 'vitest';
import type { FddFault } from '@/api/buildings';
import { activeCost, duration, isActive, num, openSteps, parseRoles, sortFaults } from './buildings';

const t0 = Date.parse('2026-06-10T08:00:00Z');
const iso = (h: number) => new Date(t0 + h * 3600_000).toISOString();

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
    it('writes a number, and what rounds to nothing as zero', () => {
        expect(num(1.26, 'en')).toBe('1.3');
        expect(num(-0.04, 'en')).toBe('0');
        expect(num(-0.05, 'en')).toBe('-0.1');
        expect(num(undefined, 'en')).toBe('–');
    });
});
