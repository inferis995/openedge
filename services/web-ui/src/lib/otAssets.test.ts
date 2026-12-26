import { describe, expect, it } from 'vitest';
import type { Conduit, Diagram, Zone } from '@/api/otAssets';
import {
    autoLayout, boxSize, chipCapacity, chipPosition, connectedOrder, diagramBoxes, edgePoint, exposureTone, extent, link, parseRule,
    ruleText, zoneAt,
} from './otAssets';

const zone = (id: number, name: string, layout: Zone['layout'] = null): Zone => ({
    id, name, description: '', sl_target: 2, site_id: null, site_name: '', area_id: null, area_name: '', color: '', layout, assets: 0,
    vulnerabilities: 0, kev: 0, max_exposure: 0, findings: 0, assessments: [],
});

const conduit = (a: number, b: number): Conduit => ({
    id: a * 10 + b, name: '', zone_a: a, zone_a_name: '', zone_b: b, zone_b_name: '', direction: 'both', rules: [],
    enforced_by_asset_id: null, enforced_by_name: '', sl_target: null, description: '', findings: 0,
});

describe('conduit rules', () => {
    it('reads the ways people write them', () => {
        expect(parseRule('s7comm:102/tcp')).toEqual({ service: 's7comm', port: 102, transport: 'tcp' });
        expect(parseRule('https')).toEqual({ service: 'https', port: 0, transport: '' });
        expect(parseRule('502')).toEqual({ service: '', port: 502, transport: '' });
        expect(parseRule(':161/udp')).toEqual({ service: '', port: 161, transport: 'udp' });
        expect(parseRule('modbus 502/tcp')).toEqual({ service: 'modbus', port: 502, transport: 'tcp' });
        expect(parseRule('')).toBeNull();
        expect(parseRule('99999')).toBeNull();
        expect(parseRule('a b c')).toBeNull();
    });
    it('writes them back', () => {
        expect(ruleText({ service: 's7comm', port: 102, transport: 'tcp' })).toBe('s7comm 102/tcp');
        expect(ruleText({ service: '', port: 0, transport: '' })).toBe('*');
        expect(ruleText({ service: '', port: 161, transport: '' })).toBe('161/tcp+udp');
    });
});

describe('the diagram', () => {
    it('lays zones out without overlap, sized for their assets', () => {
        const zs = Array.from({ length: 7 }, (_, i) => ({ id: i + 1, assets: i * 2 }));
        const boxes = autoLayout(zs, 900);
        const list = Object.values(boxes);
        expect(list).toHaveLength(7);
        for (let i = 0; i < list.length; i++) {
            for (let j = i + 1; j < list.length; j++) {
                const a = list[i];
                const b = list[j];
                const overlap = a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;
                expect(overlap).toBe(false);
            }
        }
        for (const z of zs) expect(chipCapacity(boxes[z.id])).toBeGreaterThanOrEqual(z.assets);
        expect(boxSize(12).w).toBeGreaterThan(boxSize(1).w);
    });
    it('keeps saved boxes and puts new zones below them', () => {
        const d: Diagram = {
            zones: [zone(1, 'Cella', { x: 0, y: 0, w: 300, h: 200 }), zone(2, 'Nuova')], conduits: [],
            assets: [{ id: 9, site_id: null, area_id: null, name: 'PLC', role: 'plc', ip: '', zone_id: 2, vulnerabilities: 0, kev: false, exposure: 0 }], findings: [],
        };
        const b = diagramBoxes(d);
        expect(b[1]).toMatchObject({ x: 0, y: 0, w: 300 });
        expect(b[2].y).toBeGreaterThan(200);
    });
    it('draws lines from border to border', () => {
        const a = { x: 0, y: 0, w: 100, h: 100 };
        const b = { x: 300, y: 0, w: 100, h: 100 };
        expect(edgePoint(a, 350, 50)).toEqual({ x: 100, y: 50 });
        expect(link(a, b)).toEqual({ x1: 100, y1: 50, x2: 300, y2: 50 });
        expect(zoneAt({ 1: a, 2: b }, 320, 10)).toBe(2);
        expect(zoneAt({ 1: a, 2: b }, 200, 10)).toBeNull();
        expect(extent([a, b], 10)).toEqual({ x: -10, y: -10, w: 420, h: 120 });
        expect(chipPosition(a, 0).x).toBeGreaterThan(0);
    });
    it('puts zones joined by conduits next to each other', () => {
        const zs = [zone(1, 'A'), zone(2, 'B'), zone(3, 'C'), zone(4, 'D')];
        const order = connectedOrder(zs, [conduit(1, 3), conduit(3, 4)]).map((z) => z.id);
        expect(order.slice(0, 3)).toEqual([3, 1, 4]);
        expect(order).toHaveLength(4);
    });
    it('tones exposure', () => {
        expect(exposureTone(85)).toBe('critical');
        expect(exposureTone(45)).toBe('warning');
        expect(exposureTone(5)).toBe('info');
        expect(exposureTone(0)).toBe('neutral');
    });
});
