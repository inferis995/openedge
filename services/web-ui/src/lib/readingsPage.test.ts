import { describe, expect, it, vi } from 'vitest';
import type { HistoryAnswer, HistorySeries, Quality } from '@/api/history';
import { describeRows, needsMs, newestPage, oldestPage } from './readingsPage';

type R = [number, number | null, Quality?];

/** A server with some readings, which answers as the real one: oldest first, [start, end), `limit` for each tag. */
const server = (...tags: R[][]) => vi.fn(async (start: number, end: number, limit: number): Promise<HistoryAnswer> => ({
    start, end, now: 1e9, tz: 'UTC',
    series: tags.map((all, i) => {
        const inside = all.filter(([t]) => t >= start && t < end), given = inside.slice(0, limit);
        const before = all.filter(([t]) => t < start).pop();
        return {
            id: i, name: `t${i}`, code: '', path: '', data_type: 'REAL', unit: '', decimals: 1, historize: true, line: 'step', mode: 'raw', source: 'raw',
            times: given.map((r) => r[0]), columns: { value: given.map((r) => r[1]) }, quality: given.map((r) => r[2] ?? 0),
            ...(before && { before: { time: before[0], value: before[1], quality: before[2] ?? 0 } }),
            ...(inside.length > limit && { truncated: true, next: inside[limit][0] }),
        } satisfies HistorySeries;
    }),
}));

const every = (step: number, n: number, from = 0): R[] => Array.from({ length: n }, (_, i) => [from + i * step, i]);
const times = (p: { rows: { time: number }[] }) => p.rows.map((r) => r.time);

/** All the pages, one after the other. */
async function all(first: (cursor?: number) => ReturnType<typeof oldestPage>) {
    const out: number[] = [];
    let p = await first();
    for (let i = 0; i < 200; i++) {
        out.push(...times(p));
        if (p.next === undefined) return out;
        p = await first(p.next);
    }
    throw new Error('it never ends');
}

describe('pages of readings', () => {
    it('from the oldest give every reading once', async () => {
        const ask = server(every(1000, 95), every(700, 40, 350));
        const got = await all((c) => oldestPage(ask, c ?? 0, 100_000, 20));
        expect(got).toEqual([...new Set(got)].sort((a, b) => a - b));
        expect(got).toHaveLength(new Set([...every(1000, 95), ...every(700, 40, 350)].map((r) => r[0])).size);
    });
    it('from the newest too, whether readings are dense or rare', async () => {
        for (const [step, n] of [[10, 3000], [1000, 95], [28_800_000, 60]]) {
            const to = step * n, ask = server(every(step, n));
            const got = await all((c) => newestPage(ask, 0, c ?? to, 50));
            expect(got).toEqual(every(step, n).map((r) => r[0]).reverse());
        }
    });
    it('find a dense stretch before a long silence without many questions', async () => {
        const day = 86400e3, ask = server([...every(100, 100_000), [300 * day, 1]]);
        const p = await newestPage(ask, 0, 365 * day, 50);
        expect(p.rows[0].time).toBe(300 * day);
        expect(p.rows).toHaveLength(50);
        expect(ask.mock.calls.length).toBeLessThan(8);
    });
    it('of a period whose readings are gone end where they are', async () => {
        // Only the last reading of each of the older days is still known, from its figures.
        const day = 86400e3, kept = every(day / 4, 8, 400 * day), ask = server(kept);
        ask.mockImplementation(async (start, end, limit) => {
            const a = await server(kept)(start, end, limit);
            const last = Math.min(400, Math.ceil(start / day)) * day - 60e3;
            if (!a.series[0].before && last > 0) a.series[0].before = { time: last, value: 1, quality: 0 };
            return a;
        });
        const p = await newestPage(ask, 0, 402 * day, 50);
        expect(times(p)).toEqual(kept.map((r) => r[0]).reverse());
        expect(p.next).toBeUndefined();
        expect(ask.mock.calls.length).toBeLessThan(5);
    });
    it('of an empty period are one, and say what the value was', async () => {
        const p = await newestPage(server([[5, 42]]), 10, 1000, 50);
        expect(p.rows).toEqual([]);
        expect(p.next).toBeUndefined();
        expect(p.before[0]).toEqual({ time: 5, value: 42, quality: 0 });
    });
    it('keep the texts of every answer they are made of', async () => {
        const at = [[0, 'A'], [4e6, 'B'], [8e6, 'A'], [12e6, 'C']] as const;
        const ask = vi.fn(async (start: number, end: number): Promise<HistoryAnswer> => {
            const inside = at.filter(([t]) => t >= start && t < end), before = at.filter(([t]) => t < start).pop();
            const texts = [...new Set([...inside, ...(before ? [before] : [])].map((r) => r[1]))];
            return {
                start, end, now: 0, tz: 'UTC',
                series: [{
                    id: 1, name: 't', code: '', path: '', data_type: 'STRING', unit: '', decimals: 0, historize: true, line: 'step', mode: 'raw', source: 'raw',
                    times: inside.map((r) => r[0]), columns: { value: inside.map((r) => texts.indexOf(r[1])) }, texts,
                    ...(before && { before: { time: before[0], value: texts.indexOf(before[1]), quality: 0 as const } }),
                }],
            };
        });
        const p = await newestPage(ask, 0, 13e6, 3, 2e6);
        expect(ask.mock.calls.length).toBeGreaterThan(1);
        expect(p.rows.map((r) => p.tags[0].texts?.[r.cells[0]?.value ?? -1])).toEqual(['C', 'A', 'B']);
        expect(p.tags[0].texts?.[p.before[0]?.value ?? -1]).toBe('A');
    });
    it('put the tags side by side', async () => {
        const p = await oldestPage(server([[1, 10], [3, 30]], [[1, 11], [2, 22, 1]]), 0, 10, 50);
        expect(p.rows.map((r) => r.cells.map((c) => c?.value))).toEqual([[10, 11], [undefined, 22], [30, undefined]]);
        expect(p.rows[1].cells[1]?.quality).toBe(1);
    });
});

describe('beside each reading', () => {
    it('is how long after the one before it came, across the pages', async () => {
        const ask = server([[1000, 1], [3000, 2], [8000, 3], [8100, 4]]);
        const p = await newestPage(ask, 0, 10_000, 2);
        expect(times(p)).toEqual([8100, 8000]);
        expect(describeRows(p, true).map((d) => d.since)).toEqual([0.1, 5]);
        const q = await newestPage(ask, 0, p.next ?? NaN, 2);
        expect(describeRows(q, true).map((d) => d.since)).toEqual([2, null]);
        expect(needsMs(p.rows)).toBe(true);
        expect(needsMs(q.rows)).toBe(false);
    });
    it('is until when there was no value', async () => {
        const ask = server([[1000, 1], [3000, null, 2], [8000, 3], [9000, null, 2]]);
        expect(describeRows(await oldestPage(ask, 0, 10_000, 50), false).map((d) => d.gapUntil)).toEqual([null, 8000, null, 10_000]);
    });
});
