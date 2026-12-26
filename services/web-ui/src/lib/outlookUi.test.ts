import { describe, expect, it } from 'vitest';
import type { TFunction } from 'i18next';
import type { Outlook } from '@/api/outlook';
import { amount, asked, bucketOf, dayText, emptyDraft, inWords, mistake, money, rangeText, readNumber, tell, trustText } from './outlookUi';

// The key and its values: what a sentence says, not how it is worded.
const t = ((key: string, vars?: Record<string, unknown>) => (vars ? `${key.replace('outlook.', '')}(${Object.values(vars).join('|')})` : key.replace('outlook.', ''))) as unknown as TFunction;
const now = new Date(2026, 10, 18, 10, 0).getTime();
const after = (days: number) => new Date(now + days * 86400e3).toISOString();
const base: Outlook = { state: 'expected', history_days: 60 };

describe('dates of a prediction', () => {
    it('are as precise as they can be', () => {
        expect(inWords(after(0.2), 'it', now)).toBe('tra 5 ore');
        expect(inWords(after(1), 'it', now)).toBe('domani');
        expect(inWords(after(5), 'it', now)).toBe('tra 5 giorni');
        expect(inWords(after(20), 'it', now)).toBe('tra 3 settimane');
        expect(inWords(after(120), 'en', now)).toBe('in 4 months');
    });
    it('count midnights, not days of 24 hours', () => {
        expect(inWords(new Date(2026, 10, 20, 1, 0).toISOString(), 'en', now)).toBe('in 2 days');
        expect(bucketOf(new Date(2026, 10, 18, 23, 0).toISOString(), now)).toBe('today');
        expect(bucketOf(new Date(2026, 10, 19, 1, 0).toISOString(), now)).toBe('week');
    });
    it('say the hour when near and the year when it is another', () => {
        expect(dayText(after(1), 'it', now)).toContain('10:00');
        expect(dayText(after(10), 'it', now)).toBe('28 nov');
        expect(dayText(after(60), 'it', now)).toBe('17 gen 2027');
    });
    it('have a range, open when the late end is unknown', () => {
        expect(rangeText({ p10: after(8), p90: after(12) }, t, 'it', now)).toBe('26–30 nov');
        expect(rangeText({ p10: after(8) }, t, 'it', now)).toBe('not_before(26 nov)');
        expect(rangeText({ p10: after(8), p90: after(8.1) }, t, 'it', now)).toBe('');
        expect(rangeText({ p10: after(40), p90: after(50) }, t, 'it', now)).toContain('2027');
    });
    it('are grouped by how soon', () => {
        expect([after(-1), after(7), after(30), after(31), undefined].map(d => bucketOf(d, now))).toEqual(['now', 'week', 'month', 'later', 'later']);
    });
});

describe('an answer in words', () => {
    it('says when', () => {
        const told = tell('reach', { ...base, p10: after(8), p50: after(10), p90: after(12), current: 20, per_day: -1.234 }, '%', t, 'it', now);
        expect(told.headline).toBe('tra 10 giorni');
        expect(told.details[1]).toBe('pace(20 %|−1,23 %)');
    });
    it('says why there is no date', () => {
        expect(tell('reach', { ...base, state: 'not_expected', reason: 'stable', low: 4, high: 6 }, '°C', t, 'it', now).details).toEqual(['why_stable(4 °C|6 °C)']);
        expect(tell('reach', { ...base, state: 'learning', reason: 'short_history', needed_days: 14, history_days: 5.7 }, '', t, 'it', now).details).toEqual(['why_short_history(14|5)']);
        expect(tell('total', { ...base, state: 'learning', reason: 'no_data' }, '', t, 'it', now).tone).toBe('quiet');
    });
    it('says how much, against the limit and the period before', () => {
        const told = tell('total', { ...base, q10: 2896, q50: 3004, q90: 3101, target: 2500, p50: after(8), current: 1700, previous: 3100 }, 'kWh', t, 'en', now);
        expect(told).toEqual({ headline: '≈ 3,000 kWh', tone: 'attention',
            details: ['between_amounts(2,900 kWh|3,100 kWh)', 'over_on(2,500 kWh|Nov 26)', 'so_far(1,700 kWh)', 'previous(3,100 kWh) (−3%)'] });
        expect(tell('total', { ...base, state: 'not_expected', q50: 3000, target: 9000 }, '', t, 'en', now).tone).toBe('plain');
    });
    it('says what a period that is over came to', () => {
        const over: Outlook = { ...base, state: 'not_expected', q10: 3000, q50: 3000, q90: 3000, current: 3000, target: 3200, at: after(-18), period_end: after(-18) };
        expect(tell('total', over, 'kWh', t, 'en', now)).toEqual({ headline: '3,000 kWh', tone: 'plain', details: ['ended', 'ended_within(3,200 kWh)'] });
    });
    it('does not call zero, or under a limit, what nobody measured', () => {
        const end = { period_end: '2025-09-30T22:00:00Z', at: '2025-09-30T22:00:00Z', target: 3200 };
        expect(tell('total', { ...base, state: 'learning', reason: 'no_data', ...end }, 'kWh', t, 'en', now)).toEqual({ headline: 'no_answer', tone: 'quiet', details: ['why_not_measured'] });
        const part: Outlook = { ...base, state: 'estimated', partial: true, current: 1500, q10: 1500, q50: 1500, q90: 1500, ...end };
        expect(tell('total', part, 'kWh', t, 'en', now)).toEqual({ headline: 'at_least(1,500 kWh)', tone: 'plain', details: ['ended_partial', 'ended_unknown(3,200 kWh)'] });
    });
    it('says that the readings stopped, and when if it knows', () => {
        expect(tell('reach', { ...base, state: 'learning', reason: 'stale', at: after(-10) }, '', t, 'it', now)).toEqual({ headline: 'no_answer', details: ['why_stale(8 nov)'], tone: 'quiet' });
        expect(tell('reach', { ...base, state: 'learning', reason: 'stale' }, '', t, 'it', now).details[0]).toContain('why_stale_unknown');
        expect(tell('total', { ...base, state: 'learning', reason: 'changed' }, '', t, 'it', now).details).toEqual(['why_changed']);
    });
    it('writes money whatever the tariff calls it', () => {
        expect(money(1234.4, 'EUR', 'en')).toBe('€1,234');
        expect(money(1234.4, '€', 'en')).toBe('1,234 €');
        expect(money(1234.4, 'Euro', 'it')).toBe('1234 Euro');
    });
    it('says how far it can be trusted', () => {
        expect(trustText({ ...base, typical_error: 0.123, tests: 20 }, t, 'it')).toBe('error(12|20) · history(60)');
        expect(trustText({ ...base, typical_error: 0.004, tests: 20 }, t, 'it')).toBe('error(<1|20) · history(60)');
    });
    it('uses the digits a number deserves', () => {
        expect([1234.5, 12.345, 1.234, 0.01234, 0].map(v => amount(v, '', 'en'))).toEqual(['1,235', '12.3', '1.23', '0.012', '0']);
    });
});

