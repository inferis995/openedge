import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import '@/i18n';
import i18n from '@/i18n';
import { dashboardApi } from '@/api/dashboard';
import { gatewaysApi } from '@/api/gateways';
import { sitesApi } from '@/api/sites';
import { modulesApi } from '@/api/modules';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import type { Gateway } from '@/types';
import DashboardPage from './DashboardPage';

const overview = {
    generated_at: new Date().toISOString(),
    system: { ready: true, db_ok: true, api_uptime_sec: 60 },
    gateways: { online: 1, offline: 0, unknown: 0 },
    alarms: { active_by_level: { critical: 1 }, active_total: 1, last_24h_fired: 1, trend_7d: [], recent_top5: [] },
    kpi: [
        { key: 'open_critical', label: 'Critical attivi', value: 1, unit: '', delta_pct: 0, trend: 'flat', good_when: 'down' },
        { key: 'writes_24h', label: 'Write PLC (24h)', value: 0, unit: '', delta_pct: 0, trend: 'flat', good_when: 'up' },
    ],
    operations: { recipe_loads_24h: 0, writes_24h: 0, logins_24h: 0, notif_email_enabled: false, notif_telegram_enabled: false, notif_min_severity: 'medium' },
    activity: [{ type: 'write', timestamp: new Date().toISOString(), title: 'Write PLC', details: 'admin' }],
    shift: null,
};

// Organization 1 has a plant, organization 2 is empty: the gateway list
// answers for the organization the request is made for.
let plantOf: Record<number, Gateway[]> = {};

function renderDashboard() {
    render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <MemoryRouter><DashboardPage /></MemoryRouter>
        </QueryClientProvider>,
    );
}

beforeEach(async () => {
    await i18n.changeLanguage('it');
    // A global admin: no organization of their own, one chosen in the header.
    useAuthStore.setState({ token: 't', user: { id: 1, username: 'admin', role: 'admin', full_name: 'A', org_id: null } as never });
    plantOf = { 1: [{ id: 5 } as Gateway], 2: [] };
    vi.spyOn(dashboardApi, 'overview').mockResolvedValue(overview as never);
    vi.spyOn(gatewaysApi, 'getAll').mockImplementation(async () => plantOf[useNavigationStore.getState().selectedOrgId ?? 0] ?? []);
    vi.spyOn(sitesApi, 'getAll').mockResolvedValue([]);
    vi.spyOn(modulesApi, 'forOrg').mockRejectedValue(new Error('offline'));
});
afterEach(() => {
    vi.restoreAllMocks();
    useAuthStore.setState({ token: null, user: null });
});

describe('dashboard', () => {
    it('shows the getting-started banner for the selected organization only', async () => {
        useNavigationStore.setState({ selectedOrgId: 1 });
        renderDashboard();
        await screen.findByText('Allarmi critici attivi');
        await waitFor(() => expect(gatewaysApi.getAll).toHaveBeenCalled());
        expect(screen.queryByTestId('onboarding-banner')).toBeNull();

        // The admin switches to the empty organization: the banner appears…
        act(() => useNavigationStore.setState({ selectedOrgId: 2 }));
        expect(await screen.findByTestId('onboarding-banner')).toBeTruthy();
        // …and goes away again on the organization that has a plant.
        act(() => useNavigationStore.setState({ selectedOrgId: 1 }));
        await waitFor(() => expect(screen.queryByTestId('onboarding-banner')).toBeNull());
    });

    it('says the server\'s KPI labels and activity in the user\'s language', async () => {
        useNavigationStore.setState({ selectedOrgId: 1 });
        await i18n.changeLanguage('en');
        renderDashboard();
        expect(await screen.findByText('Active critical alarms')).toBeTruthy();
        expect(screen.getByText('PLC writes (24h)')).toBeTruthy();
        expect(screen.getByText('PLC write')).toBeTruthy();
        expect(screen.queryByText('Critical attivi')).toBeNull();
        expect(screen.queryByText('Write PLC')).toBeNull();
    });
});
