import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import i18n from '@/i18n';
import { oeeApi, type OEEAlertRule, type OEEHistoryRow, type OEELossTree, type OEEProfile, type OEEReliability } from '@/api/dashboard';
import { useAuthStore } from '@/stores/useAuthStore';
import OEEProfilesPage from './OEEProfilesPage';

vi.mock('@/api/dashboard', async (original) => ({
    ...await original<object>(),
    oeeApi: Object.fromEntries(['listProfiles', 'updateProfile', 'testTag', 'recompute', 'historyV2', 'byShift', 'lossTree', 'reliability', 'listAlertRules', 'createAlertRule', 'hierarchy', 'exportCSV'].map((k) => [k, vi.fn()])),
}));
vi.mock('@/api/areas', () => ({ areasApi: { getAll: vi.fn().mockResolvedValue([{ id: 7, name: 'Reparto' }]) } }));
vi.mock('@/api/tags', async (original) => ({ ...await original<object>(), tagsApi: { getAllWithHierarchy: vi.fn().mockResolvedValue([
    { id: 11, code: '40001', alias: 'stato', data_type: 'INT', gateway_id: 1, gateway_name: 'plc1', area_id: 7, area_name: 'Reparto', site_name: 'Sede' },
    { id: 12, code: '40002', alias: 'pezzi', data_type: 'DINT', gateway_id: 1, gateway_name: 'plc1', area_id: 7, area_name: 'Reparto', site_name: 'Sede' },
    { id: 13, code: '40003', alias: 'giri', data_type: 'REAL', gateway_id: 1, gateway_name: 'plc1', area_id: 7, area_name: 'Reparto', site_name: 'Sede' },
]) } }));
vi.mock('@/api/modules', async (original) => ({ ...await original<object>(), modulesApi: { catalog: vi.fn().mockResolvedValue({ modules: [], packs: [] }) } }));
vi.mock('@/lib/confirm', async (original) => ({ ...await original<object>(), confirmAction: vi.fn().mockResolvedValue(true) }));
// The menus measure their button.
vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
const api = vi.mocked(oeeApi);

const line = (o: Partial<OEEProfile> = {}): OEEProfile => ({
    id: 4, org_id: 2, name: 'Linea 1', area_id: 7, area_name: 'Reparto', run_time_tag_id: 11, produced_tag_id: 12, run_from: 1, run_to: 2,
    target_pieces_per_hour: 120, window_minutes: 480, target_oee: 77.5, display_order: 0, enabled: true, respect_shifts: true, respect_maintenance: true, availability_mode: 'values', ...o,
} as OEEProfile);
const row = (o: Partial<OEEHistoryRow> = {}) => ({
    bucket_start: '2026-06-01T04:00:00Z', bucket_end: '2026-06-01T12:00:00Z', bucket_size: 'shift', date: '2026-06-01', shift_id: 1, shift_name: 'Mattina',
    oee: 60, availability: 80, performance: 75, quality: null, planned_min: 480, known_min: 480, run_min: 384, downtime_min: 96, coverage: 100, pieces_produced: null, pieces_good: null, notes: [], ...o,
} as OEEHistoryRow);

async function open(tab = '', role = 'admin') {
    useAuthStore.setState({ user: { id: 1, username: 'x', role } as never });
    render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <MemoryRouter initialEntries={[`/settings/modules/oee-profiles${tab && `?tab=${tab}`}`]}><OEEProfilesPage /></MemoryRouter>
        </QueryClientProvider>,
    );
    await waitFor(() => expect(api.listProfiles).toHaveBeenCalled());
}
/** The table of the page: what a phone shows instead is in the document too. */
const table = async () => within(await screen.findByRole('table'));

beforeEach(async () => {
    await i18n.changeLanguage('it');
    Object.values(api).forEach((f) => f.mockReset());
    api.listProfiles.mockResolvedValue([line(), line({ id: 5, name: 'Linea 2', run_time_tag_id: undefined, produced_tag_id: undefined, target_pieces_per_hour: 0, availability_mode: 'alarms', enabled: false })]);
    api.updateProfile.mockResolvedValue(line());
    api.recompute.mockResolvedValue({ tz: 'Europe/Rome', from: '', to: '', rows: 1 });
});

