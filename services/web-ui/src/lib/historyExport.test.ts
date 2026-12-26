import { AxiosError, AxiosHeaders, type AxiosResponse } from 'axios';
import { beforeEach, describe, expect, it } from 'vitest';
import {
    buildExport, defaultChoice, estimateRows, exportProblem, hasCharts, loadChoice, niceInterval, periodBounds, saveChoice, usefulIntervals, waysToFit,
    type ExportChoice,
} from './historyExport';

const H = 3600e3, D = 24 * H;
const at = (s: string) => Date.parse(s);
const now = at('2026-12-24T05:00:00Z');
const period = { start: now - D, end: now };
const it8h = defaultChoice('it', 8 * H);

function refused(status: number, data: unknown) {
    const config = { headers: new AxiosHeaders() };
    return new AxiosError('refused', 'ERR', config, null, { status, data, statusText: '', headers: {}, config } as AxiosResponse);
}

beforeEach(() => localStorage.clear());

describe('what is asked for a file', () => {
    it('are the readings, unless values are chosen', () => {
        const q = buildExport(it8h, [1, 2], period, 'Europe/Rome', 'it');
        expect(q).toEqual({ tag_ids: [1, 2], ...period, tz: 'Europe/Rome', format: 'xlsx', lang: 'it', labels: true, layout: 'long' });
        const v = buildExport({ ...it8h, content: 'values', interval: '15m', functions: ['max', 'average'] }, [1], period, 'UTC', 'en');
        expect(v).toMatchObject({ interval: '15m', functions: ['average', 'max'], layout: 'wide', lang: 'en' });
    });
    it('is a CSV as Excel reads it in Italy, or as any program does', () => {
        const csv: ExportChoice = { ...it8h, format: 'csv' };
        expect(buildExport(csv, [1], period, 'UTC', 'it')).toMatchObject({ lang: 'it' });
        expect(buildExport(csv, [1], period, 'UTC', 'it')).not.toHaveProperty('separator');
        expect(buildExport(csv, [1], period, 'UTC', 'en')).toMatchObject({ lang: 'it' });
        expect(buildExport({ ...csv, csv: 'international' }, [1], period, 'UTC', 'en')).toMatchObject({ lang: 'en', separator: 'comma', decimal: 'point', times: 'iso' });
        expect(defaultChoice('en', D).csv).toBe('international');
    });
    it('is remembered, but for the interval, which belongs to a period', () => {
        saveChoice({ ...it8h, format: 'csv', content: 'values', functions: ['last'], interval: '1s', labels: false });
        const c = loadChoice('it', 90 * D);
        expect(c).toMatchObject({ format: 'csv', content: 'values', functions: ['last'], labels: false });
        expect(c.interval).toBe(niceInterval(90 * D, 2000));
    });
    it('does not trust what it finds in the browser', () => {
        localStorage.setItem('openedge.history.export', '{"format":"pdf","functions":["drop"],"layout":3,"csv":null}');
        expect(loadChoice('it', 8 * H)).toEqual(it8h);
        localStorage.setItem('openedge.history.export', 'x');
        expect(loadChoice('it', 8 * H)).toEqual(it8h);
    });
});

describe('the intervals offered', () => {
    it('fit the period', () => {
        expect(usefulIntervals(H, 100_000)).toEqual(['1s', '10s', '1m', '5m', '15m', '30m']);
        expect(usefulIntervals(365 * D, 100_000)).toEqual(['15m', '30m', '1h', '8h', '1d', '1w', '1mo']);
        expect(usefulIntervals(500, 100_000)).toEqual(['1s']);
        expect(usefulIntervals(12 * H, 100, '1d')).toEqual(['15m', '30m', '1h', '8h', '1d']);
        expect(niceInterval(D, 2000)).toBe('1m');
    });
});

describe('the period of a file', () => {
    it('is known however it is said', () => {
        expect(periodBounds({ start: 'now-8h', end: 'now' }, now, 'Europe/Rome')).toEqual({ from: now - 8 * H, to: now });
        expect(periodBounds({ start: 'yesterday', end: 'today' }, now, 'Europe/Rome')).toEqual({ from: at('2026-12-22T23:00:00Z'), to: at('2026-12-23T23:00:00Z') });
        expect(periodBounds({ start: '2026-12-01T00:00:00Z', end: now }, now, 'UTC')).toEqual({ from: at('2026-12-01T00:00:00Z'), to: now });
        expect(periodBounds({ start: 'last tuesday', end: 'now' }, now, 'UTC')).toBeUndefined();
        expect(periodBounds({ start: 'now', end: 'now-1h' }, now, 'UTC')).toBeUndefined();
    });
});

describe('how many rows', () => {
    it('are the readings, or the intervals', () => {
        expect(estimateRows(it8h, 2, 8 * H, [100, 20])).toBe(120);
        expect(estimateRows(it8h, 2, 8 * H)).toBeUndefined();
        const v: ExportChoice = { ...it8h, content: 'values', interval: '1h' };
        expect(estimateRows(v, 3, D)).toBe(24);
        expect(estimateRows({ ...v, layout: { ...v.layout, values: 'long' } }, 3, D)).toBe(72);
    });
    it('say whether the workbook has charts', () => {
        const v: ExportChoice = { ...it8h, format: 'xlsx', content: 'values', interval: '1h', layout: { ...it8h.layout, values: 'wide' } };
        expect(hasCharts(v, 24)).toBe(true);
        expect(hasCharts(v, 20_001)).toBe(false);
        expect(hasCharts({ ...v, content: 'readings' }, 24)).toBe(false);
        expect(hasCharts({ ...v, layout: { ...v.layout, values: 'long' } }, 24)).toBe(false);
    });
});

describe('a refused file', () => {
    it('says why', () => {
        expect(exportProblem(refused(422, { code: 'file_too_big', rows: 7_200_000, max: 5_000_000 }))).toEqual({ kind: 'too_big', rows: 7_200_000, max: 5_000_000 });
        expect(exportProblem(refused(503, { code: 'busy' }))).toEqual({ kind: 'busy' });
        expect(exportProblem(refused(403, { code: 'tags_not_found', tag_ids: [7] }))).toEqual({ kind: 'tags_not_found', ids: [7] });
        expect(exportProblem(refused(403, { error: 'Insufficient permissions' }))).toEqual({ kind: 'forbidden' });
        expect(exportProblem(refused(400, { code: 'too_many_intervals' }))).toEqual({ kind: 'too_many_intervals' });
        expect(exportProblem(refused(422, { code: 'not_kept', since: 5, interval: '1h' }))).toEqual({ kind: 'not_kept', since: 5, interval: '1h' });
        expect(exportProblem(new Error('network')).kind).toBe('other');
    });
    it('comes with what would fit', () => {
        const bounds = { from: now - 100 * D, to: now };
        const w = waysToFit(it8h, { rows: 4_000_000, max: 1_000_000 }, bounds, 2);
        expect(w).toEqual({ interval: '5m', period: { from: now - 22 * D, to: now }, csv: true });
        expect(waysToFit({ ...it8h, format: 'csv' }, { rows: 8_000_000, max: 5_000_000 }, bounds, 2).csv).toBe(false);
        // Not one more try that fails: with the csv too there would be too many.
        expect(waysToFit(it8h, { rows: 9_000_000, max: 1_000_000 }, bounds, 2).csv).toBe(false);
    });
});
