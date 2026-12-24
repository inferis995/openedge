import { Suspense } from 'react';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { PageErrorBoundary } from '@/components/ErrorBoundary';
import { lazyPage, loadPart } from './lazyPage';

const FLAG = 'openedge.chunk-reload';

const server = vi.fn();

beforeEach(() => {
    sessionStorage.clear();
    server.mockReset().mockResolvedValue({ ok: true });
    vi.stubGlobal('fetch', server);
});
afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks(); vi.unstubAllGlobals(); });

describe('loadPart', () => {
    const gone = () => Promise.reject(new Error('Failed to fetch dynamically imported module'));

    it('loads the page again when a part is gone, once a minute', async () => {
        const reload = vi.fn();
        const settled = vi.fn();
        void loadPart(gone, reload).then(settled, settled);
        await vi.waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
        expect(settled).not.toHaveBeenCalled(); // no error flashes before the reload

        // Still gone after the reload: the error, not a loop.
        await expect(loadPart(gone, reload)).rejects.toThrow('Failed to fetch');
        expect(reload).toHaveBeenCalledTimes(1);

        // The server is updated again an hour later.
        sessionStorage.setItem(FLAG, String(Date.now() - 3_600_000));
        void loadPart(gone, reload);
        await vi.waitFor(() => expect(reload).toHaveBeenCalledTimes(2));
    });

    it('keeps the open application when the server does not answer', async () => {
        const reload = vi.fn();
        server.mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValueOnce({ ok: false });
        await expect(loadPart(gone, reload)).rejects.toThrow('Failed to fetch dynamically');
        await expect(loadPart(gone, reload)).rejects.toThrow('Failed to fetch dynamically');
        vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false);
        await expect(loadPart(gone, reload)).rejects.toThrow('Failed to fetch dynamically');
        expect(reload).not.toHaveBeenCalled();
        expect(sessionStorage.getItem(FLAG)).toBeNull(); // back at once when it answers
    });

    it('does not reload when nothing can remember that it did', async () => {
        vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('denied'); });
        const reload = vi.fn();
        await expect(loadPart(gone, reload)).rejects.toThrow('Failed to fetch');
        expect(reload).not.toHaveBeenCalled();
    });
});

describe('lazyPage', () => {
    it('shows the default export, or the one named', async () => {
        const One = lazyPage(() => Promise.resolve({ default: () => <p>first</p> }));
        const Two = lazyPage(() => Promise.resolve({ Second: ({ n }: { n: number }) => <p>second {n}</p> }), 'Second');
        render(<Suspense fallback="wait"><One /><Two n={2} /></Suspense>);
        expect(await screen.findByText('first')).toBeTruthy();
        expect(screen.getByText('second 2')).toBeTruthy();
    });

    it('says that a download failed, and downloads again on retry', async () => {
        vi.spyOn(console, 'error').mockImplementation(() => { /* the boundary logs it */ });
        sessionStorage.setItem(FLAG, String(Date.now())); // just reloaded
        const load = vi.fn()
            .mockRejectedValueOnce(new Error('no network'))
            .mockResolvedValue({ default: () => <p>the page</p> });
        const Page = lazyPage(load as () => Promise<{ default: () => React.JSX.Element }>);
        render(<PageErrorBoundary resetKey="/x"><Suspense fallback="wait"><Page /></Suspense></PageErrorBoundary>);
        expect(await screen.findByText('no network')).toBeTruthy();
        expect(load).toHaveBeenCalledTimes(1);

        await act(async () => { await new Promise((r) => setTimeout(r, 1100)); });
        fireEvent.click(screen.getAllByRole('button')[0]);
        expect(await screen.findByText('the page')).toBeTruthy();
        expect(load).toHaveBeenCalledTimes(2);
    });
});
