import { describe, expect, it } from 'vitest';
import { errorMessage, parseIds, prVerdict } from './waterForm';
import { formatBytes, formatLag } from '@/api/utility';

describe('utility form helpers', () => {
    it('reads tag ids once each', () => {
        expect(parseIds('12, 13 14;12')).toEqual([12, 13, 14]);
        expect(parseIds('a, -1, 0, 2.5')).toEqual([]);
    });
    it('rates a performance ratio', () => {
        expect(prVerdict(0.82, 'it')).toEqual({ pct: '82,0', tone: 'good' });
        expect(prVerdict(0.82, 'en').pct).toBe('82.0');
        expect(prVerdict(0.75).tone).toBe('fair');
        expect(prVerdict(0.5).tone).toBe('poor');
        expect(prVerdict(0).tone).toBe('none');
    });
    it('prefers the API error', () => {
        expect(errorMessage({ response: { data: { error: 'district not found' } } })).toBe('district not found');
        expect(errorMessage(new Error('boom'))).toBe('boom');
    });
    it('formats delays and backlogs', () => {
        expect(formatLag(null)).toBe('—');
        expect(formatLag(850)).toBe('850 ms');
        expect(formatLag(30_000)).toBe('30.0 s');
        expect(formatBytes(2048)).toBe('2.0 KiB');
    });
});
