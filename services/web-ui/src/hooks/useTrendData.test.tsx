import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import { AxiosError } from 'axios';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { historyApi, type HistoryAnswer } from '@/api/history';
import { useTrendData, type TrendQuestion } from './useTrendData';

type Asked = Parameters<typeof historyApi.query>[0];
const HOUR = 3600e3;
let now = 0, asked: Asked[] = [];

const answer = (p: Asked): HistoryAnswer => ({
    start: p.start, end: p.end, now: Date.now(), tz: 'Europe/Rome', mode: 'raw',
    series: p.tag_ids.map(id => ({
        id, name: `T${id}`, code: '', path: '', data_type: 'REAL', unit: '', decimals: 1, historize: true, line: p.line ?? 'linear', mode: 'raw', source: 'raw',
        times: [Number(p.end) - 60_000], columns: { value: [id] }, quality: [0], known_until: Number(p.end),
    })),
}) as unknown as HistoryAnswer;

const open = (q: Partial<TrendQuestion> = {}) => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    return renderHook((o: Partial<TrendQuestion>) => useTrendData({ orgId: 2, pens: [{ id: 1 }, { id: 2 }], period: { preset: '1h' }, live: true, points: 800, ...q, ...o }), {
        initialProps: {}, wrapper: ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
    });
};

describe('the readings of a trend', () => {
    beforeEach(() => {
        now = Date.now();
        asked = [];
        vi.spyOn(historyApi, 'query').mockImplementation(async p => { asked.push(p); return answer(p); });
    });
    afterEach(() => { vi.restoreAllMocks(); });

    it('are asked for all pens at once, with as many points as can be seen', async () => {
        const h = open();
        await waitFor(() => expect(h.result.current.answer).toBeDefined());
        expect(asked).toHaveLength(1);
        expect(asked[0]).toMatchObject({ tag_ids: [1, 2], mode: 'auto', points: 800 });
        expect(Number(asked[0].end) - Number(asked[0].start)).toBe(HOUR);
        expect([...h.result.current.stage.traces.keys()]).toEqual([1, 2]);
        expect(h.result.current.tz).toBe('Europe/Rome');
        expect(h.result.current.loading).toBe(false);
    });
    it('of a pen with a line of its own are asked apart, and are one answer', async () => {
        const h = open({ pens: [{ id: 1 }, { id: 2, line: 'step' }, { id: 3 }] });
        await waitFor(() => expect(h.result.current.answer).toBeDefined());
        expect(asked.map(a => [a.tag_ids, a.line])).toEqual([[[1, 3], undefined], [[2], 'step']]);
        expect(h.result.current.stage.traces.get(2)?.line).toBe('step');
        expect(h.result.current.tags.size).toBe(3);
    });
    it('are not asked before the page knows how wide it is, for whom, and what', () => {
        for (const q of [{ points: 0 }, { orgId: null }, { pens: [] }]) open(q);
        expect(asked).toHaveLength(0);
    });
    it('are asked again after contact was lost, without a line over the time between', async () => {
        const h = open();
        await waitFor(() => expect(h.result.current.answer).toBeDefined());
        const { stage, feed } = h.result.current;
        act(() => feed.onConnected(true));
        expect(asked).toHaveLength(1); // it had only just answered
        act(() => feed.onBatch(new Map([[1, { value: 5, timestamp: Date.now() + 1, quality: 0 }]])));
        expect(stage.valueAt(1, null).value).toBe(5);
        const clock = vi.spyOn(Date, 'now');
        clock.mockReturnValue(now + 20_000);
        act(() => feed.onConnected(false));
        clock.mockReturnValue(now + 80_000);
        expect(stage.valueAt(1, now + 50_000).value).toBeNull();
        act(() => feed.onConnected(true));
        await waitFor(() => expect(asked).toHaveLength(2));
    });
    it('keep what is on screen when they cannot be renewed, and say why', async () => {
        const h = open();
        await waitFor(() => expect(h.result.current.answer).toBeDefined());
        const refused = new AxiosError('no', '400');
        Object.assign(refused, { response: { status: 404, data: { code: 'tags_not_found', tag_ids: [2] } } });
        vi.mocked(historyApi.query).mockRejectedValue(refused);
        act(() => h.result.current.refetch());
        await waitFor(() => expect(h.result.current.error).toBe(refused));
        expect(h.result.current.stage.traces.size).toBe(2);
        expect(h.result.current.missing).toEqual([2]);
    });
    it('of the period before stay on screen until those of another one come, and are not taken for them', async () => {
        const h = open({ live: false, period: { from: 1000 * HOUR, to: 1001 * HOUR } });
        await waitFor(() => expect(h.result.current.settled).toBe(true));
        let come: (a: HistoryAnswer) => void = () => {};
        vi.mocked(historyApi.query).mockImplementation(p => { asked.push(p); return new Promise(ok => { come = ok; }); });
        h.rerender({ live: false, period: { from: 999 * HOUR, to: 1000 * HOUR } });
        await waitFor(() => expect(asked).toHaveLength(2));
        expect(h.result.current.settled).toBe(false);
        expect(h.result.current.answer?.start).toBe(1000 * HOUR);
        act(() => come(answer(asked[1])));
        await waitFor(() => expect(h.result.current.settled).toBe(true));
        expect(h.result.current.answer?.start).toBe(999 * HOUR);
    });
    it('of another period are laid over, and say when they are still those of the window before', async () => {
        const day = 24 * HOUR, at = Date.UTC(2026, 10, 10);
        const h = open({ live: false, compare: '7d', period: { from: at, to: at + HOUR } });
        await waitFor(() => expect(h.result.current.other?.settled).toBe(true));
        expect(h.result.current.other?.window).toMatchObject({ from: at - 7 * day, to: at - 7 * day + HOUR });
        expect([...h.result.current.stage.others.keys()]).toEqual([1, 2]);
        let fail: (e: Error) => void = () => {};
        vi.mocked(historyApi.query).mockImplementation(p => (Number(p.start) < at - day ? new Promise((_, no) => { fail = no; }) : Promise.resolve(answer(p))));
        h.rerender({ period: { from: at + HOUR, to: at + 2 * HOUR } });
        await waitFor(() => expect(h.result.current.settled).toBe(true));
        expect(h.result.current.other?.settled).toBe(false);
        const refused = Object.assign(new AxiosError('no', '400'), { response: { status: 400, data: { code: 'bad_period' } } });
        act(() => fail(refused));
        await waitFor(() => expect(h.result.current.other?.error).toBe(refused));
        expect(h.result.current.stage.others.size).toBe(0);
        h.rerender({ compare: 'off' });
        expect(h.result.current.other).toBeNull();
    });
    it('of a calendar day wait for the plant\'s zone: today begins at its midnight', async () => {
        const h = open({ period: { preset: 'today' } });
        await waitFor(() => expect(h.result.current.answer).toBeDefined());
        const last = asked[asked.length - 1];
        expect(new Intl.DateTimeFormat('it', { timeZone: 'Europe/Rome', hour: '2-digit', minute: '2-digit' }).format(Number(last.start))).toBe('00:00');
    });
});
