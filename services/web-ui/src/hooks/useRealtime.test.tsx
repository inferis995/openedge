import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useAuthStore } from '@/stores/useAuthStore';
import { useRealtime } from './useRealtime';

class FakeSocket {
    static OPEN = 1;
    static CONNECTING = 0;
    static all: FakeSocket[] = [];
    readyState = 0;
    sent: unknown[] = [];
    onopen?: () => void;
    onclose?: () => void;
    onerror?: () => void;
    onmessage?: (e: { data: string }) => void;
    constructor(readonly url: string) { FakeSocket.all.push(this); }
    send(text: string) { this.sent.push(JSON.parse(text)); }
    close() { this.readyState = 3; }
    open() { this.readyState = 1; this.onopen?.(); }
    say(message: unknown) { this.onmessage?.({ data: JSON.stringify(message) }); }
}

const last = () => FakeSocket.all[FakeSocket.all.length - 1];
const values = (...ids: number[]) => ({ kind: 'values', values: ids.map((id) => ({ tag_id: id, org_id: 1, v: id * 10, ts: 1000, q: 0 })) });

beforeEach(() => {
    FakeSocket.all = [];
    vi.useFakeTimers();
    vi.stubGlobal('WebSocket', FakeSocket);
    vi.spyOn(console, 'warn').mockReturnValue();
    useAuthStore.setState({ token: 'token' });
});
afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
});
const frame = () => act(() => { vi.advanceTimersByTime(300); });

describe('useRealtime', () => {
    it('applies a batch of values in one go, with the reason', () => {
        const onBatch = vi.fn();
        let renders = 0;
        const { result } = renderHook(() => { renders++; return useRealtime(1, undefined, onBatch); });
        act(() => last().open());
        const before = renders;
        act(() => {
            last().say(values(1, 2));
            last().say({ kind: 'values', values: [{ tag_id: 2, v: null, ts: 2000, q: 2, qr: 'comm_failure' }] });
        });
        expect(renders).toBe(before);
        frame();
        expect(renders).toBe(before + 1);
        expect(onBatch).toHaveBeenCalledTimes(1);
        expect(result.current.values.get(1)).toEqual({ value: 10, timestamp: 1000, quality: 0, reason: undefined });
        expect(result.current.values.get(2)).toEqual({ value: null, timestamp: 2000, quality: 2, reason: 'comm_failure' });
        expect(last().sent).toEqual([]); // every tag: nothing to ask for
    });

    it('gives the messages that are not values to onEvent', () => {
        const onEvent = vi.fn();
        const { result } = renderHook(() => useRealtime(1, undefined, undefined, onEvent));
        act(() => { last().open(); last().say({ kind: 'alarm', tag_id: 5 }); });
        frame();
        expect(onEvent).toHaveBeenCalledWith({ kind: 'alarm', tag_id: 5 });
        expect(result.current.values.size).toBe(0);
    });

    it('asks for its tags when the socket opens, when they change and when it opens again', () => {
        const { result, rerender } = renderHook(({ ids }) => useRealtime(1, new Set(ids)), { initialProps: { ids: [1, 2] } });
        act(() => last().open());
        expect(last().sent).toEqual([{ tags: [1, 2] }]);
        act(() => last().say(values(1, 2, 3)));
        frame();
        expect([...result.current.values.keys()]).toEqual([1, 2]);

        rerender({ ids: [2, 1] }); // the same tags
        expect(last().sent).toHaveLength(1);
        rerender({ ids: [2, 3] });
        expect(last().sent[1]).toEqual({ tags: [2, 3] });
        expect([...result.current.values.keys()]).toEqual([2]);
        expect(FakeSocket.all).toHaveLength(1);

        act(() => last().onclose?.());
        act(() => { vi.advanceTimersByTime(1100); });
        expect(FakeSocket.all).toHaveLength(2);
        act(() => last().open());
        expect(last().sent).toEqual([{ tags: [2, 3] }]);
    });

    it('asks for nothing with an empty set, and takes another socket to have everything', () => {
        const { rerender } = renderHook(({ ids }: { ids?: Set<number> }) => useRealtime(1, ids), { initialProps: { ids: new Set<number>() } as { ids?: Set<number> } });
        act(() => last().open());
        expect(last().sent).toEqual([{ tags: [] }]);
        rerender({ ids: undefined });
        expect(FakeSocket.all).toHaveLength(2);
        act(() => last().open());
        expect(last().sent).toEqual([]);
    });
});
