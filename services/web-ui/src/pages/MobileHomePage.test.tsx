import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import i18n from '@/i18n';
import { alarmsApi } from '@/api/alarms';
import { favoritesApi } from '@/api/favorites';
import { gatewaysApi } from '@/api/gateways';
import { modulesApi } from '@/api/modules';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import MobileHomePage from './MobileHomePage';

function renderHome() {
    render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <MemoryRouter><MobileHomePage /></MemoryRouter>
        </QueryClientProvider>,
    );
}

beforeEach(async () => {
    await i18n.changeLanguage('it');
    useAuthStore.setState({ token: 't', user: { id: 1, username: 'tecnico', role: 'user', full_name: 'T', org_id: 1 } as never });
    useNavigationStore.setState({ selectedOrgId: 1 });
    vi.spyOn(modulesApi, 'forOrg').mockRejectedValue(new Error('offline'));
});
afterEach(() => {
    vi.restoreAllMocks();
    useAuthStore.setState({ token: null, user: null });
    useNavigationStore.setState({ selectedOrgId: null });
});

describe('phone home', () => {
    it('says there is nothing to do only when the server answered so', async () => {
        vi.spyOn(alarmsApi, 'getActiveAlarms').mockResolvedValue([]);
        vi.spyOn(gatewaysApi, 'getAll').mockResolvedValue([]);
        vi.spyOn(favoritesApi, 'list').mockResolvedValue([]);
        renderHome();
        expect(await screen.findByText('Nessun allarme da confermare.')).toBeTruthy();
        expect(await screen.findByText(i18n.t('mobile.home.no_favorites'))).toBeTruthy();
    });

    it('does not call a plant quiet when nothing could be read', async () => {
        vi.spyOn(alarmsApi, 'getActiveAlarms').mockRejectedValue(new Error('offline'));
        vi.spyOn(gatewaysApi, 'getAll').mockRejectedValue(new Error('offline'));
        vi.spyOn(favoritesApi, 'list').mockRejectedValue(new Error('offline'));
        renderHome();
        expect(await screen.findByText(i18n.t('mobile.home.alarms_failed'))).toBeTruthy();
        expect(await screen.findByText(i18n.t('mobile.favorites.load_failed'))).toBeTruthy();
        expect(await screen.findByText(i18n.t('coreTables.gw.load_error'))).toBeTruthy();
        expect(screen.queryByText('Nessun allarme da confermare.')).toBeNull();
        expect(screen.queryByText(i18n.t('mobile.home.no_favorites'))).toBeNull();
    });
});
