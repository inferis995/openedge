import { describe, expect, it } from 'vitest';
import type { SynopticWidget } from '@/api/synoptics';
import { ALIGN, DISTRIBUTE } from './arrange';

const w = (id: string, x: number, y: number, width: number, h: number): SynopticWidget => ({ id, type: 'pump', x, y, w: width, h });
const at = (ws: SynopticWidget[]) => Object.fromEntries(ws.map((i) => [i.id, [i.x, i.y]]));
const three = [w('a', 100, 10, 20, 20), w('b', 0, 40, 40, 10), w('c', 60, 100, 10, 60)];

describe('arrange', () => {
    it('aligns on each edge and on the centre', () => {
        expect(at(ALIGN.left(three))).toEqual({ a: [0, 10], b: [0, 40], c: [0, 100] });
        expect(at(ALIGN.right(three))).toEqual({ a: [100, 10], b: [80, 40], c: [110, 100] });
        expect(at(ALIGN.center_h(three))).toEqual({ a: [50, 10], b: [40, 40], c: [55, 100] });
        expect(at(ALIGN.top(three))).toEqual({ a: [100, 10], b: [0, 10], c: [60, 10] });
        expect(at(ALIGN.bottom(three))).toEqual({ a: [100, 140], b: [0, 150], c: [60, 100] });
        expect(at(ALIGN.center_v(three))).toEqual({ a: [100, 75], b: [0, 80], c: [60, 55] });
    });

    it('leaves the same gap between them and does not move the outer two', () => {
        // 0-40, 60-70, 100-120: 120 wide with 70 of widgets, so two gaps of 25.
        expect(at(DISTRIBUTE.h(three))).toEqual({ b: [0, 40], c: [65, 100], a: [100, 10] });
        // 10-30, 40-50, 100-160: 150 tall with 90 of widgets, two gaps of 30.
        expect(at(DISTRIBUTE.v(three))).toEqual({ a: [100, 10], b: [0, 60], c: [60, 100] });
    });
});
