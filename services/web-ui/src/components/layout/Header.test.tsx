import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import { AxiosError, type AxiosResponse } from 'axios';
import '@/i18n';
import { sitesApi } from '@/api/sites';
import { areasApi } from '@/api/areas';
import { alarmsApi } from '@/api/alarms';
import { useMqttStore } from '@/stores/useMqttStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import Header from './Header';

const refused = (status: number) => new AxiosError('refused', undefined, undefined, undefined, { status, data: {} } as AxiosResponse);

const show = () => render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter><Header /></MemoryRouter>
    </QueryClientProvider>,
);

describe('Header, the remembered site and area', () => {
    beforeEach(() => {
        useMqttStore.setState({ connectMqtt: vi.fn() as never });
        vi.spyOn(alarmsApi, 'getActiveAlarms').mockResolvedValue([]);
        useNavigationStore.setState({ selectedOrgId: null, selectedSiteId: 7, selectedAreaId: 9 });
    });
    afterEach(() => { cleanup(); vi.restoreAllMocks(); });

    it('lets go of a site that is gone, and of its area with it', async () => {
        vi.spyOn(sitesApi, 'get').mockRejectedValue(refused(404));
        vi.spyOn(areasApi, 'get').mockRejectedValue(refused(404));
        show();
        await waitFor(() => expect(useNavigationStore.getState()).toMatchObject({ selectedSiteId: null, selectedAreaId: null }));
    });

    it('lets go of the area alone when its site is still there', async () => {
        vi.spyOn(sitesApi, 'get').mockResolvedValue({ id: 7, name: 'Sito' } as never);
        const get = vi.spyOn(areasApi, 'get').mockRejectedValue(refused(403));
        show();
        await waitFor(() => expect(useNavigationStore.getState().selectedAreaId).toBeNull());
        expect(get).toHaveBeenCalled();
        expect(useNavigationStore.getState().selectedSiteId).toBe(7);
    });

    it('keeps the selection when the server is only in trouble', async () => {
        const site = vi.spyOn(sitesApi, 'get').mockRejectedValue(refused(503));
        const area = vi.spyOn(areasApi, 'get').mockRejectedValue(refused(503));
        show();
        await waitFor(() => { expect(site).toHaveBeenCalled(); expect(area).toHaveBeenCalled(); });
        await new Promise((r) => setTimeout(r, 50));
        expect(useNavigationStore.getState()).toMatchObject({ selectedSiteId: 7, selectedAreaId: 9 });
    });
});
