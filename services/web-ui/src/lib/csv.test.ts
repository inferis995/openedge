import { describe, expect, it } from 'vitest';
import { csvCell, toCsv } from './csv';

describe('csv', () => {
    it('keeps a formula from running', () => {
        expect(csvCell('=1+1')).toBe(`"'=1+1"`);
        expect(csvCell("@SUM(A1)")).toBe(`"'@SUM(A1)"`);
        expect(csvCell('-cmd!A0')).toBe(`"'-cmd!A0"`);
    });
    it('keeps it from running where another separator would cut the cell', () => {
        expect(csvCell('x;=1+1;y')).toBe(`"x;'=1+1;y"`);
        expect(csvCell('x;"=1+1;y')).toBe(`"x;'""=1+1;y"`);
        expect(csvCell('nota\n@A1')).toBe(`"nota\n'@A1"`);
        expect(csvCell('1;-2,5')).toBe('"1;-2,5"');
        expect(csvCell('Linea; -5 °C')).toBe('"Linea; -5 °C"');
    });
    it('leaves numbers, dates and text alone', () => {
        expect(csvCell(-12.5)).toBe('"-12.5"');
        expect(csvCell('+3,5')).toBe('"+3,5"');
        expect(csvCell('Pompa 1')).toBe('"Pompa 1"');
        expect(csvCell(null)).toBe('""');
    });
    it('escapes quotes and separators', () => {
        expect(toCsv([['a"b', 'c,d'], [1, undefined]])).toBe('"a""b","c,d"\n"1",""');
    });
});