describe('the lines', () => {
    it('says what each is measured with', async () => {
        await open();
        const [, one, two] = (await table()).getAllByRole('row').map((r) => r.textContent);
        expect(one).toContain('Tag di marcia, pezzi prodotti');
        expect(one).toContain('77,5%');
        expect(two).toContain('Stima dagli allarmi critici');
        expect(two).toContain('Spenta');
    });

    it('writes a window of an hour and a half in the language', async () => {
        api.listProfiles.mockResolvedValue([line({ window_minutes: 90 }), line({ id: 5, window_minutes: 60 })]);
        await open();
        const [, one, two] = (await table()).getAllByRole('row').map((r) => r.textContent);
        expect(one).toContain('Ultime 1,5 ore');
        expect(two).toContain('Ultima ora');
    });

    it('goes to the first field that is wrong, and marks them', async () => {
        await open();
        await table();
        fireEvent.click(screen.getByRole('button', { name: 'Nuova linea' }));
        const dialog = within(await screen.findByRole('dialog'));
        const [name, rate, target] = ['Nome', 'Cadenza massima', 'Obiettivo (%)'].map((l) => dialog.getByLabelText(l));
        fireEvent.change(rate, { target: { value: 'tanti' } });
        fireEvent.change(target, { target: { value: '120' } });
        fireEvent.click(dialog.getByRole('button', { name: 'Crea linea' }));
        expect(document.activeElement).toBe(name);
        expect([name, rate, target].map((x) => x.getAttribute('aria-invalid'))).toEqual(['true', 'true', 'true']);
        fireEvent.change(name, { target: { value: 'Linea 3' } });
        fireEvent.click(dialog.getByRole('button', { name: 'Crea linea' }));
        expect(document.activeElement).toBe(rate);
    });

    it('stays on the tag once the one offered is taken', async () => {
        api.testTag.mockResolvedValue({ warnings: [], coverage: 100 } as never);
        await open();
        await table();
        const user = userEvent.setup();
        await user.click(screen.getByRole('button', { name: 'Nuova linea' }));
        const dialog = within(await screen.findByRole('dialog'));
        await user.click((await dialog.findAllByRole('button', { name: 'Usa questo tag' }))[0]);
        const tag = dialog.getByLabelText<HTMLSelectElement>('Contatore dei pezzi prodotti');
        expect(tag.value).toBe('12');
        expect(document.activeElement).toBe(tag);
    });

    it('turns one off and leaves the rest as it was', async () => {
        await open();
        const user = userEvent.setup();
        await user.click(within((await table()).getAllByRole('row')[1]).getByRole('button'));
        await user.click(await screen.findByRole('menuitem', { name: 'Spegni' }));
        await waitFor(() => expect(api.updateProfile).toHaveBeenCalledWith(4, expect.objectContaining({ enabled: false, run_from: 1, run_to: 2, target_oee: 77.5, availability_mode: 'values' })));
    });

    it('forgets the values one tag runs at when another is chosen', async () => {
        api.testTag.mockResolvedValue({ warnings: [], coverage: 100, run_percent: 50 } as never);
        await open();
        const user = userEvent.setup();
        await user.click(within((await table()).getAllByRole('row')[1]).getByRole('button'));
        await user.click(await screen.findByRole('menuitem', { name: 'Modifica' }));
        const dialog = within(await screen.findByRole('dialog'));
        expect(await dialog.findAllByText(/in marcia 50% del tempo/)).toBeTruthy();
        fireEvent.change(dialog.getByLabelText('Tag di marcia'), { target: { value: '13' } });
        fireEvent.click(dialog.getByRole('button', { name: 'Salva modifiche' }));
        await waitFor(() => expect(api.updateProfile).toHaveBeenCalledWith(4, expect.objectContaining({ run_time_tag_id: 13, run_from: null, run_to: null })));
    });

    it('works the last 90 days out again, a month at a time', async () => {
        await open();
        await table();
        const user = userEvent.setup();
        await user.click(screen.getByRole('button', { name: 'Altre azioni' }));
        await user.click(await screen.findByRole('menuitem', { name: 'Ricalcola i giorni passati' }));
        await waitFor(() => expect(api.recompute.mock.calls.map(([p]) => p)).toEqual([
            { from: 'today-89d', to: 'today-59d' }, { from: 'today-59d', to: 'today-29d' }, { from: 'today-29d', to: undefined },
        ]));
    });

    it('offers no change to who may only read', async () => {
        await open('', 'viewer');
        expect((await table()).queryAllByRole('button')).toEqual([]);
        expect(screen.queryByRole('button', { name: 'Nuova linea' })).toBeNull();
    });
});

