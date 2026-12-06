import { describe, expect, it } from 'vitest';
import { cronPresets, dispositionName, newSection, parseEmails } from './reports';

describe('scheduled reports helpers', () => {
    it('splits the addresses however they were typed', () => {
        expect(parseEmails(' a@x.it, b@y.it;c@z.it\nd@w.it ,, ')).toEqual(['a@x.it', 'b@y.it', 'c@z.it', 'd@w.it']);
        expect(parseEmails('')).toEqual([]);
    });

    it('takes the file name the server gave', () => {
        expect(dispositionName('attachment; filename="report-giornaliero_2026-12-05.pdf"', 'x.pdf')).toBe('report-giornaliero_2026-12-05.pdf');
        expect(dispositionName(undefined, 'report.xlsx')).toBe('report.xlsx');
    });

    it('starts every section with what the server would default', () => {
        expect(newSection('table').aggregates).toEqual(['avg', 'min', 'max']);
        expect(newSection('chart')).toMatchObject({ chart: 'line', aggregate: 'avg', interval: 'auto', tags: [] });
        expect(newSection('alarms')).toMatchObject({ top: 10, list: true, limit: 50 });
        expect(newSection('kpi').tiles).toEqual([]);
        expect(newSection('text').text).toBe('');
    });

    it('offers only five-field cron presets', () => {
        for (const p of cronPresets) expect(p.cron.split(' ')).toHaveLength(5);
    });
});
