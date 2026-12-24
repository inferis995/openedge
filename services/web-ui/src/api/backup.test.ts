import { AxiosError, type AxiosResponse } from 'axios';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import api from './client';
import { backupApi } from './backup';

vi.mock('./client', () => ({ default: { get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn() } }));

const failure = (status?: number, data?: unknown) =>
    new AxiosError('x', undefined, undefined, undefined, status ? { status, data } as AxiosResponse : undefined);
const file = new File([new Uint8Array(25)], 'openedge_x_20260101_030000.sql.gz');
const never = new AbortController().signal;

/** Without living through the waits between the attempts. */
const upload = () => {
    const done = backupApi.upload(file, vi.fn(), never);
    done.catch(() => undefined);
    void vi.runAllTimersAsync();
    return done;
};

/** The server's side of an upload: what it holds, and what goes wrong at which call. */
const server = (faults: Record<number, () => never>) => {
    let received = 0;
    let calls = 0;
    const offsets: number[] = [];
    vi.mocked(api.put).mockImplementation(async (_url, body, config) => {
        const offset = (config?.params as { offset: number }).offset;
        offsets.push(offset);
        faults[++calls]?.();
        if (offset !== received) throw failure(409, { received });
        received += (body as Blob).size;
        return { data: { received } };
    });
    return { offsets, size: () => received, accept: (n: number) => { received += n; } };
};

describe('sending a backup in pieces', () => {
    beforeEach(() => {
        vi.clearAllMocks();
        vi.useFakeTimers();
        vi.mocked(api.post).mockResolvedValue({ data: { id: 'u1', chunk_bytes: 10 } });
        vi.mocked(api.delete).mockResolvedValue({ data: null });
    });

    afterEach(() => { vi.useRealTimers(); });

    it('sends every piece once', async () => {
        const s = server({});
        await expect(upload()).resolves.toBe('u1');
        expect(s.offsets).toEqual([0, 10, 20]);
        expect(s.size()).toBe(25);
    });

    it('sends a piece again when the connection drops', async () => {
        const s = server({ 2: () => { throw failure(); } });
        await upload();
        expect(s.offsets).toEqual([0, 10, 10, 20]);
        expect(s.size()).toBe(25);
    });

    it('goes on from where the server is when only the answer was lost', async () => {
        const s = server({ 2: () => { s.accept(10); throw failure(); } });
        await upload();
        expect(s.offsets).toEqual([0, 10, 10, 20]);
        expect(s.size()).toBe(25);
    });

    it('stops at once on a refusal, and removes what was sent', async () => {
        const s = server({ 1: () => { throw failure(413); } });
        await expect(upload()).rejects.toThrow();
        expect(s.offsets).toEqual([0]);
        expect(api.delete).toHaveBeenCalledWith('/system/restore/uploads/u1');
    });

    it('gives up after a while', async () => {
        vi.mocked(api.put).mockRejectedValue(failure(502));
        await expect(upload()).rejects.toThrow();
        expect(vi.mocked(api.put).mock.calls.length).toBe(6);
        expect(api.delete).toHaveBeenCalled();
    });
});
