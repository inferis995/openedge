import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { AxiosError } from 'axios';
import { toast } from 'sonner';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { trendViewsApi, type SavedTrendView } from '@/api/trendViews';
import i18n from '@/i18n';
import { useAuthStore } from '@/stores/useAuthStore';
import { SavedViews } from './SavedViews';

vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });

const VIEW: SavedTrendView = { id: 4, name: 'Vasca', query: 'pens=1~c1&range=8h', created_by: 10, author: 'anna', updated_at: '2026-12-24T05:00:00Z' };

describe('the saved views', () => {
    beforeAll(async () => { await i18n.changeLanguage('it'); });
    beforeEach(() => {
        useAuthStore.setState({ user: { id: 12, username: 'boss', role: 'admin' } as never });
        vi.spyOn(trendViewsApi, 'list').mockResolvedValue([VIEW]);
    });
    afterEach(() => { vi.restoreAllMocks(); });

    const show = async (onOpened = vi.fn()) => {
        render(
            <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
                <SavedViews orgId={2} query="pens=1~c1&range=24h" opened={VIEW} onOpen={vi.fn()} onOpened={onOpened} />
            </QueryClientProvider>);
        fireEvent.click(screen.getByRole('button', { name: /Vasca/ }));
        fireEvent.click(await screen.findByRole('button', { name: 'Rinomina Vasca' }));
        const field = screen.getAllByRole('textbox', { name: 'Nome della vista' })[0];
        fireEvent.change(field, { target: { value: ' Vasca 1 ' } });
        fireEvent.submit(field);
        return onOpened;
    };
    it('get another name and are still the same view', async () => {
        const rename = vi.spyOn(trendViewsApi, 'rename').mockResolvedValue();
        const save = vi.spyOn(trendViewsApi, 'save'), remove = vi.spyOn(trendViewsApi, 'remove');
        const onOpened = await show();
        await waitFor(() => expect(rename).toHaveBeenCalledWith(4, 'Vasca 1'));
        await waitFor(() => expect(onOpened).toHaveBeenCalledWith({ ...VIEW, name: 'Vasca 1' }));
        expect(save).not.toHaveBeenCalled();
        expect(remove).not.toHaveBeenCalled();
    });
    it('do not take a name that another one has', async () => {
        const said = vi.spyOn(toast, 'error');
        vi.spyOn(trendViewsApi, 'rename').mockRejectedValue(Object.assign(new AxiosError('no', '409'), { response: { status: 409, data: { code: 'name_taken' } } }));
        const onOpened = await show();
        await waitFor(() => expect(said).toHaveBeenCalledWith('C\'è già una vista con questo nome'));
        expect(onOpened).not.toHaveBeenCalled();
        expect(screen.getAllByRole('textbox', { name: 'Nome della vista' })[0]).toHaveValue(' Vasca 1 ');
    });
});
