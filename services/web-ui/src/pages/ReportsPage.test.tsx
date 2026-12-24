import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import api from '@/api/client';
import { securityApi } from '@/api/security';
import { tagsApi } from '@/api/tags';
import i18n from '@/i18n';
import { saveBlob } from '@/lib/download';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import ReportsPage from './ReportsPage';

vi.mock('@/api/client', () => ({ default: { get: vi.fn() } }));
vi.mock('@/api/tags', () => ({ tagsApi: { getAllWithHierarchy: vi.fn() } }));
vi.mock('@/api/security', () => ({ securityApi: { overview: vi.fn(), events: vi.fn(), compliance: vi.fn() } }));
vi.mock('@/api/organizations', () => ({ organizationsApi: { getAll: vi.fn().mockResolvedValue([{ id: 2, name: 'x', timezone: 'Europe/Rome' }]) } }));
vi.mock('@/lib/download', () => ({ saveBlob: vi.fn() }));
vi.mock('@/components/reports/ScheduledReportsPanel', () => ({ default: () => null }));
vi.mock('@/components/trend/ExportDialog', () => ({ ExportDialog: ({ tags, period }: { tags: { name: string }[]; period: { start: number; end: number } }) =>
    <p>{`file di ${tags.map((x) => x.name).join()}, ${(period.end - period.start) / 3600e3} ore`}</p> }));

vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });

const get = vi.mocked(api.get);

function open(user: object) {
    useAuthStore.setState({ user: { id: 1, username: 'x', ...user } as never });
    useNavigationStore.setState({ selectedOrgId: 2 });
    render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <MemoryRouter><ReportsPage /></MemoryRouter>
        </QueryClientProvider>,
    );
}
const card = (title: string) => within(screen.getByRole('heading', { name: title }).closest('.rounded-lg') as HTMLElement);

describe('the reports page', () => {
    beforeEach(async () => {
        await i18n.changeLanguage('it');
        localStorage.clear();
        vi.useFakeTimers({ now: Date.parse('2026-12-31T23:30:00Z'), toFake: ['Date'] });
        get.mockReset().mockResolvedValue({ data: new Blob(['x']) });
        vi.mocked(saveBlob).mockReset();
        vi.mocked(tagsApi.getAllWithHierarchy).mockReset().mockResolvedValue([{ id: 1, code: '40001', alias: 'forno', data_type: 'REAL', historize: true, gateway_id: 1 }] as never);
    });
    afterEach(() => vi.useRealTimers());

    it('exports the history of the tags looked at before, or of others', async () => {
        localStorage.setItem('openedge.history.view.2', 'tags=1&range=7d');
        open({ role: 'viewer', permissions: { can_export_data: true } });
        fireEvent.click(await screen.findByRole('button', { name: 'Esporta 1 tag' }));
        expect(screen.getByText('file di forno, 24 ore')).toBeTruthy();
        fireEvent.click(screen.getByRole('button', { name: 'Togli forno' }));
        expect(screen.getByRole('button', { name: 'Scegli i tag' })).toBeTruthy();
    });

    it('asks for the alarms of the period and names the file after its days in the plant', async () => {
        open({ role: 'admin', org_id: 2 });
        await waitFor(() => expect(screen.getByText(/01\/01\/2027/)).toBeTruthy());
        fireEvent.click(card('Eventi di allarme').getByRole('button', { name: 'Scarica CSV' }));
        expect(await screen.findByText('Scaricato: allarmi-2026-12-31_2027-01-01.csv')).toBeTruthy();
        expect(get.mock.calls[0]).toEqual(['/reports/alarms.csv', expect.objectContaining({
            params: { start: '2026-12-30T23:30:00.000Z', end: '2026-12-31T23:30:00.000Z' }, responseType: 'blob',
        })]);
        // Not the audit log of everyone: that is for who runs the installation.
        expect(screen.queryByRole('heading', { name: 'Log di audit' })).toBeNull();
    });

    it('says why a file did not come, beside its button', async () => {
        open({ role: 'admin', org_id: 2 });
        get.mockRejectedValueOnce(new Error('il server è occupato'));
        fireEvent.click(card('Eventi di allarme').getByRole('button', { name: 'Scarica CSV' }));
        expect(await card('Eventi di allarme').findByText('Il file non è arrivato: il server è occupato')).toBeTruthy();
        expect(saveBlob).not.toHaveBeenCalled();
        fireEvent.click(card('Eventi di allarme').getByRole('button', { name: 'Scarica CSV' }));
        await waitFor(() => expect(saveBlob).toHaveBeenCalled());
    });

    it('stops a file that takes too long, without an error', async () => {
        open({ role: 'admin', org_id: 2 });
        get.mockImplementationOnce((_, o) => new Promise((_done, fail) => o?.signal?.addEventListener?.('abort', () => fail(new Error('canceled')))));
        fireEvent.click(card('Eventi di allarme').getByRole('button', { name: 'Scarica CSV' }));
        fireEvent.click(await screen.findByRole('button', { name: 'Annulla' }));
        expect(await card('Eventi di allarme').findByRole('button', { name: 'Scarica CSV' })).toBeTruthy();
        expect(screen.queryByText(/non è arrivato/)).toBeNull();
        expect(saveBlob).not.toHaveBeenCalled();
    });

    it('does not ask for more days of alarms than the server gives', async () => {
        open({ role: 'admin', org_id: 2 });
        fireEvent.click(await screen.findByRole('button', { name: /Ultime 24 ore/ }));
        fireEvent.click(await screen.findByRole('button', { name: 'Ultimo anno' }));
        expect(card('Eventi di allarme').getByRole('button', { name: 'Scarica CSV' })).toHaveProperty('disabled', true);
        expect(card('Eventi di allarme').getByText(/al massimo di 90 giorni/)).toBeTruthy();
    });

    it('offers the month that has just ended in the plant', async () => {
        open({ role: 'viewer', permissions: {} });
        await waitFor(() => expect(screen.getByRole('combobox', { name: 'Mese' })).toHaveProperty('value', '2026-12'));
        expect(screen.getByRole('option', { name: 'gennaio 2027, fino a oggi' })).toBeTruthy();
        expect(screen.queryByRole('heading', { name: 'Eventi di allarme' })).toBeNull();
        fireEvent.click(screen.getByRole('button', { name: 'Scarica il rapporto' }));
        expect(await screen.findByText('Scaricato: rapporto-servizio-2026-12.html')).toBeTruthy();
    });

    it('makes the list of the security events', async () => {
        vi.mocked(securityApi.events).mockResolvedValue([{ id: 7, event_type: 'login_failed', severity: 'high', actor: 'anna', resource: null, created_at: '2026-12-31T23:10:00Z' }] as never);
        open({ role: 'admin', org_id: 2 });
        await waitFor(() => expect(screen.getByText(/01\/01\/2027/)).toBeTruthy());
        fireEvent.click(card('Eventi di sicurezza').getByRole('button', { name: 'Scarica CSV' }));
        expect(await screen.findByText('Scaricato: security-events-2027-01-01.csv')).toBeTruthy();
    });
});
