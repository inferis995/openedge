import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import i18n from '@/i18n';
import {
    resourcesApi, type Booking, type Connector, type Resource, type ResourceStatus, type SavedBooking, type Service,
} from '@/api/resources';
import { sitesApi } from '@/api/sites';
import { tagsApi } from '@/api/tags';
import * as confirm from '@/lib/confirm';
import ResourceBookingsPage from '@/pages/ResourceBookingsPage';
import ResourceChargesPage from '@/pages/ResourceChargesPage';
import ResourcesPage from '@/pages/ResourcesPage';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { BookingDialog } from './BookingDialog';
import { ConnectorDialog } from './ConnectorDialog';
import { ConnectorsSection } from './ConnectorsSection';
import { OverrideDialog } from './OverrideDialog';
import { ResourceDialog } from './ResourceDialog';
import { ServiceDialog } from './ServicesSection';
import { SettingsDialog } from './SettingsDialog';

function wrap(ui: React.ReactNode) {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    return render(<MemoryRouter><QueryClientProvider client={qc}>{ui}</QueryClientProvider></MemoryRouter>);
}
const nothing = () => {};
const inHours = (h: number) => new Date(Date.now() + h * 3600_000).toISOString();
const refusal = (error: string) => ({ isAxiosError: true, response: { status: 400, data: { error } } });
const login = (role: 'user' | 'admin', permissions = {}) => useAuthStore.setState({ user: { id: 3, username: 'carla', role, org_id: 1, permissions } as never });

const room: ResourceStatus = {
    id: 1, code: 'SALA-1', name: 'Sala grande', kind: 'sala', site_id: null, command_tag_id: 7, on_value: 1, off_value: 0, off_mode: 'write', lead_min: null, lag_min: null,
    power_kw: 4, fixed_start: '05:00', fixed_end: '23:00', fixed_days: [], avail_tag_id: null, services: [{ service_id: 3, code: 'POWER', name: 'Corrente', run_tag_id: null, power_tag_id: 9 }],
    mode: 'auto', mode_until: null, mode_by: '', state: 'off', state_changed_at: null, enabled: true, desired: 'off',
};
const power: Service = { id: 3, code: 'POWER', name: 'Corrente', rate_per_hour: 0, price_kwh: null, run_threshold_kw: 0.5 };
const booking = (id: number, title: string, more: Partial<Booking> = {}): Booking => ({
    id, external_id: `B-${id}`, title, resource: 'SALA-1', customer: 'Rossi', status: '', cancelled: false, start: inHours(-0.1), end: inHours(0.1),
    from: inHours(-0.1), to: inHours(0.1), source: 'manual', updated_at: inHours(-1), ...more,
});
const portal: Connector = {
    id: 5, name: 'Portale', kind: 'rest', enabled: true, has_secret: true, last_status: 'error: pull: the server answered 503', last_run_at: inHours(-1), mapping: { external_id: 'id' },
    config: { url: 'https://example.com/bookings', interval_min: 10, format: { time_layout: '', date_layout: '', start_values: null, end_values: null, cancel_values: null } },
};

