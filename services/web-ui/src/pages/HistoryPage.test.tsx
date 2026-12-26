import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { MemoryRouter, useLocation } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { auditApi } from '@/api/audit';
import { historyApi, type HistoryAnswer, type HistoryReport } from '@/api/history';
import { tagsApi } from '@/api/tags';
import i18n from '@/i18n';
import { saveBlob } from '@/lib/download';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import HistoryPage from './HistoryPage';

vi.mock('@/api/history', async (original) => ({
    ...await original<object>(),
    historyApi: { query: vi.fn(), analysis: vi.fn(), range: vi.fn(), events: vi.fn(), export: vi.fn() },
}));
vi.mock('@/api/audit', () => ({ auditApi: { getLogs: vi.fn() } }));
vi.mock('@/api/tags', () => ({ tagsApi: { getAllWithHierarchy: vi.fn() } }));
vi.mock('@/api/organizations', () => ({ organizationsApi: { getAll: vi.fn().mockResolvedValue([{ id: 2, name: 'x', timezone: 'Europe/Rome' }]) } }));
vi.mock('@/lib/download', () => ({ saveBlob: vi.fn() }));

const at = Date.parse('2026-12-24T09:00:00Z');
const place = { gateway_id: 1, gateway_name: 'plc1', area_name: 'Reparto', site_name: 'Sede', historize: true };
const listed = [
    { ...place, id: 1, code: '40001', alias: 'forno', data_type: 'REAL', eu_unit: '°C' },
    { ...place, id: 2, code: '40002', alias: 'pompa', data_type: 'BOOL' },
    { ...place, id: 3, code: '40003', alias: 'spento', data_type: 'REAL', historize: false },
];
const known = { code: '', path: 'Sede', decimals: 1, historize: true, source: 'raw' as const };
const report = {
    start: at - 86400e3, end: at, tz: 'Europe/Rome', interval: '1h', times: [], correlations: [],
    tags: [{ ...known, id: 1, name: 'forno', unit: '°C', data_type: 'REAL', line: 'linear', average: 60, min: 50, min_at: at - 3600e3, max: 70, max_at: at - 1800e3, percent_good: 100, readings: 1200, bad_readings: 0 }],
} as unknown as HistoryReport;
const readings = {
    start: at - 86400e3, end: at, tz: 'Europe/Rome', mode: 'raw',
    series: [{ ...known, tag_id: 1, id: 1, name: 'forno', unit: '°C', data_type: 'REAL', line: 'linear', times: [at - 60e3], columns: {}, values: [61.5], qualities: [0] }],
} as unknown as HistoryAnswer;

const textOf = (b: Blob) => new Promise((done) => {
    const r = new FileReader();
    r.onload = () => done(r.result);
    r.readAsText(b);
});

function Address() {
    const l = useLocation();
    return <output data-testid="address">{l.pathname + l.search}</output>;
}
function open(to = '/history', permissions: Record<string, boolean> = { can_export_data: true, can_view_audit: true }) {
    useAuthStore.setState({ user: { id: 1, username: 'x', role: 'viewer', permissions } as never });
    useNavigationStore.setState({ selectedOrgId: 2 });
    render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retryDelay: 0 } } })}>
            <MemoryRouter initialEntries={[to]}><HistoryPage /><Address /></MemoryRouter>
        </QueryClientProvider>,
    );
}

