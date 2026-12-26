import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import '@/i18n';
import i18n from '@/i18n';
import { tagsApi } from '@/api/tags';
import { gatewaysApi } from '@/api/gateways';
import { historyApi } from '@/api/history';
import { alarmsApi } from '@/api/alarms';
import { modulesApi } from '@/api/modules';
import * as confirm from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import type { Gateway, Tag } from '@/types';
import TagsPage from './TagsPage';

// No socket in a test: the live values are the ones read at load.
vi.mock('@/hooks/useRealtime', () => ({ useRealtime: () => ({ values: new Map(), connected: true }) }));

const tag = (id: number, alias: string, gateway_id = 1): Tag => ({
    id, gateway_id, code: `4000${id}`, alias, data_type: 'REAL', historize: true,
} as Tag);
const TAGS = [tag(1, 'temperatura_cella_1'), tag(2, 'temperatura_cella_2'), tag(3, 'pressione_aria'), tag(4, 'potenza_attiva', 2)];
const GATEWAYS = [
    { id: 1, area_id: 1, name: 'Gateway celle', driver_type: 'MODBUS_TCP', connection_config: {}, scan_rate_ms: 1000, enabled: true },
    { id: 2, area_id: 1, name: 'Centrale', driver_type: 'S7', connection_config: {}, scan_rate_ms: 1000, enabled: true },
] as Gateway[];

function renderAt(path: string) {
    const router = createMemoryRouter([{ path: '/tags', element: <TagsPage /> }], { initialEntries: [path] });
    render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <RouterProvider router={router} />
        </QueryClientProvider>,
    );
    return router;
}

// The desktop table's tag names (the phone cards repeat them, hidden by CSS only).
const tableNames = () => {
    const table = screen.getByRole('table');
    return within(table).queryAllByRole('row').slice(1)
        .map((r) => r.querySelector('td:nth-child(2) .font-medium')?.textContent ?? '');
};

beforeEach(async () => {
    await i18n.changeLanguage('it');
    useAuthStore.setState({ token: 't', user: { id: 1, username: 'u', role: 'admin', full_name: 'U', org_id: 1 } });
    useNavigationStore.setState({ selectedOrgId: 1, selectedSiteId: null, selectedAreaId: null });
    vi.spyOn(tagsApi, 'getAllTags').mockResolvedValue(TAGS);
    vi.spyOn(tagsApi, 'getShadowBatch').mockResolvedValue([]);
    vi.spyOn(gatewaysApi, 'getAll').mockResolvedValue(GATEWAYS);
    vi.spyOn(alarmsApi, 'getActiveAlarms').mockResolvedValue([]);
    vi.spyOn(alarmsApi, 'getAllAlarmCounts').mockResolvedValue({});
    vi.spyOn(modulesApi, 'forOrg').mockRejectedValue(new Error('offline'));
    vi.spyOn(historyApi.storage, 'list').mockRejectedValue(new Error('offline'));
});
afterEach(() => {
    vi.restoreAllMocks();
    useAuthStore.setState({ token: null, user: null });
    localStorage.clear();
});

describe('tags page', () => {
    it('refilters when the command palette opens /tags?q= again while on the page', async () => {
        const router = renderAt('/tags?q=cella_1');
        await waitFor(() => expect(tableNames()).toEqual(['temperatura_cella_1']));
        await act(() => router.navigate('/tags?q=pressione'));
        await waitFor(() => expect(tableNames()).toEqual(['pressione_aria']));
        // The same search again (a new location, the same URL) after typing something else.
        fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'potenza' } });
        await waitFor(() => expect(tableNames()).toEqual(['potenza_attiva']));
        await act(() => router.navigate('/tags?q=pressione'));
        await waitFor(() => expect(tableNames()).toEqual(['pressione_aria']));
    });

    it('filters by gateway through the shared toolbar', async () => {
        vi.spyOn(tagsApi, 'getAll').mockResolvedValue([TAGS[3]]);
        vi.spyOn(alarmsApi, 'getGatewayAlarmCounts').mockResolvedValue({});
        renderAt('/tags?gateway_id=2');
        await waitFor(() => expect(tableNames()).toEqual(['potenza_attiva']));
    });

    it('selects rows and deletes them in bulk, after asking', async () => {
        const remove = vi.spyOn(tagsApi, 'delete').mockResolvedValue(undefined as never);
        vi.spyOn(confirm, 'confirmAction').mockResolvedValue(true);
        renderAt('/tags');
        await waitFor(() => expect(tableNames()).toHaveLength(4));
        const table = screen.getByRole('table');
        fireEvent.click(within(table).getByRole('checkbox', { name: 'Seleziona temperatura_cella_1' }));
        fireEvent.click(within(table).getByRole('checkbox', { name: 'Seleziona pressione_aria' }));
        const bulk = screen.getByRole('region', { name: 'Azioni sui tag selezionati' });
        expect(within(bulk).getByText(/2/)).toBeTruthy();
        fireEvent.click(within(bulk).getByRole('button', { name: /elimina/i }));
        await waitFor(() => expect(remove).toHaveBeenCalledTimes(2));
        expect(remove.mock.calls.map((c) => c[0]).sort()).toEqual([1, 3]);
    });

    it('names each row\'s actions and keeps the history in sight', async () => {
        renderAt('/tags');
        await waitFor(() => expect(tableNames()).toHaveLength(4));
        const row = within(screen.getByRole('table')).getByText('pressione_aria').closest('tr') as HTMLElement;
        expect(within(row).getByRole('button', { name: /storico/i })).toBeTruthy();
        expect(within(row).getByRole('button', { name: 'Azioni per pressione_aria' })).toBeTruthy();
    });

    it('says that a tag was never read instead of calling it good', async () => {
        vi.spyOn(tagsApi, 'getShadowBatch').mockResolvedValue([
            { tag_id: 1, value: 4.2, quality: 0, ts: Date.now(), source: 'plc' },
            { tag_id: 3, value: null as never, quality: 0, ts: 0, source: '' },
        ]);
        renderAt('/tags');
        await waitFor(() => expect(tableNames()).toHaveLength(4));
        const row = (name: string) => within(within(screen.getByRole('table')).getByText(name).closest('tr') as HTMLElement);
        await waitFor(() => expect(row('temperatura_cella_1').getByText('OK')).toBeTruthy());
        expect(row('pressione_aria').getByText('Nessun dato')).toBeTruthy();
    });
});