const set = (label: string | RegExp, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const press = (name: string | RegExp) => fireEvent.click(screen.getByRole('button', { name }));
const menu = async (row: string, item: string) => {
    fireEvent.keyDown(await screen.findByRole('button', { name: `Azioni per ${row}` }), { key: 'Enter' });
    fireEvent.click(await screen.findByRole('menuitem', { name: item }));
};

beforeEach(async () => {
    // The radio buttons and the menus measure themselves, which jsdom has no way to.
    globalThis.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
    await i18n.changeLanguage('it');
    useNavigationStore.setState({ selectedOrgId: 1 });
    login('admin');
    vi.spyOn(resourcesApi, 'list').mockResolvedValue([room]);
    vi.spyOn(resourcesApi, 'actions').mockResolvedValue([]);
    vi.spyOn(resourcesApi, 'bookings').mockResolvedValue([]);
    vi.spyOn(resourcesApi, 'customers').mockResolvedValue([]);
    vi.spyOn(resourcesApi, 'services').mockResolvedValue([power]);
    vi.spyOn(resourcesApi, 'connectors').mockResolvedValue([portal]);
    vi.spyOn(resourcesApi, 'fields').mockResolvedValue(['external_id', 'title', 'resource', 'start', 'end', 'event', 'time', 'actual_start']);
    vi.spyOn(resourcesApi, 'plan').mockResolvedValue({ resource: room, bookings: [], windows: [], actions: [], before: '', desired: 'off' });
    vi.spyOn(resourcesApi, 'settings').mockResolvedValue({ timezone: 'Europe/Rome', lead_min: 30, lag_min: 5, default_min: 60, merge_gap_min: 15, price_kwh: 0.2, energy_tag_id: null, currency: 'EUR' });
    vi.spyOn(sitesApi, 'getByOrg').mockResolvedValue([]);
    vi.spyOn(tagsApi, 'getAllWithHierarchy').mockResolvedValue([]);
});
afterEach(() => { vi.restoreAllMocks(); useAuthStore.setState({ user: null }); useNavigationStore.setState({ selectedOrgId: null }); });

describe('the override', () => {
    it('proposes the other state for an hour, and sends its end', async () => {
        const mode = vi.spyOn(resourcesApi, 'setMode').mockResolvedValue(room);
        wrap(<OverrideDialog resource={{ ...room, state: 'on' }} onClose={nothing} />);
        expect(screen.getByRole('radio', { name: 'Spenta' }).getAttribute('aria-checked')).toBe('true');
        const end = new Date(Date.now() + 2 * 3600_000);
        end.setSeconds(0, 0);
        set('Data e ora della fine', new Date(end.getTime() - end.getTimezoneOffset() * 60_000).toISOString().slice(0, 16));
        press('Applica');
        await waitFor(() => expect(mode).toHaveBeenCalledWith(1, 'off', end.toISOString()));
    });

    it('needs no end to stay, or to go back to automatic', async () => {
        const mode = vi.spyOn(resourcesApi, 'setMode').mockResolvedValue(room);
        wrap(<OverrideDialog resource={room} onClose={nothing} />);
        fireEvent.click(screen.getByRole('radio', { name: /Senza scadenza/ }));
        press('Applica');
        await waitFor(() => expect(mode).toHaveBeenCalledWith(1, 'on', undefined));
        fireEvent.click(screen.getByRole('radio', { name: /Automatica/ }));
        expect(screen.queryByLabelText('Data e ora della fine')).toBeNull();
        press('Applica');
        await waitFor(() => expect(mode).toHaveBeenLastCalledWith(1, 'auto', undefined));
    });

    it('does not take an end already past', () => {
        wrap(<OverrideDialog resource={room} onClose={nothing} />);
        set('Data e ora della fine', '2020-01-01T10:00');
        expect(screen.getByText("L'ora di fine è già passata.")).toBeTruthy();
        expect(screen.getByRole<HTMLButtonElement>('button', { name: 'Applica' }).disabled).toBe(true);
    });
});

describe('a resource', () => {
    it('is saved with all it had and what was changed', async () => {
        const save = vi.spyOn(resourcesApi, 'save').mockResolvedValue(room as Resource);
        wrap(<ResourceDialog resource={room} onClose={nothing} />);
        set('Anticipo (minuti)', '45');
        press('Salva');
        await waitFor(() => expect(save).toHaveBeenCalled());
        expect(save.mock.calls[0]).toEqual([expect.objectContaining({
            code: 'SALA-1', command_tag_id: 7, lead_min: 45, lag_min: null, power_kw: 4, services: [{ service_id: 3, run_tag_id: null, power_tag_id: 9 }],
        }), 1]);
    });

    it('is compared on the days chosen, at least one', async () => {
        const save = vi.spyOn(resourcesApi, 'save').mockResolvedValue(room as Resource);
        wrap(<ResourceDialog resource={room} onClose={nothing} />);
        const days = within(screen.getByRole('group', { name: 'Giorni' })).getAllByRole('button');
        expect(days.map((d) => [d.textContent, d.getAttribute('aria-pressed')])).toEqual(['lun', 'mar', 'mer', 'gio', 'ven', 'sab', 'dom'].map((d) => [d, 'true']));
        fireEvent.click(days[5]);
        fireEvent.click(days[6]);
        press('Salva');
        await waitFor(() => expect(save).toHaveBeenCalledWith(expect.objectContaining({ fixed_days: [1, 2, 3, 4, 5] }), 1));
        days.slice(0, 5).forEach((d) => fireEvent.click(d));
        expect(screen.getByText('Scegli almeno un giorno.')).toBeTruthy();
    });

    it('that releases its point still has the value a hand puts it off with', async () => {
        const save = vi.spyOn(resourcesApi, 'save').mockResolvedValue(room as Resource);
        wrap(<ResourceDialog resource={{ ...room, off_mode: 'release' }} onClose={nothing} />);
        set('Valore di spento', '2');
        press('Salva');
        await waitFor(() => expect(save).toHaveBeenCalledWith(expect.objectContaining({ off_mode: 'release', off_value: 2 }), 1));
    });

    it('needs a code, and a tag for each service it offers', async () => {
        wrap(<ResourceDialog onClose={nothing} />);
        expect(screen.getByText('Manca il codice.')).toBeTruthy();
        set('Codice', 'LAB-A');
        fireEvent.click(await screen.findByRole('button', { name: 'Aggiungi servizio' }));
        expect(screen.getByText('Scegli il servizio in ogni riga.')).toBeTruthy();
        set('Servizio', '3');
        expect(screen.getByText('Ogni servizio ha bisogno di almeno un tag.')).toBeTruthy();
        press('Togli il servizio');
        expect(screen.getByRole<HTMLButtonElement>('button', { name: 'Salva' }).disabled).toBe(false);
    });

    it('keeps what was typed when the server refuses it', async () => {
        vi.spyOn(resourcesApi, 'save').mockRejectedValue(refusal('a resource with the code LAB-A exists already'));
        wrap(<ResourceDialog onClose={nothing} />);
        set('Codice', 'LAB-A');
        press('Salva');
        expect((await screen.findByRole('alert')).textContent).toContain('exists already');
        expect(screen.getByLabelText<HTMLInputElement>('Codice').value).toBe('LAB-A');
    });
});

describe('services and settings', () => {
    it('send no price for the organization\'s', async () => {
        const save = vi.spyOn(resourcesApi, 'saveService').mockResolvedValue(power);
        wrap(<ServiceDialog onClose={nothing} />);
        set('Codice', 'air');
        press('Salva');
        await waitFor(() => expect(save).toHaveBeenCalledWith({ code: 'AIR', name: '', rate_per_hour: 0, price_kwh: null, run_threshold_kw: 0.5 }, undefined));
    });

    it('take a price with a comma, and the power over which a service runs', async () => {
        const save = vi.spyOn(resourcesApi, 'saveService').mockResolvedValue(power);
        wrap(<ServiceDialog service={power} onClose={nothing} />);
        set('Prezzo per kWh', '0,2875');
        set('In uso oltre (kW)', '1,5');
        press('Salva');
        await waitFor(() => expect(save).toHaveBeenCalledWith(expect.objectContaining({ price_kwh: 0.2875, run_threshold_kw: 1.5 }), 3));
        set('Prezzo per kWh', '0,25 euro');
        expect(screen.getByRole<HTMLButtonElement>('button', { name: 'Salva' }).disabled).toBe(true);
    });

    it('are not saved with a value missing', async () => {
        const save = vi.spyOn(resourcesApi, 'saveSettings').mockImplementation(async (s) => s);
        wrap(<SettingsDialog settings={await resourcesApi.settings()} onClose={nothing} />);
        set('Durata predefinita (minuti)', '');
        expect(screen.getByRole<HTMLButtonElement>('button', { name: 'Salva' }).disabled).toBe(true);
        set('Durata predefinita (minuti)', '90');
        press('Salva');
        await waitFor(() => expect(save).toHaveBeenCalledWith(expect.objectContaining({ default_min: 90, lead_min: 30, energy_tag_id: null })));
    });
});

describe('a booking', () => {
    const saved = (more: Partial<SavedBooking> = {}): SavedBooking => ({ ...booking(9, 'Corso'), new: true, overlaps: [], ...more });

    it('takes a code nobody configured yet, and says so', async () => {
        const save = vi.spyOn(resourcesApi, 'saveBooking').mockResolvedValue(saved());
        const close = vi.fn();
        wrap(<BookingDialog customers={[]} onClose={close} />);
        set('Risorsa', 'sala-9');
        expect(await screen.findByText(/Nessuna risorsa ha ancora il codice SALA-9/)).toBeTruthy();
        expect(screen.getByText('Serve almeno un orario.')).toBeTruthy();
        set('Inizio', '2026-06-10T09:00');
        press('Salva');
        await waitFor(() => expect(close).toHaveBeenCalled());
        expect(save).toHaveBeenCalledWith({ resource: 'SALA-9', start: new Date('2026-06-10T09:00').toISOString() }, undefined);
    });

    it('stays to tell the overlaps, and changes the one it saved', async () => {
        const save = vi.spyOn(resourcesApi, 'saveBooking').mockResolvedValue(saved({ overlaps: [booking(4, 'Colloqui')] }));
        const close = vi.fn();
        wrap(<BookingDialog initial={{ resource: 'SALA-1', start: '2026-06-10T07:00:00Z', end: '2026-06-10T08:00:00Z' }} customers={[]} onClose={close} />);
        press('Salva');
        expect(await screen.findByText('Prenotazione salvata, con una sovrapposizione')).toBeTruthy();
        expect(screen.getByText('Colloqui')).toBeTruthy();
        expect(close).not.toHaveBeenCalled();
        press("Cambia l'orario");
        save.mockResolvedValue(saved());
        set('Fine', '2030-06-10T09:30');
        press('Salva');
        await waitFor(() => expect(close).toHaveBeenCalled());
        expect(save).toHaveBeenLastCalledWith({ end: new Date('2030-06-10T09:30').toISOString() }, 9);
    });

    it('offers the customers of the last months, not only those on screen', async () => {
        const read = vi.spyOn(resourcesApi, 'customers').mockResolvedValue(['Verdi', 'Acme Srl']);
        wrap(<BookingDialog customers={['Verdi']} onClose={nothing} />);
        const choices = () => [...document.querySelectorAll('#bk-customers option')].map((o) => o.getAttribute('value'));
        await waitFor(() => expect(choices()).toEqual(['Acme Srl', 'Verdi']));
        expect(Date.now() - Date.parse(read.mock.calls[0][0].from)).toBeGreaterThan(80 * 24 * 3600_000);
    });
});

describe('a connector', () => {
    it('keeps its key unless it is changed or removed', async () => {
        const save = vi.spyOn(resourcesApi, 'saveConnector').mockResolvedValue(portal);
        wrap(<ConnectorDialog connector={portal} onClose={nothing} />);
        press('Salva');
        await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
        expect('secret' in save.mock.calls[0][0]).toBe(false);
        press('Togli la chiave salvata');
        press('Salva');
        await waitFor(() => expect(save).toHaveBeenCalledTimes(2));
        expect(save.mock.calls[1][0].secret).toBe('');
    });

    it('asks for the columns of the rows it reads', async () => {
        wrap(<ConnectorDialog onClose={nothing} />);
        expect(await screen.findByLabelText('Inizio')).toBeTruthy();
        expect(screen.queryByLabelText('Inizio effettivo')).toBeNull();
        press('Mostra tutti i campi');
        expect(screen.getByLabelText('Inizio effettivo')).toBeTruthy();
        fireEvent.click(screen.getByRole('radio', { name: /un evento/ }));
        expect(screen.queryByLabelText('Inizio')).toBeNull();
        expect(screen.getByLabelText('Orario previsto')).toBeTruthy();
        expect(screen.getByLabelText('Parole di inizio')).toBeTruthy();
    });

    it('shows and keeps a time of the booking mapped for an event', async () => {
        const mapping = { external_id: 'id', event: 'type', time: 't', end: 'expected_out' };
        const save = vi.spyOn(resourcesApi, 'saveConnector').mockResolvedValue(portal);
        wrap(<ConnectorDialog connector={{ ...portal, mapping }} onClose={nothing} />);
        expect(((await screen.findByLabelText('Fine')) as HTMLInputElement).value).toBe('expected_out');
        press('Salva');
        await waitFor(() => expect(save.mock.calls[0][0].mapping).toEqual(mapping));
    });

    it('tells how its last run went and what a file brought', async () => {
        const load = vi.spyOn(resourcesApi, 'importFile').mockResolvedValue({ records: 2, created: 1, updated: 0, unchanged: 0, errors: 1, notes: ['record 2: no start'], unknown_resources: ['SALA-8', 'SALA-9'] });
        wrap(<ConnectorsSection />);
        expect(await screen.findByText('pull: the server answered 503')).toBeTruthy();
        press('Importa un file con Portale');
        const file = new File(['[]'], 'bookings.json');
        fireEvent.change(screen.getByTestId('import-file'), { target: { files: [file] } });
        expect(await screen.findByText('record 2: no start')).toBeTruthy();
        expect(load).toHaveBeenCalledWith(5, file);
        expect(screen.getByText('Letti 2: nuovi 1, cambiati 0, invariati 0, errori 1')).toBeTruthy();
        expect(screen.getByText(/SALA-8, SALA-9/)).toBeTruthy();
    });

    it('reads again by itself how the runs go', async () => {
        vi.useFakeTimers({ shouldAdvanceTime: true });
        try {
            const read = vi.spyOn(resourcesApi, 'connectors').mockResolvedValue([{ ...portal, last_status: '', last_run_at: undefined }]);
            wrap(<ConnectorsSection />);
            expect(await screen.findByText('Mai letto')).toBeTruthy();
            read.mockResolvedValue([portal]);
            await vi.advanceTimersByTimeAsync(31_000);
            expect(await screen.findByText('pull: the server answered 503')).toBeTruthy();
        } finally {
            vi.useRealTimers();
        }
    });
});

describe('the pages', () => {
    it('say what a resource is when there is none, and let an administrator make it', async () => {
        vi.spyOn(resourcesApi, 'list').mockResolvedValue([]);
        const { unmount } = wrap(<ResourcesPage />);
        fireEvent.click(await screen.findByRole('button', { name: 'Crea la prima risorsa' }));
        expect(within(screen.getByRole('dialog')).getByText('Nuova risorsa')).toBeTruthy();
        unmount();
        login('user');
        wrap(<ResourcesPage />);
        expect(await screen.findByText('Le configura un amministratore.')).toBeTruthy();
        expect(screen.queryByRole('button', { name: 'Crea la prima risorsa' })).toBeNull();
        expect(screen.queryByText('Servizi')).toBeNull();
    });

    it('say when the commands and the settings were not read', async () => {
        vi.spyOn(resourcesApi, 'actions').mockRejectedValue(new Error('timeout'));
        vi.spyOn(resourcesApi, 'settings').mockRejectedValue(new Error('timeout'));
        wrap(<ResourcesPage />);
        expect(await screen.findByText('I comandi inviati non sono stati caricati')).toBeTruthy();
        expect(await screen.findByText('Le impostazioni non sono state caricate')).toBeTruthy();
        // Not 0: how many failed is not known.
        expect(screen.getByText('Comandi non riusciti').closest('[class*="border"]')?.textContent).toContain('–');
    });

    it('let who may write tags override, and give back also what is suspended', async () => {
        vi.spyOn(resourcesApi, 'list').mockResolvedValue([{ ...room, mode: 'on', mode_by: 'anna', enabled: false }]);
        const { unmount } = wrap(<ResourcesPage />);
        expect(await screen.findByRole('button', { name: 'Torna automatica' })).toBeTruthy();
        unmount();
        vi.spyOn(resourcesApi, 'list').mockResolvedValue([{ ...room, mode: 'on', mode_by: 'anna' }]);
        login('user');
        const other = wrap(<ResourcesPage />);
        expect(await screen.findByText(/Forzata a mano da anna/)).toBeTruthy();
        expect(screen.queryByRole('button', { name: 'Torna automatica' })).toBeNull();
        expect(screen.queryByRole('button', { name: 'Forza' })).toBeNull();
        other.unmount();
        login('user', { can_write_tags: true });
        wrap(<ResourcesPage />);
        expect(await screen.findByRole('button', { name: 'Forza' })).toBeTruthy();
    });

    it('word a time of another day as a date', async () => {
        vi.spyOn(resourcesApi, 'list').mockResolvedValue([{ ...room, state: 'on', desired: 'on', state_changed_at: inHours(-50), mode: 'on', mode_by: 'anna', mode_until: inHours(50) }]);
        wrap(<ResourcesPage />);
        expect(await screen.findByText(/^Forzata a mano da anna fino al \d/)).toBeTruthy();
        expect(screen.getByText(/^dal \d/)).toBeTruthy();
    });

    it('move to the new day at midnight, unless a day was chosen', async () => {
        vi.useFakeTimers({ shouldAdvanceTime: true, now: new Date(2026, 11, 24, 23, 59, 40) });
        try {
            wrap(<ResourceBookingsPage />);
            expect(await screen.findByText(/24 dicembre 2026/)).toBeTruthy();
            await vi.advanceTimersByTimeAsync(60_000);
            expect(await screen.findByText(/25 dicembre 2026/)).toBeTruthy();
            press('Precedente');
            vi.setSystemTime(new Date(2026, 11, 26, 8));
            await vi.advanceTimersByTimeAsync(31_000);
            expect(screen.getByText(/24 dicembre 2026/)).toBeTruthy();
        } finally {
            vi.useRealTimers();
        }
    });

    it('mark a booking for a resource nobody configured, and warn before cancelling one of another system', async () => {
        const ask = vi.spyOn(confirm, 'confirmAction').mockResolvedValue(false);
        vi.spyOn(resourcesApi, 'bookings').mockResolvedValue([booking(2, 'Riunione', { source: 'connector:Portale' }), booking(3, 'Corso', { resource: 'SALA-9' })]);
        wrap(<ResourceBookingsPage />);
        expect(await screen.findAllByText('Codice senza risorsa')).toHaveLength(1);
        await menu('Riunione', 'Annulla la prenotazione');
        await waitFor(() => expect(ask).toHaveBeenCalled());
        expect(ask.mock.calls[0][0].description).toContain('Portale');
        await menu('Corso', 'Annulla la prenotazione');
        await waitFor(() => expect(ask).toHaveBeenCalledTimes(2));
        expect(ask.mock.calls[1][0].description).not.toContain('lettura');
    });

    it('say why a resource is not as it should be, and who holds it', async () => {
        login('user', { can_write_tags: true });
        vi.spyOn(resourcesApi, 'list').mockResolvedValue([
            { ...room, desired: 'on', window: { start: inHours(-1), end: inHours(1), bookings: [2] } },
            { ...room, id: 2, code: 'SALA-2', mode: 'on', mode_by: 'anna', state: 'on', desired: 'on' },
        ]);
        vi.spyOn(resourcesApi, 'bookings').mockResolvedValue([booking(2, 'Riunione')]);
        vi.spyOn(resourcesApi, 'actions').mockResolvedValue([{ id: 1, resource_id: 1, resource: 'SALA-1', action: 'on', reason: 'booking', ok: false, detail: 'gateway offline', attempts: 3, at: inHours(-0.1) }]);
        const mode = vi.spyOn(resourcesApi, 'setMode').mockResolvedValue(room);
        wrap(<ResourcesPage />);
        expect((await screen.findByRole('alert')).textContent).toMatch(/gateway offline \(3 tentativi\)/);
        expect(screen.getByText('Accensione non riuscita')).toBeTruthy();
        expect(await screen.findByText(/^Prenotata fino alle .*: Riunione$/)).toBeTruthy();
        expect(screen.getByText('Forzata a mano da anna, senza scadenza')).toBeTruthy();
        press('Torna automatica');
        await waitFor(() => expect(mode).toHaveBeenCalledWith(2, 'auto'));
        expect(screen.queryByRole('button', { name: 'Impostazioni' })).toBeNull();
    });

    it('cancel a booking and bring it back, deleting it only for an administrator', async () => {
        login('user');
        vi.spyOn(confirm, 'confirmAction').mockResolvedValue(true);
        const save = vi.spyOn(resourcesApi, 'saveBooking').mockResolvedValue({ ...booking(2, 'Riunione'), new: false, overlaps: [] });
        vi.spyOn(resourcesApi, 'bookings').mockResolvedValue([booking(2, 'Riunione'), booking(3, 'Corso', { cancelled: true, customer: 'Verdi' })]);
        wrap(<ResourceBookingsPage />);
        expect(await screen.findByText('In corso')).toBeTruthy();
        expect(screen.getByText('Annullata')).toBeTruthy();
        await menu('Riunione', 'Annulla la prenotazione');
        await waitFor(() => expect(save).toHaveBeenCalledWith({ cancelled: true }, 2));
        await menu('Corso', 'Ripristina');
        await waitFor(() => expect(save).toHaveBeenLastCalledWith({ cancelled: false }, 3));
        expect(screen.queryByRole('menuitem', { name: 'Elimina' })).toBeNull();
        expect(screen.queryByText('Collegamenti ad altri sistemi')).toBeNull();
        set('Cliente', 'Verdi');
        expect(screen.queryByText('Riunione')).toBeNull();
        expect(screen.getByText('1 prenotazione')).toBeTruthy();
    });

    it('open a customer on the services and the bookings, the unattributed use apart', async () => {
        const use = (total: number) => ({ sessions: 1, hours: 2, kwh: 10, energy_cost: total, time_cost: 0, total });
        vi.spyOn(resourcesApi, 'charges').mockResolvedValue({
            from: '', to: '', price_kwh: 0.2, price_source: 'configured', currency: 'EUR', services: [power], sessions: [], total: 30,
            by_customer: [{ customer: 'Rossi', lines: [{ service: 'POWER', name: 'Corrente', ...use(20) }], ...use(20) }, { customer: '', lines: [], ...use(10) }],
            by_booking: [{ customer: 'Rossi', booking_id: 2, booking: 'Riunione', resource: 'SALA-1', lines: [], ...use(20) }, { customer: '', resource: 'SALA-1', lines: [], ...use(10) }],
        });
        const none = { run_hours: 0, fixed_hours: 0, saved_hours: 0, saved_kwh: 0, saved_cost: 0, saved_pct: 0 };
        vi.spyOn(resourcesApi, 'savings').mockResolvedValue({ price_kwh: 0.2, price_source: 'configured', currency: 'EUR', resources: [{ resource: 'SALA-1', basis: 'plan', ...none }], total: none });
        vi.spyOn(resourcesApi, 'kpis').mockResolvedValue({
            bookings: 1, cancelled: 0, people: 0, energy_kwh: 40, energy_source: 'counter', energy_coverage: 0.5, kwh_per_person: 10, utilization: {}, utilization_mean: null, availability: { 'SALA-1': 100 }, availability_coverage: { 'SALA-1': 0.75 }, availability_mean: 100,
        });
        vi.spyOn(resourcesApi, 'settings').mockResolvedValue({ timezone: 'America/New_York', lead_min: 30, lag_min: 5, default_min: 60, merge_gap_min: 15, price_kwh: 0.2, energy_tag_id: null, currency: 'EUR' });
        wrap(<ResourceChargesPage />);
        fireEvent.click(await screen.findByRole('button', { name: 'Mostra il dettaglio di Rossi' }));
        // The month is the site's: it begins at its midnight.
        const from = vi.mocked(resourcesApi.charges).mock.calls[0][0].from;
        expect(new Date(from).toLocaleString('en-GB', { timeZone: 'America/New_York' })).toMatch(/^01\/.*, 00:00:00$/);
        expect(screen.getByText(/America\/New_York/)).toBeTruthy();
        expect(screen.getByText('Corrente')).toBeTruthy();
        expect(screen.getByText('Riunione')).toBeTruthy();
        press('Mostra il dettaglio di Non attribuito');
        expect(screen.queryByText('Riunione')).toBeNull();
        expect(screen.getByText('Senza prenotazione')).toBeTruthy();
        expect(await screen.findByText(/nessun comando ancora/)).toBeTruthy();
        expect(screen.getByText('tempo con dati: 50%')).toBeTruthy();
        expect(screen.getByText('tempo con dati: 75%')).toBeTruthy();
    });

    it('charge by the browser\'s days when it does not know the site\'s zone', async () => {
        const read = vi.spyOn(resourcesApi, 'charges').mockReturnValue(new Promise(() => {}));
        vi.spyOn(resourcesApi, 'savings').mockReturnValue(new Promise(() => {}));
        vi.spyOn(resourcesApi, 'kpis').mockReturnValue(new Promise(() => {}));
        vi.spyOn(resourcesApi, 'settings').mockResolvedValue({ timezone: 'Mars/Olympus', lead_min: 30, lag_min: 5, default_min: 60, merge_gap_min: 15, price_kwh: 0.2, energy_tag_id: null, currency: 'EUR' });
        wrap(<ResourceChargesPage />);
        await waitFor(() => expect(read).toHaveBeenCalled());
        expect(screen.getByText(new RegExp(Intl.DateTimeFormat().resolvedOptions().timeZone))).toBeTruthy();
    });
});