describe('the history page', () => {
    beforeEach(async () => {
        await i18n.changeLanguage('it');
        localStorage.clear();
        vi.mocked(tagsApi.getAllWithHierarchy).mockReset().mockResolvedValue(listed as never);
        vi.mocked(historyApi.analysis).mockReset().mockResolvedValue(report);
        vi.mocked(historyApi.query).mockReset().mockResolvedValue(readings);
        vi.mocked(historyApi.range).mockReset().mockResolvedValue({ first: null, last: null, tags: [] });
        vi.mocked(historyApi.events).mockReset().mockResolvedValue([]);
        vi.mocked(auditApi.getLogs).mockReset().mockResolvedValue([]);
        vi.mocked(saveBlob).mockReset();
    });

    it('begins with the choice of the tags, and keeps it in the address', async () => {
        open();
        fireEvent.click(await screen.findByRole('button', { name: 'Scegli i tag' }));
        const dialog = await screen.findByRole('dialog');
        await within(dialog).findByText('forno');
        expect(within(dialog).getByText('non salvato')).toBeTruthy();
        fireEvent.change(within(dialog).getByRole('searchbox'), { target: { value: 'plc1 forn' } });
        await waitFor(() => expect(within(dialog).queryByText('pompa')).toBeNull());
        fireEvent.click(within(dialog).getByRole('checkbox'));
        expect(within(dialog).getByText('1 tag scelto')).toBeTruthy();
        fireEvent.click(within(dialog).getByRole('button', { name: 'Usa questi tag' }));

        expect(await screen.findByRole('heading', { name: 'In breve' })).toBeTruthy();
        expect(screen.getByTestId('address').textContent).toBe('/history?tags=1&range=24h');
        expect(await screen.findByText('60,0')).toBeTruthy();
        expect(screen.getByRole('link', { name: 'Apri nel Trend' }).getAttribute('href')).toBe('/trend?pens=1&range=24h');
        expect(screen.getByRole('link', { name: 'Tutte le statistiche' }).getAttribute('href')).toBe('/trend?pens=1&range=24h&tab=stats');
    });

    it('is as it was left the time before', async () => {
        localStorage.setItem('openedge.history.view.2', 'tags=1&range=7d');
        open();
        expect(await screen.findByRole('button', { name: 'Togli forno' })).toBeTruthy();
        expect(screen.getByRole('button', { name: /Ultimi 7 giorni/ })).toBeTruthy();
    });

    it('says when the tags of an address are not of this organization', async () => {
        open('/history?tags=99&range=24h');
        expect(await screen.findByText('I tag di questo indirizzo non ci sono')).toBeTruthy();
        expect(historyApi.analysis).not.toHaveBeenCalled();
    });

    it('has no export for who may not take the data out', async () => {
        open('/history?tags=1&range=24h', {});
        expect(await screen.findByRole('link', { name: 'Apri nel Trend' })).toBeTruthy();
        expect(screen.queryByRole('button', { name: 'Esporta' })).toBeNull();
        expect(screen.queryByRole('tab', { name: 'Attività degli utenti' })).toBeNull();
    });

    it('says why the statistics did not come, and asks again', async () => {
        vi.mocked(historyApi.analysis).mockRejectedValue(new Error('troppo lunga'));
        open('/history?tags=1&range=24h');
        const box = (await screen.findByText('troppo lunga')).closest('[role=alert]') as HTMLElement;
        vi.mocked(historyApi.analysis).mockResolvedValue(report);
        fireEvent.click(within(box).getByRole('button', { name: 'Riprova' }));
        expect(await screen.findByText('60,0')).toBeTruthy();
    });

    it('lists when a gateway was lost, for how long, and saves the list', async () => {
        const e = { type: 'connection', source: 'plc1', gateway_id: 1, message: '' };
        vi.mocked(historyApi.events).mockResolvedValue([
            { ...e, timestamp: at, status: 'offline' }, { ...e, timestamp: at + 125e3, status: 'online' }, { ...e, timestamp: at + 130e3, status: 'online' },
        ]);
        open('/history?tab=connections&from=2026-12-24T08:00:00Z&to=2026-12-24T10:02:05Z');
        const lost = (await screen.findByText('Non connesso')).closest('tr') as HTMLElement;
        expect(within(lost).getByText('2 min 5 s')).toBeTruthy();
        expect(lost.textContent).toContain('24/12/2026 10:00:00');
        const back = screen.getByText('Connesso').closest('tr') as HTMLElement;
        expect(within(back).getByText('almeno 1 h')).toBeTruthy();
        expect(screen.getAllByRole('row')).toHaveLength(3);

        fireEvent.click(screen.getByRole('button', { name: /Solo quando si è disconnesso/ }));
        expect(screen.getAllByRole('row')).toHaveLength(2);
        fireEvent.click(screen.getByRole('button', { name: 'Scarica CSV' }));
        const [file, name] = vi.mocked(saveBlob).mock.calls[0];
        expect(name).toMatch(/^connessioni-\d{4}-\d\d-\d\d\.csv$/);
        expect(await textOf(file)).toBe(
            '"Quando (Europe/Rome)";"Gateway";"Stato";"Durata"\r\n"24/12/2026 10:00:00";"plc1";"Non connesso";"2 min 5 s"\r\n');
    });

    it('lists what the users did, for who may see it', async () => {
        vi.mocked(auditApi.getLogs).mockResolvedValue([
            { id: 1, user_id: 1, username: 'anna', action: 'login', ip_address: '10.0.0.5', user_agent: '', details: null, success: false, created_at: new Date(at).toISOString() },
        ]);
        open('/history?tab=users&range=24h');
        const row = (await screen.findByText('anna')).closest('tr') as HTMLElement;
        expect(within(row).getByText('Accesso')).toBeTruthy();
        expect(within(row).getByText('Non riuscito')).toBeTruthy();
        fireEvent.change(screen.getByRole('combobox', { name: 'Azione' }), { target: { value: 'logout' } });
        await waitFor(() => expect(vi.mocked(auditApi.getLogs).mock.lastCall?.[0]).toMatchObject({ action: 'logout', limit: 500 }));
    });
});
