import { describe, expect, it } from 'vitest';
import { contrast, hexToHsl, readableOn, type HSL } from './color';

const WHITE: HSL = [0, 0, 100];
const PANEL_NIGHT: HSL = [203, 12, 15];

describe('colour of the organization', () => {
    it('reads hex, long and short, and refuses the rest', () => {
        expect(hexToHsl('#ff0000')).toEqual([0, 100, 50]);
        expect(hexToHsl('#fff')).toEqual([0, 0, 100]);
        expect(hexToHsl('red')).toBeNull();
    });

    it('measures contrast as WCAG does', () => {
        expect(contrast([0, 0, 0], WHITE)).toBeCloseTo(21, 1);
        expect(contrast(WHITE, WHITE)).toBe(1);
    });

    it.each(['#ffe600', '#c8f000', '#ffffff', '#ff69b4', '#0a0a0a', '#1d4ed8', '#808080'])('%s can be read as text by day and by night', (hex) => {
        const c = hexToHsl(hex)!;
        expect(contrast(readableOn(c, WHITE), WHITE)).toBeGreaterThanOrEqual(4.5);
        expect(contrast(readableOn(c, PANEL_NIGHT), PANEL_NIGHT)).toBeGreaterThanOrEqual(4.5);
    });

    it('leaves alone a colour that already reads', () => {
        const blue = hexToHsl('#0b4f82')!;
        expect(readableOn(blue, WHITE)).toEqual(blue);
    });
});
