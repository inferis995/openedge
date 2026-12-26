import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import '@testing-library/jest-dom/vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { AxiosError, AxiosHeaders, type AxiosResponse } from 'axios';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { historyApi, type HistoryAnswer } from '@/api/history';
import i18n from '@/i18n';
import { saveBlob } from '@/lib/download';
import { useAuthStore } from '@/stores/useAuthStore';
import { ExportDialog } from './ExportDialog';

vi.mock('@/lib/download', () => ({ saveBlob: vi.fn() }));

const D = 86400e3, to = Date.parse('2026-12-24T05:00:00Z');
const tags = [
    { id: 1, name: 'temperatura', path: 'Sede / Forno', unit: '°C', data_type: 'REAL' },
    { id: 2, name: 'pompa', path: 'Sede / Forno', unit: '', data_type: 'BOOL' },
];
const refused = (status: number, data: unknown) => {
    const config = { headers: new AxiosHeaders() };
    return new AxiosError('refused', 'ERR', config, null, { status, data, statusText: '', headers: {}, config } as AxiosResponse);
};
const user = (can_export_data: boolean) =>
    ({ id: 1, username: 'u', role: 'viewer', permissions: { can_export_data } }) as unknown as ReturnType<typeof useAuthStore.getState>['user'];

function open(allowed = true) {
    useAuthStore.setState({ user: user(allowed) });
    render(
        <QueryClientProvider client={new QueryClient()}>
            <ExportDialog open onOpenChange={vi.fn()} tags={tags} period={{ start: to - 100 * D, end: to }} tz="Europe/Rome" />
        </QueryClientProvider>,
    );
}
const submit = () => fireEvent.click(screen.getByRole('button', { name: /^Esporta in/ }));

vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });

beforeEach(async () => {
    vi.restoreAllMocks();
    localStorage.clear();
    await i18n.changeLanguage('it');
    vi.spyOn(historyApi, 'query').mockResolvedValue({ series: [{ columns: { count: [100, null] } }, { columns: { count: [20, 3] } }] } as unknown as HistoryAnswer);
});

describe('ExportDialog', () => {
    it('says how much there is, and what came', async () => {
        const send = vi.spyOn(historyApi, 'export').mockResolvedValue({ blob: new Blob(['x']), name: 'storico.xlsx', rows: 123 });
        open();
        expect(await screen.findByText('Circa 123 letture')).toBeInTheDocument();
        fireEvent.click(screen.getByRole('button', { name: 'Togli pompa dal file' }));
        submit();
        expect(await screen.findByText('storico.xlsx, 123 righe')).toBeInTheDocument();
        expect(send.mock.calls[0][0]).toMatchObject({ tag_ids: [1], start: to - 100 * D, end: to, format: 'xlsx', layout: 'long', tz: 'Europe/Rome' });
        expect(saveBlob).toHaveBeenCalledWith(expect.any(Blob), 'storico.xlsx');
    });
    it('offers what fits when the file would be too big', async () => {
        const send = vi.spyOn(historyApi, 'export')
            .mockRejectedValueOnce(refused(422, { code: 'file_too_big', rows: 4_000_000, max: 1_000_000 }))
            .mockResolvedValue({ blob: new Blob(), name: 'a.xlsx', rows: 1 });
        open();
        submit();
        expect(await screen.findByRole('alert')).toHaveTextContent('circa 4.000.000 righe');
        fireEvent.click(screen.getByRole('button', { name: 'Scrivere un valore ogni 5 minuti' }));
        expect(screen.queryByRole('alert')).toBeNull();
        submit();
        await waitFor(() => expect(send).toHaveBeenCalledTimes(2));
        expect(send.mock.calls[1][0]).toMatchObject({ interval: '5m', functions: ['average', 'min', 'max'], layout: 'wide' });
    });
    it('can shorten the period instead', async () => {
        const send = vi.spyOn(historyApi, 'export')
            .mockRejectedValueOnce(refused(422, { code: 'file_too_big', rows: 4_000_000, max: 1_000_000 }))
            .mockResolvedValue({ blob: new Blob(), name: 'a.xlsx', rows: 1 });
        open();
        submit();
        fireEvent.click(await screen.findByRole('button', { name: /^Esportare solo una parte/ }));
        submit();
        await waitFor(() => expect(send).toHaveBeenCalledTimes(2));
        expect(send.mock.calls[1][0]).toMatchObject({ start: to - 22 * D, end: to });
    });
    it('offers what is left of a period whose readings are gone', async () => {
        const since = to - 30 * D;
        const send = vi.spyOn(historyApi, 'export')
            .mockRejectedValueOnce(refused(422, { code: 'not_kept', since, interval: '1h' }))
            .mockResolvedValue({ blob: new Blob(), name: 'a.xlsx', rows: 1 });
        const seen = vi.fn();
        Element.prototype.scrollIntoView = seen;
        open();
        expect(seen).not.toHaveBeenCalled();
        submit();
        await waitFor(() => expect(seen).toHaveBeenCalledTimes(1));
        expect(await screen.findByRole('alert')).toHaveTextContent('Le letture prima del 24/11/2026 06:00 non ci sono più');
        expect(screen.getByRole('button', { name: 'Esportare solo una parte: dal 24/11/2026 06:00 al 24/12/2026 06:00' })).toBeInTheDocument();
        fireEvent.click(screen.getByRole('button', { name: 'Scrivere un valore ogni ora' }));
        submit();
        await waitFor(() => expect(send).toHaveBeenCalledTimes(2));
        expect(send.mock.calls[1][0]).toMatchObject({ interval: '1h', start: to - 100 * D });
    });
    it('tries again when the server is busy', async () => {
        const send = vi.spyOn(historyApi, 'export').mockRejectedValue(refused(503, { code: 'busy' }));
        open();
        submit();
        fireEvent.click(await screen.findByRole('button', { name: 'Riprova' }));
        await waitFor(() => expect(send).toHaveBeenCalledTimes(2));
    });
    it('leaves out the tags that are gone', async () => {
        const send = vi.spyOn(historyApi, 'export').mockRejectedValue(refused(403, { code: 'tags_not_found', tag_ids: [2] }));
        open();
        submit();
        expect(await screen.findByRole('alert')).toHaveTextContent('pompa');
        fireEvent.click(screen.getByRole('button', { name: 'Toglili dal file' }));
        submit();
        await waitFor(() => expect(send).toHaveBeenCalledTimes(2));
        expect(send.mock.calls[1][0].tag_ids).toEqual([1]);
    });
    it('can be stopped, and then nothing is saved', async () => {
        let signal: AbortSignal | undefined;
        vi.spyOn(historyApi, 'export').mockImplementation((_, s) => {
            signal = s;
            return new Promise(() => {});
        });
        open();
        submit();
        fireEvent.click(await screen.findByRole('button', { name: 'Interrompi' }));
        expect(signal?.aborted).toBe(true);
        expect(await screen.findByRole('button', { name: 'Esporta in Excel' })).toBeEnabled();
        expect(screen.queryByRole('alert')).toBeNull();
    });
    it('says who can give the permission it needs', () => {
        open(false);
        expect(screen.getByText(/Esportare dati/)).toBeInTheDocument();
        expect(screen.queryByRole('button', { name: /^Esporta in/ })).toBeNull();
    });
});