describe('the guided question', () => {
    const ask = (over: Parameters<typeof emptyDraft>[0]) => asked(emptyDraft(over), 'it', now);
    it('waits for what is missing', () => {
        expect(ask({ kind: 'reach', target: '10' })).toBeUndefined();
        expect(ask({ kind: 'reach', tagId: 1 })).toBeUndefined();
        expect(ask({ kind: 'reach', tagId: 1, target: 'x' })).toBeUndefined();
        expect(ask({ kind: 'total', tagId: 1, period: 'custom', from: '2026-11-10', to: '2026-11-01' })).toBeUndefined();
        expect(ask({ kind: 'total', tagId: 1, target: '0' })).toBeUndefined();
    });
    it('says what is wrong', () => {
        const wrong = (over: Parameters<typeof emptyDraft>[0]) => mistake(emptyDraft(over), 'it', now);
        expect(wrong({ kind: 'reach', target: 'x' })).toBe('not_a_number');
        expect(wrong({ kind: 'reach', target: '-5' })).toBeUndefined();
        expect(wrong({ kind: 'total', target: '-5' })).toBe('limit_positive');
        expect(wrong({ kind: 'total', period: 'custom', from: '2026-11-10', to: '2026-11-01' })).toBe('dates_backwards');
        expect(wrong({ kind: 'total', period: 'custom', from: '2027-01-01', to: '2027-03-31' })).toBeUndefined();
        expect(wrong({ kind: 'total', period: 'custom', from: '2028-01-01', to: '2028-03-31' })).toBe('dates_too_far');
    });
    it('tells thousands from decimals by the language', () => {
        const read = (lang: string, ...v: string[]) => v.map(x => readNumber(x, lang));
        expect(read('it', '10.000', '1.234.567', '1.234,5', '12,5', '12.5', '0.500', '10 000')).toEqual([10000, 1234567, 1234.5, 12.5, 12.5, 0.5, 10000]);
        expect(read('en', '10,000', '1,234,567', '1,234.5', '12.5', '12,5', '0,500', '1000.250')).toEqual([10000, 1234567, 1234.5, 12.5, 12.5, 0.5, 1000.25]);
        expect(read('it', '-3', '+3', ',5', '5,', '1.23.456', '1e5', '-', '')).toEqual([-3, 3, 0.5, 5, null, null, null, null]);
    });
    it('reads numbers as people write them', () => {
        expect(ask({ kind: 'reach', tagId: 1, target: '12,5' })).toMatchObject({ kind: 'reach', tag_id: 1, target: 12.5 });
        expect(ask({ kind: 'total', about: 'meter', meterId: 2, metric: 'cost' })).toEqual({ kind: 'total', meter_id: 2, metric: 'cost', target: undefined, period: 'month' });
    });
});
