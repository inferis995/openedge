import { AxiosError, type AxiosResponse } from 'axios';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import api from './client';
import { backupApi, type BackupUpload } from './backup';

vi.mock('./client', () => ({ default: { get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn() } }));

const failure = (status?: number, data?: unknown) =>
    new AxiosError('x', undefined, undefined, undefined, status ? { status, data } as AxiosResponse : undefined);
const file = new File([new Uint8Array(25)], 'openedge_x_20260101_030000.sql.gz');
const never = new AbortController().signal;

/** Without living through the waits between the attempts. */
const upload = (up: BackupUpload = { id: '', chunk: 0, sent: 0 }, onProgress = vi.fn()) => {
    const done = backupApi.upload(file, up, onProgress, never).then(() => up.id);
    done.catch(() => undefined);
    void vi.runAllTimersAsync();
    return done;
};
/** What is wrong for this long, from the second piece on. */
const downFor = (ms: number, fault: () => Error) => {
    const s = server({});
    const works = vi.mocked(api.put).getMockImplementation()!;
    let since = 0;
    vi.mocked(api.put).mockImplementation(async (...args) => {
        if (s.size() >= 10) since ||= Date.now();
        if (since && Date.now() - since < ms) throw fault();
        return works(...args);
    });
    return s;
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

    it('waits for a connection that is away for minutes, and says so', async () => {
        const s = downFor(20 * 60_000, () => failure());
        const onProgress = vi.fn();
        await expect(upload(undefined, onProgress)).resolves.toBe('u1');
        expect(s.size()).toBe(25);
        expect(onProgress).toHaveBeenCalledWith(40, true);
        expect(api.delete).not.toHaveBeenCalled();
    });

    it('stops after half an hour, and goes on from there when asked', async () => {
        const s = downFor(40 * 60_000, () => failure(502));
        const up = { id: '', chunk: 0, sent: 0 };
        await expect(upload(up)).rejects.toThrow();
        expect(up).toEqual({ id: 'u1', chunk: 10, sent: 10 });
        expect(api.delete).not.toHaveBeenCalled();
        await expect(upload(up)).resolves.toBe('u1');
        expect(s.size()).toBe(25);
        expect(api.post).toHaveBeenCalledTimes(1);
    });

    it('asks at once when the disk of the server is full, and keeps what it has', async () => {
        const s = server({ 2: () => { throw failure(507); } });
        const up = { id: '', chunk: 0, sent: 0 };
        await expect(upload(up)).rejects.toThrow();
        expect(s.offsets).toEqual([0, 10]);
        expect(api.delete).not.toHaveBeenCalled();
        await expect(upload(up)).resolves.toBe('u1');
    });

    it('starts again when the server does not know the upload any more', async () => {
        const s = server({ 2: () => { throw failure(404); } });
        const up = { id: '', chunk: 0, sent: 0 };
        await expect(upload(up)).rejects.toThrow();
        expect(s.offsets).toEqual([0, 10]);
        expect(up).toMatchObject({ id: '', sent: 0 });
    });
});
