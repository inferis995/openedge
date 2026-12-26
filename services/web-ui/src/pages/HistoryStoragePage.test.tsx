import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import i18n from '@/i18n';
import { historyApi, type StorageAnswer, type TagStorage } from '@/api/history';
import { useAuthStore } from '@/stores/useAuthStore';
import HistoryStoragePage from './HistoryStoragePage';

vi.mock('@/api/history', async (original) => ({
    ...await original<object>(),
    historyApi: { storage: { list: vi.fn(), update: vi.fn() } },
}));
vi.mock('@/api/organizations', () => ({ organizationsApi: { getAll: vi.fn().mockResolvedValue([]) } }));

const tag = (id: number, name: string, o: Partial<TagStorage> = {}): TagStorage => ({
    id, name, code: `4000${id}`, path: 'Sede / Reparto / plc1', data_type: 'REAL', unit: '°C',
    historize: true, mode: 'change', deadband: 0, min_interval_ms: 0, max_interval_s: null, trend_line: 'auto', line: 'linear', readings_24h: 5000, last_at: Date.now() - 60_000, ...o,
});
const tags = [tag(1, 'forno'), tag(2, 'pompa', { data_type: 'BOOL', unit: '', line: 'step' }), tag(3, 'spento', { historize: false, readings_24h: 0, last_at: null })];
const answer = (o: Partial<StorageAnswer> = {}): StorageAnswer => ({
    tags, total: tags.length, default_max_interval_s: 600, retention_days: 90, readings_24h: 10_000, historized: 2, ...o,
});
const list = vi.mocked(historyApi.storage.list), update = vi.mocked(historyApi.storage.update);

function open(role = 'admin') {
    useAuthStore.setState({ user: { id: 1, username: 'x', role } as never });
    render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <MemoryRouter initialEntries={['/history-storage']}><HistoryStoragePage /></MemoryRouter>
        </QueryClientProvider>,
    );
}

describe('the storage page', () => {
    beforeEach(async () => {
        await i18n.changeLanguage('it');
        list.mockReset().mockResolvedValue(answer());
        update.mockReset().mockResolvedValue({ updated: 1 });
    });

    it('asks for all the tags, a thousand at a time', async () => {
        list.mockResolvedValueOnce(answer({ tags: tags.slice(0, 2) })).mockResolvedValueOnce(answer({ tags: tags.slice(2) }));
        open();
        expect(await screen.findByRole('button', { name: 'spento' })).toBeTruthy();
        expect(list.mock.calls.map((c) => c[0])).toEqual([{ limit: 1000 }, { limit: 1000, offset: 2 }]);
        // 10 000 readings of a hundred bytes, for ninety days.
        expect(screen.getByText('90 MB')).toBeTruthy();
    });

    it('saves only what was changed of a tag', async () => {
        open();
        fireEvent.click(await screen.findByRole('button', { name: 'forno' }));
        const dialog = await screen.findByRole('dialog');
        const save = within(dialog).getByRole('button', { name: 'Salva modifiche' });
        expect(save).toHaveProperty('disabled', true);
        fireEvent.change(within(dialog).getByLabelText('Variazione minima'), { target: { value: '0,5' } });
        expect(within(dialog).getByTestId('storage-words').textContent).toBe('Salva quando cambia di almeno 0,5\u00a0°C, e comunque ogni 10 minuti.');
        fireEvent.click(save);
        await waitFor(() => expect(update).toHaveBeenCalledWith({ tag_ids: [1], deadband: 0.5 }));
        await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    });

    it('does not save what is not a number', async () => {
        open();
        fireEvent.click(await screen.findByRole('button', { name: 'forno' }));
        const dialog = await screen.findByRole('dialog');
        fireEvent.change(within(dialog).getByLabelText('Variazione minima'), { target: { value: 'poco' } });
        expect(within(dialog).getByRole('alert').textContent).toBe('Scrivi un numero, da 0 in su.');
        expect(within(dialog).getByRole('button', { name: 'Salva modifiche' })).toHaveProperty('disabled', true);
    });

    it('stops storing a tag whatever was being typed in its settings', async () => {
        open();
        fireEvent.click(await screen.findByRole('button', { name: 'forno' }));
        const dialog = await screen.findByRole('dialog');
        fireEvent.change(within(dialog).getByLabelText('Variazione minima'), { target: { value: 'poco' } });
        fireEvent.click(within(dialog).getByRole('switch'));
        fireEvent.click(within(dialog).getByRole('button', { name: 'Salva modifiche' }));
        await waitFor(() => expect(update).toHaveBeenCalledWith({ tag_ids: [1], historize: false }));
    });

    it('shows what becomes of many tags before changing them', async () => {
        open();
        fireEvent.click(await screen.findByLabelText('Scegli tutti i tag della pagina'));
        fireEvent.click(screen.getByRole('button', { name: 'Cambia come si salvano' }));
        const dialog = await screen.findByRole('dialog');
        fireEvent.click(within(dialog).getByRole('checkbox', { name: 'Salva lo storico' }));
        expect(within(dialog).getByText('Cambia 1 tag. 2 sono già così.')).toBeTruthy();
        expect(within(dialog).getByText('Non viene salvato: del tag si vede solo il valore attuale.')).toBeTruthy();
        fireEvent.click(within(dialog).getByRole('button', { name: 'Cambia 1 tag' }));
        await waitFor(() => expect(update).toHaveBeenCalledWith({ tag_ids: [3], historize: true }));
    });

    it('keeps the choice and says why when the server refuses', async () => {
        update.mockRejectedValue(new Error('the database is busy'));
        open();
        fireEvent.click(await screen.findByLabelText('Scegli spento'));
        fireEvent.click(screen.getByRole('button', { name: 'Cambia come si salvano' }));
        const dialog = await screen.findByRole('dialog');
        fireEvent.click(within(dialog).getByRole('checkbox', { name: 'Salva lo storico' }));
        fireEvent.click(within(dialog).getByRole('button', { name: 'Cambia 1 tag' }));
        expect((await within(dialog).findByRole('alert')).textContent).toBe('the database is busy');
    });

    it('only shows the settings to who may not change them', async () => {
        open('operator');
        fireEvent.click(await screen.findByRole('button', { name: 'forno' }));
        const dialog = await screen.findByRole('dialog');
        expect(screen.queryByLabelText('Scegli forno')).toBeNull();
        expect(within(dialog).queryByRole('button', { name: 'Salva modifiche' })).toBeNull();
        expect(within(dialog).getByLabelText('Variazione minima')).toHaveProperty('disabled', true);
    });

    it('says why it has nothing to show', async () => {
        list.mockRejectedValue(new Error('no answer'));
        open();
        expect((await screen.findByRole('alert')).textContent).toContain('no answer');
        expect(screen.getByRole('button', { name: 'Riprova' })).toBeTruthy();
    });
});
