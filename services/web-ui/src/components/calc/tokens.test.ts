import { describe, expect, it } from 'vitest';
import { tokenize, tokenTagId } from './tokens';

const kinds = (e: string) => tokenize(e).filter((t) => t.text.trim()).map((t) => `${t.kind}:${t.text}`);

describe('tokenize', () => {
    it('tells tags, functions, windows and numbers apart', () => {
        expect(kinds('integral(t19, "15m") > 0.5')).toEqual([
            'function:integral', 'operator:(', 'tag:t19', 'operator:,', 'string:"15m"', 'operator:)', 'operator:>', 'number:0.5',
        ]);
    });
    it('reads tag("...") as one tag and a let as no tag', () => {
        expect(kinds('let k = tag("Potenza linea 1") / 1000; k * 2')).toEqual([
            'operator:let', 'text:k', 'operator:=', 'tag:tag("Potenza linea 1")', 'operator:/', 'number:1000', 'operator:;', 'text:k', 'operator:*', 'number:2',
        ]);
    });
    it('gives back the text it was given, finished or not', () => {
        for (const e of ['', 'good(t3) && t3 > 0 ? t16 / t3 : 0', 'tag("aperta', 'è_nuovo + 1\n  @', '1 2 t', '"a\\']) {
            expect(tokenize(e).map((t) => t.text).join('')).toBe(e);
        }
    });
    it('finds the id a token names', () => {
        expect(tokenTagId('t14')).toBe(14);
        expect(tokenTagId('tag(42)')).toBe(42);
        expect(tokenTagId('temperatura')).toBeNull();
        expect(tokenTagId('tag("t14")')).toBeNull();
    });
});
