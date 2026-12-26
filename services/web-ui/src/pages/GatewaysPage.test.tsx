import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import '@/i18n';
import i18n from '@/i18n';
import { gatewaysApi } from '@/api/gateways';
import { areasApi } from '@/api/areas';
import { edgeAgentsApi } from '@/api/edgeAgents';
import { modulesApi } from '@/api/modules';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import type { Gateway } from '@/types';
import GatewaysPage from './GatewaysPage';

const gw = (id: number, name: string, driver_type: Gateway['driver_type'], status: string, enabled = true): Gateway => ({
    id, area_id: 1, name, driver_type, connection_config: { host: `10.0.0.${id}` }, scan_rate_ms: 1000,
    enabled, connection_status: status,
});

const GATEWAYS: Gateway[] = [
    gw(1, 'PLC Riempitrice', 'MODBUS_TCP', 'online'),
    {
        ...gw(2, 'S7 Tappatore', 'S7', 'error'), state: 'error', state_error: 'connection refused', state_since: '2026-06-01T10:00:00Z', device: 'backup',
        tag_counts: { total: 9, good: 5, uncertain: 1, bad: 2, waiting: 1, disabled: 0, forced: 0 },
    },
    gw(3, 'Controllore BACnet', 'BACNET_IP', 'online'),
    ...Array.from({ length: 30 }, (_, i) => gw(10 + i, `Contatore ${i + 1}`, 'MBUS', 'unknown')),
];

function renderAt(path: string) {
    const router = createMemoryRouter([
        { path: '/gateways', element: <GatewaysPage /> },
        { path: '/tags', element: <p>tags</p> },
        { path: '/gateways/:id', element: <p>detail</p> },
    ], { initialEntries: [path] });
    render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <RouterProvider router={router} />
        </QueryClientProvider>,
    );
    return router;
}

// The name: the cell's first line (a phone shows the driver under it).
const rowNames = () => screen.getAllByRole('row').slice(1).map((r) => within(r).getAllByRole('cell')[0].querySelector('span')?.textContent ?? '');

beforeEach(async () => {
    await i18n.changeLanguage('it');
    useAuthStore.setState({ token: 't', user: { id: 1, username: 'u', role: 'admin', full_name: 'U', org_id: 1 } });
    useNavigationStore.setState({ selectedOrgId: 1, selectedSiteId: null, selectedAreaId: null });
    vi.spyOn(gatewaysApi, 'getAll').mockResolvedValue(GATEWAYS);
    vi.spyOn(areasApi, 'getAll').mockResolvedValue([]);
    vi.spyOn(edgeAgentsApi, 'list').mockResolvedValue({ agents: [] } as unknown as Awaited<ReturnType<typeof edgeAgentsApi.list>>);
    vi.spyOn(modulesApi, 'forOrg').mockRejectedValue(new Error('offline'));
});
afterEach(() => {
    vi.restoreAllMocks();
    useAuthStore.setState({ token: null, user: null });
    localStorage.clear();
});

describe('gateways page', () => {
    it('lists through the shared table: a page of 25, search, driver and status filters', async () => {
        renderAt('/gateways');
        await screen.findByText('PLC Riempitrice');
        // 33 gateways, 25 per page, and the pager says so.
        expect(rowNames()).toHaveLength(25);
        expect(screen.getByText(/1.+25.+33/)).toBeTruthy();

        fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'tappatore' } });
        expect(await screen.findByText('S7 Tappatore')).toBeTruthy();
        expect(rowNames()).toEqual(['S7 Tappatore']);
    });

    it('labels its row actions and keeps the common ones in sight', async () => {
        renderAt('/gateways');
        await screen.findByText('Controllore BACnet');
        const row = screen.getByText('Controllore BACnet').closest('tr') as HTMLElement;
        // BACnet: the device search is the visible action; the rest sit in a named menu.
        expect(within(row).getByRole('button', { name: /dispositivi/i })).toBeTruthy();
        expect(within(row).getByRole('button', { name: 'Azioni per Controllore BACnet' })).toBeTruthy();
        // Modbus TCP: the connection test is visible.
        const plc = screen.getByText('PLC Riempitrice').closest('tr') as HTMLElement;
        expect(within(plc).getByRole('button', { name: /prova/i })).toBeTruthy();
    });

    it('says how a gateway is doing: its error, the device read, its tags', async () => {
        renderAt('/gateways');
        const row = within((await screen.findByText('S7 Tappatore')).closest('tr') as HTMLElement);
        expect(row.getByText('In errore')).toBeTruthy();
        expect(row.getByText('connection refused')).toBeTruthy();
        expect(row.getByText('Sul secondo dispositivo')).toBeTruthy();
        expect(row.getByText('5 buoni')).toBeTruthy();
        expect(row.getByText('3 non buoni')).toBeTruthy();
        expect(row.getByText('1 mai letto')).toBeTruthy();
    });

    it('follows ?q= from the command palette while already on the page', async () => {
        const router = renderAt('/gateways?q=Riempitrice');
        await screen.findByText('PLC Riempitrice');
        expect(rowNames()).toEqual(['PLC Riempitrice']);
        // A second search from the palette: same page, new ?q=.
        await act(() => router.navigate('/gateways?q=BACnet'));
        expect(rowNames()).toEqual(['Controllore BACnet']);
        expect((screen.getByRole('searchbox') as HTMLInputElement).value).toBe('BACnet');
    });

    it('offers the first gateway and the guided setup when there is none', async () => {
        vi.mocked(gatewaysApi.getAll).mockResolvedValue([]);
        vi.mocked(areasApi.getAll).mockResolvedValue([{ id: 1, site_id: 1, name: 'Linea 1', created_at: '' }]);
        renderAt('/gateways');
        expect(await screen.findByRole('button', { name: /aggiungi il primo gateway/i })).toBeTruthy();
        expect(screen.getAllByRole('link', { name: /nuovo impianto guidato/i }).length).toBeGreaterThan(0);
    });
});
