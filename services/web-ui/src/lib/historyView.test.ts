import { beforeEach, describe, expect, it } from 'vitest';
import { decodeHistory, encodeHistory, MAX_SHOWN, rememberedHistory, rememberHistory, trendAddress, type HistoryView } from './historyView';

const read = (s: string, last: HistoryView | null = null) => decodeHistory(new URLSearchParams(s), last, Date.parse('2026-12-24T12:00:00Z'));
const day = { from: Date.parse('2026-12-23T00:00:00Z'), to: Date.parse('2026-12-24T00:00:00Z') };

describe('the address of the history page', () => {
    beforeEach(() => localStorage.clear());

    it('says the tags, the period and the tab, and reads them back', () => {
        const a: HistoryView = { tab: 'readings', tags: [3, 7], period: { preset: 'today' } };
        expect(encodeHistory(a)).toBe('tags=3,7&range=today');
        expect(read(encodeHistory(a))).toEqual(a);
        const b: HistoryView = { tab: 'connections', tags: [], period: day };
        expect(encodeHistory(b)).toBe('tab=connections&from=2026-12-23T00:00:00.000Z&to=2026-12-24T00:00:00.000Z');
        expect(read(encodeHistory(b))).toEqual(b);
    });

    it('is a day of nothing when it says nothing, or something it cannot be', () => {
        expect(read('')).toEqual({ tab: 'readings', tags: [], period: { preset: '24h' } });
        expect(read('tags=x,-1,4,4&range=ever&tab=no')).toEqual({ tab: 'readings', tags: [4], period: { preset: '24h' } });
        expect(read('from=2026-12-24&to=2026-12-23').period).toEqual({ preset: '24h' });
    });

    it('goes until now without an end', () => {
        expect(read('from=2026-12-24T00:00:00Z').period).toEqual({ from: Date.parse('2026-12-24T00:00:00Z'), to: Date.parse('2026-12-24T12:00:00Z') });
    });

    it('asks for no more tags than the server describes', () => {
        expect(read(`tags=${Array.from({ length: 80 }, (_, i) => i + 1).join(',')}`).tags).toHaveLength(MAX_SHOWN);
    });

    it('remembers the last choice of each organization', () => {
        rememberHistory(2, { tab: 'users', tags: [5], period: { preset: '7d' } });
        const last = rememberedHistory(2);
        expect(last).toEqual({ tab: 'readings', tags: [5], period: { preset: '7d' } });
        expect(rememberedHistory(3)).toBeNull();
        expect(read('tab=connections', last)).toEqual({ tab: 'connections', tags: [5], period: { preset: '7d' } });
        // An address with a choice of its own is a link: nothing is added to it.
        expect(read('range=today', last).tags).toEqual([]);
    });

    it('takes the same tags and period to the trend', () => {
        expect(trendAddress([3, 7], { preset: '8h' })).toBe('/trend?pens=3,7&range=8h');
        expect(trendAddress([3], day, 'stats')).toBe('/trend?pens=3&from=2026-12-23T00:00:00.000Z&to=2026-12-24T00:00:00.000Z&tab=stats');
    });
});
