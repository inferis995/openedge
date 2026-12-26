import { describe, expect, it } from 'vitest';
import type { Layout } from '@/api/otAssets';
import { fitText, levelBands, levelLayout, pathOf, routes, zoneLevel, type Pt } from './zoneDrawing';

const roles = (...r: string[]) => r.map((role) => ({ role }));

/** Whether a line passes inside a box, its border left out. */
function through(points: Pt[], b: Layout): boolean {
    return points.slice(1).some((q, i) => {
        const p = points[i];
        return Math.max(p.x, q.x) > b.x + 1 && Math.min(p.x, q.x) < b.x + b.w - 1 && Math.max(p.y, q.y) > b.y + 1 && Math.min(p.y, q.y) < b.y + b.h - 1;
    });
}

describe('the level of a zone', () => {
    it('is the one most of its assets work at, the lower when they tie', () => {
        expect(zoneLevel('Cell', roles('plc', 'plc', 'hmi', 'switch'))).toBe('1');
        expect(zoneLevel('Control', roles('hmi', 'engineering_workstation'))).toBe('2');
        expect(zoneLevel('Cell', roles('plc', 'hmi'))).toBe('1');
        expect(zoneLevel('Servers', roles('historian', 'scada_server', 'hmi'))).toBe('3');
    });
    it('knows a DMZ by its name or by its firewall, and says when nothing tells', () => {
        expect(zoneLevel('Industrial DMZ', roles('scada_server'))).toBe('3.5');
        expect(zoneLevel('Border', roles('firewall', 'switch'))).toBe('3.5');
        expect(zoneLevel('New', [])).toBe('none');
        expect(zoneLevel('New', roles('unknown', 'switch'))).toBe('none');
    });
});

describe('the rows by level', () => {
    const zones = [{ id: 1, assets: 2, level: '3.5' as const }, { id: 2, assets: 2, level: '2' as const }, { id: 3, assets: 4, level: '1' as const }, { id: 4, assets: 1, level: '1' as const }];
    const levels = { 1: '3.5', 2: '2', 3: '1', 4: '1' } as const;
    it('puts the higher level above and keeps each level in its strip', () => {
        const b = levelLayout(zones);
        expect(b[1].y + b[1].h).toBeLessThan(b[2].y);
        expect(b[2].y + b[2].h).toBeLessThan(b[3].y);
        expect(b[3].y).toBe(b[4].y);
        expect(b[3].x + b[3].w).toBeLessThan(b[4].x);
        expect(levelBands(b, levels).map((x) => x.level)).toEqual(['3.5', '2', '1']);
    });
    it('shows no strips when the boxes were arranged in another way', () => {
        const b = levelLayout(zones);
        expect(levelBands({ ...b, 2: { ...b[2], y: b[3].y } }, levels)).toEqual([]);
    });
    it('goes to a new row when a level is wide', () => {
        const many = Array.from({ length: 9 }, (_, i) => ({ id: i + 1, assets: 3, level: '1' as const }));
        const b = Object.values(levelLayout(many, 900));
        expect(new Set(b.map((x) => x.y)).size).toBeGreaterThan(1);
    });
});

describe('the lines', () => {
    const boxes: Record<number, Layout> = {
        1: { x: 100, y: 0, w: 220, h: 100 }, 2: { x: 100, y: 200, w: 220, h: 100 }, 3: { x: 100, y: 400, w: 220, h: 100 },
        4: { x: 420, y: 400, w: 220, h: 100 }, 5: { x: 740, y: 400, w: 220, h: 100 },
    };
    it('joins two boxes one above the other with a straight line', () => {
        const [r] = routes(boxes, [{ key: 'a', a: 1, b: 2, label: 'https' }]);
        expect(r.points).toEqual([{ x: 210, y: 100 }, { x: 210, y: 200 }]);
    });
    it('goes around the boxes in between, down and across', () => {
        const [down, across] = routes(boxes, [{ key: 'a', a: 1, b: 3, label: 'modbus' }, { key: 'b', a: 3, b: 5, label: 'http' }]);
        for (const b of Object.values(boxes)) {
            expect(through(down.points, b)).toBe(false);
            expect(through(across.points, b)).toBe(false);
        }
        expect(down.points.length).toBeGreaterThan(2);
        expect(across.points[0].y).toBe(500);
    });
    it('does not draw two lines on top of each other', () => {
        const two = routes(boxes, [{ key: 'a', a: 1, b: 2, label: '' }, { key: 'b', a: 1, b: 2, label: '' }]);
        expect(two[0].points[0].x).not.toBe(two[1].points[0].x);
    });
    it('leaves out a link to a zone that is not drawn, and joins boxes that overlap', () => {
        expect(routes(boxes, [{ key: 'a', a: 1, b: 99, label: '' }])).toEqual([]);
        const over = { 1: { x: 0, y: 0, w: 100, h: 100 }, 2: { x: 50, y: 50, w: 100, h: 100 } };
        expect(routes(over, [{ key: 'a', a: 1, b: 2, label: '' }])[0].points).toHaveLength(2);
    });
    it('writes the short label, or none, where the whole one would cover a box', () => {
        const near = { 1: { x: 0, y: 0, w: 200, h: 200 }, 2: { x: 234, y: 0, w: 200, h: 200 } };
        const [flow] = routes(near, [{ key: 'a', a: 1, b: 2, label: 's7comm, modbus (2)', short: '2' }]);
        expect(flow.text).toBe('2');
        expect(routes(near, [{ key: 'a', a: 1, b: 2, label: 'any service' }])[0].text).toBe('');
        expect(routes(boxes, [{ key: 'a', a: 1, b: 2, label: 'https' }])[0].text).toBe('https');
    });
    it('writes a path with rounded corners', () => {
        expect(pathOf([{ x: 0, y: 0 }, { x: 0, y: 10 }])).toBe('M0,0 L0,10');
        expect(pathOf([{ x: 0, y: 0 }, { x: 0, y: 20 }, { x: 20, y: 20 }], 5)).toBe('M0,0 L0,15 Q0,20 5,20 L20,20');
    });
    it('cuts a text to its room', () => {
        expect(fitText('PLC', 100)).toBe('PLC');
        expect(fitText('Engineering workstation', 60)).toMatch(/…$/);
    });
});
