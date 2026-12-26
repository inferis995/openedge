import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import '@/i18n';
import i18n from '@/i18n';
import { sitesApi } from '@/api/sites';
import { areasApi } from '@/api/areas';
import { gatewaysApi } from '@/api/gateways';
import { tagsApi } from '@/api/tags';
import { synopticsApi } from '@/api/synoptics';
import { modulesApi } from '@/api/modules';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import SetupWizardPage from './SetupWizardPage';

function renderWizard() {
    render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <MemoryRouter initialEntries={['/setup']}><SetupWizardPage /></MemoryRouter>
        </QueryClientProvider>,
    );
}
const next = () => fireEvent.click(screen.getByTestId('wizard-next'));

beforeEach(async () => {
    await i18n.changeLanguage('it');
    useAuthStore.setState({ token: 't', user: { id: 1, username: 'u', role: 'admin', full_name: 'U', org_id: 7 } });
    useNavigationStore.setState({ selectedOrgId: 7, selectedSiteId: null, selectedAreaId: null });
    vi.spyOn(sitesApi, 'getAll').mockResolvedValue([]);
    vi.spyOn(areasApi, 'getAll').mockResolvedValue([]);
    vi.spyOn(modulesApi, 'forOrg').mockRejectedValue(new Error('offline'));
    vi.spyOn(tagsApi, 'getAll').mockResolvedValue([]);
});
afterEach(() => {
    vi.restoreAllMocks();
    useAuthStore.setState({ token: null, user: null });
});

describe('new-plant wizard', () => {
    it('walks site → area → gateway (tested) → tags → synoptic → done with the regular APIs', async () => {
        const site = vi.spyOn(sitesApi, 'create').mockResolvedValue({ id: 11, org_id: 7, name: 'Stabilimento Brescia', created_at: '' } as never);
        const area = vi.spyOn(areasApi, 'create').mockResolvedValue({ id: 21, site_id: 11, name: 'Presse', created_at: '' });
        const gw = vi.spyOn(gatewaysApi, 'create').mockResolvedValue({ id: 31 } as never);
        const test = vi.spyOn(gatewaysApi, 'testConnection').mockResolvedValue({ success: true, message: 'Successfully connected to 10.0.0.5:502' });
        const tag = vi.spyOn(tagsApi, 'create').mockResolvedValue({ id: 41 } as never);
        const syn = vi.spyOn(synopticsApi, 'create').mockResolvedValue({ id: 51 });
        renderWizard();

        // Site
        fireEvent.change(screen.getByLabelText('Stabilimento (sito)'), { target: { value: 'Stabilimento Brescia' } });
        next();
        await waitFor(() => expect(site).toHaveBeenCalledWith({ org_id: 7, name: 'Stabilimento Brescia' }));

        // Area
        fireEvent.change(await screen.findByLabelText('Reparto o linea (area)'), { target: { value: 'Presse' } });
        next();
        await waitFor(() => expect(area).toHaveBeenCalledWith({ site_id: 11, org_id: 7, name: 'Presse' }));

        // Gateway: Modbus TCP, tested before going on.
        fireEvent.click(await screen.findByTestId('driver-MODBUS_TCP'));
        expect(screen.getByText(/il protocollo più diffuso/i)).toBeTruthy();
        fireEvent.change(screen.getByLabelText('Nome del gateway'), { target: { value: 'PLC Pressa 1' } });
        // Tried without an address: said on its field, nothing is sent.
        fireEvent.click(screen.getByRole('button', { name: /prova la connessione/i }));
        expect(screen.getByText('Da compilare')).toBeTruthy();
        expect(gw).not.toHaveBeenCalled();
        fireEvent.change(screen.getByLabelText('Indirizzo'), { target: { value: ' 10.0.0.5 ' } });
        fireEvent.click(screen.getByRole('button', { name: /prova la connessione/i }));
        await screen.findByText('Il PLC risponde.');
        expect(test).toHaveBeenCalledWith(31);
        expect(gw).toHaveBeenCalledWith(expect.objectContaining({
            area_id: 21, name: 'PLC Pressa 1', driver_type: 'MODBUS_TCP',
            connection_config: { transport: 'tcp', host: '10.0.0.5', port: 502, slave_id: 1 },
        }));
        next();

        // Tags: one by hand; Modbus TCP has no discovery panel here (SunSpec module off).
        fireEvent.change(await screen.findByLabelText('Codice / Indirizzo'), { target: { value: '40001' } });
        fireEvent.change(screen.getByLabelText('Alias (nome)'), { target: { value: 'pressione_olio' } });
        fireEvent.click(screen.getByRole('button', { name: 'Aggiungi' }));
        await waitFor(() => expect(tag).toHaveBeenCalledWith(expect.objectContaining({ gateway_id: 31, code: '40001', alias: 'pressione_olio' })));
        next();

        // Synoptic from the template, named after the area.
        expect(await screen.findByDisplayValue('Panoramica Presse')).toBeTruthy();
        next();
        await waitFor(() => expect(syn).toHaveBeenCalledWith(expect.objectContaining({ name: 'Panoramica Presse', site_id: 11, area_id: 21 })));

        // Done: where to go next.
        expect(await screen.findByText('Impianto pronto')).toBeTruthy();
        expect(screen.getByRole('link', { name: /completare il sinottico/i }).getAttribute('href')).toBe('/synoptics/51/edit');
        expect(screen.getByRole('link', { name: /vedere i valori dei tag/i }).getAttribute('href')).toBe('/tags?gateway_id=31');

        // Another gateway starts from an empty form, with nothing to put right yet.
        fireEvent.click(screen.getByRole('button', { name: /aggiungi un altro gateway/i }));
        expect((screen.getByLabelText('Indirizzo') as HTMLInputElement).value).toBe('');
        expect(screen.queryByRole('alert')).toBeNull();
    });

    it('offers discovery for the drivers that have it, and no connection test where the server cannot do one', async () => {
        vi.spyOn(sitesApi, 'create').mockResolvedValue({ id: 11, org_id: 7, name: 'Sede', created_at: '' } as never);
        vi.spyOn(areasApi, 'create').mockResolvedValue({ id: 21, site_id: 11, name: 'Centrale termica', created_at: '' });
        const create = vi.spyOn(gatewaysApi, 'create').mockResolvedValue({ id: 32 } as never);
        const test = vi.spyOn(gatewaysApi, 'testConnection');
        renderWizard();
        fireEvent.change(screen.getByLabelText('Stabilimento (sito)'), { target: { value: 'Sede' } });
        next();
        fireEvent.change(await screen.findByLabelText('Reparto o linea (area)'), { target: { value: 'Centrale termica' } });
        next();

        fireEvent.click(await screen.findByTestId('driver-BACNET_IP'));
        expect(screen.queryByRole('button', { name: /prova la connessione/i })).toBeNull();
        expect(screen.getByText(/il server non può provare la connessione/i)).toBeTruthy();
        fireEvent.change(screen.getByLabelText('Nome del gateway'), { target: { value: 'Controllore BACnet' } });
        next();
        expect(await screen.findByTestId('wizard-discovery')).toBeTruthy();
        expect(screen.getByText(/cerca i dispositivi bacnet/i)).toBeTruthy();
        expect(create).toHaveBeenCalledWith(expect.objectContaining({ driver_type: 'BACNET_IP', name: 'Controllore BACnet' }));
        expect(test).not.toHaveBeenCalled();
    });
});