describe('the shifts', () => {
    it('has a day a row, and says why there is no figure', async () => {
        api.byShift.mockResolvedValue({ tz: 'Europe/Rome', from: '2026-06-01T00:00:00+02:00', to: '2026-06-02T00:00:00+02:00', rows: [
            row({ coverage: 80 }), row({ shift_id: 2, shift_name: 'Notte', oee: null, availability: null, performance: null, planned_min: 0, known_min: 0, coverage: null }),
        ] });
        await open('shifts');
        const t = await table();
        expect(t.getAllByRole('columnheader').map((x) => x.textContent)).toEqual(['Giorno', 'Mattina', 'Notte']);
        const cells = t.getAllByRole('cell').map((x) => x.textContent);
        expect(cells[1]).toContain('Disponibilità 80%, Prestazioni 75%');
        expect(cells[1]).toContain('Dati noti: 80% del tempo');
        expect(cells[2]).toBe('Fuori turno');
    });
});

describe('the losses', () => {
    const reliability = (o: Partial<OEEReliability> = {}) => ({ profile_id: 4, tz: 'Europe/Rome', from: '', to: '', breakdown_count: 0, total_run_min: 600, total_repair_min: 0, mtbf_minutes: null, mttr_minutes: null, coverage: 100, ...o } as OEEReliability);
    const tree = (minutes: Record<string, number>) => {
        const total = Object.values(minutes).reduce((a, b) => a + b, 0);
        return { tz: 'Europe/Rome', from: '', to: '', total_minutes: total, categories: Object.entries(minutes).map(([code, m], i) => ({
            category_id: i + 1, code, pillar: 'availability', display_label: code, events_count: 2, total_minutes: m, percent_of_total: total ? m / total * 100 : 0,
        })) } as unknown as OEELossTree;
    };

    it('lists the causes that took time, with the running sum', async () => {
        api.lossTree.mockResolvedValue(tree({ breakdown: 90, setup: 30, startup_defect: 0 }));
        api.reliability.mockResolvedValue(reliability({ breakdown_count: 2, mtbf_minutes: 300, mttr_minutes: 45 }));
        await open('losses');
        const rows = (await table()).getAllByRole('row').slice(1).map((r) => within(r).getAllByRole('cell').map((c) => c.textContent));
        expect(rows.map((r) => [r[0], r[2], ...r.slice(-2)])).toEqual([['Guasti', '2', '75%', '75%'], ['Attrezzaggio e cambio formato', '2', '25%', '100%']]);
        // One line at a time: the first one until another is chosen.
        expect(api.lossTree.mock.calls[0][0]).toMatchObject({ profile_id: 4 });
    });

    it('has no time between breakdowns when there were none', async () => {
        api.lossTree.mockResolvedValue(tree({ breakdown: 0 }));
        api.reliability.mockResolvedValue(reliability());
        await open('losses');
        expect(await screen.findByText('Nessuna perdita registrata in questo periodo')).toBeTruthy();
        expect(screen.getByText('Nessun guasto')).toBeTruthy();
        expect(screen.queryByRole('table')).toBeNull();
    });
});

describe('the alerts', () => {
    const rule = (o: Partial<OEEAlertRule> = {}) => ({ id: 1, profile_id: 4, name: 'Sotto obiettivo', metric: 'oee', op: '<', threshold: 70, sustained_minutes: 120, severity: 'critical', enabled: true, ...o } as OEEAlertRule);

    it('lists them for everyone, with no button for who may only read', async () => {
        api.listAlertRules.mockResolvedValue([rule()]);
        await open('alerts', 'viewer');
        const t = await table();
        expect(t.getAllByRole('cell').map((c) => c.textContent)).toContain('OEE sotto 70% per 2 ore di fila');
        expect(screen.queryByRole('button', { name: 'Nuovo avviso' })).toBeNull();
    });

    it('is not saved without a name or with a limit that is no figure', async () => {
        api.listAlertRules.mockResolvedValue([]);
        api.createAlertRule.mockResolvedValue(rule());
        await open('alerts');
        fireEvent.click((await screen.findAllByRole('button', { name: 'Nuovo avviso' }))[0]);
        const dialog = within(await screen.findByRole('dialog'));
        fireEvent.change(dialog.getByLabelText('Soglia (%)'), { target: { value: 'poco' } });
        fireEvent.click(dialog.getByRole('button', { name: 'Crea avviso' }));
        expect((await dialog.findAllByRole('alert')).length).toBe(2);
        expect(document.activeElement).toBe(dialog.getByLabelText('Nome'));
        expect(api.createAlertRule).not.toHaveBeenCalled();
        fireEvent.change(dialog.getByLabelText('Nome'), { target: { value: 'Prova' } });
        fireEvent.change(dialog.getByLabelText('Soglia (%)'), { target: { value: '62,5' } });
        fireEvent.click(dialog.getByRole('button', { name: 'Crea avviso' }));
        await waitFor(() => expect(api.createAlertRule).toHaveBeenCalledWith(expect.objectContaining({ name: 'Prova', threshold: 62.5, sustained_minutes: 60 })));
    });
});
