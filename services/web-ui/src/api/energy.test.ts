import { describe, expect, it } from 'vitest';
import { bandTotals, flattenTree, monthPeriod, sankeyOf, unmeteredShare, type BalanceNode, type Meter } from './energy';
import { isPathEnabled } from '@/lib/modules';
import type { ModuleCatalog } from './modules';

const meter = (id: number, name: string, parent: number | null, carrier: Meter['carrier'] = 'electricity'): Meter => ({
    id, name, parent_id: parent, site_id: 1, area_id: null, code: '', kind: parent ? 'sub' : 'general', carrier, tag_id: null,
    mode: 'counter', multiplier: 1, power_tag_id: null, cost_center: '', contracted_kw: null, peak_threshold_kw: null, enabled: true, notes: '',
});

const amount = (kwh: number, bands?: Record<string, number>) => ({
    quantity: kwh, kwh, primary_kwh: 0, tep: 0, co2_location: 0, co2_market: 0, cost: 0, by_band: bands, days: 1, known_hours: 24, period_hours: 24, coverage: 1,
});

describe('energy helpers', () => {
    it('a month is from the first to the first of the next, across the year', () => {
        expect(monthPeriod(new Date(2026, 11, 7))).toEqual({ from: '2026-12-01', to: '2027-01-01' });
        expect(monthPeriod(new Date(2026, 0, 15), -1)).toEqual({ from: '2025-12-01', to: '2026-01-01' });
    });

    it('flattens the meter tree with depths, children in name order, orphans as roots', () => {
        const flat = flattenTree([meter(1, 'Generale', null), meter(3, 'Linea B', 1), meter(2, 'Linea A', 1), meter(4, 'UTA', 3), meter(5, 'Orfano', 99)]);
        expect(flat.map((x) => `${x.depth}:${x.item.name}`)).toEqual(['0:Generale', '1:Linea A', '1:Linea B', '2:UTA', '0:Orfano']);
    });

    it('draws the balance as a Sankey: children and the unmetered share', () => {
        const roots: BalanceNode[] = [{
            meter: meter(1, 'Generale', null), amount: amount(100),
            children: [{ meter: meter(2, 'Linea', 1), amount: amount(70) }],
            unmetered: amount(30), unmetered_pct: 30,
        }];
        const s = sankeyOf(roots, 'Non misurato');
        expect(s.links).toEqual([
            { source: 'Generale', target: 'Linea', value: 70 },
            { source: 'Generale', target: 'Non misurato (Generale)', value: 30 },
        ]);
        expect(s.nodes).toHaveLength(3);
    });

    it('the unmetered share says for how much of the time the sub-meters are known', () => {
        const half = { ...amount(400), known_hours: 60, period_hours: 120, coverage: 0.5 };
        const roots: BalanceNode[] = [
            { meter: meter(1, 'A', null), amount: amount(500), unmetered: half },
            { meter: meter(2, 'B', null), amount: amount(300), unmetered: { ...amount(0), known_hours: 120, period_hours: 120 } },
            { meter: meter(3, 'C', null), amount: amount(900) },
        ];
        expect(unmeteredShare(roots)).toEqual({ pct: 50, coverage: 0.75 });
        expect(unmeteredShare([])).toEqual({ pct: null, coverage: null });
    });

    it('sums the bands of one carrier over the roots', () => {
        const roots: BalanceNode[] = [
            { meter: meter(1, 'A', null), amount: amount(10, { F1: 6, F2: 4 }) },
            { meter: meter(2, 'B', null), amount: amount(5, { F1: 1, F3: 4 }) },
            { meter: meter(3, 'Gas', null, 'natural_gas'), amount: amount(50, { F1: 50 }) },
        ];
        expect(bandTotals(roots, 'electricity')).toEqual({ F1: 7, F2: 4, F3: 4 });
    });

    it('the energy pages leave the menu when the module is off', () => {
        const catalog = {
            packs: [],
            modules: [
                { key: 'platform', pack: 'core', core: true, requires: [], nav_paths: ['/'], api_prefixes: [], name: { it: '', en: '' }, description: { it: '', en: '' } },
                { key: 'energy', pack: 'energy', core: false, requires: [], nav_paths: ['/energy', '/energy/meters', '/energy/settings'], api_prefixes: ['/api/energy'], name: { it: '', en: '' }, description: { it: '', en: '' } },
            ],
        } as unknown as ModuleCatalog;
        expect(isPathEnabled(catalog, new Set(['platform']), '/energy')).toBe(false);
        expect(isPathEnabled(catalog, new Set(['platform']), '/energy/meters')).toBe(false);
        expect(isPathEnabled(catalog, new Set(['platform', 'energy']), '/energy/settings')).toBe(true);
    });
});
