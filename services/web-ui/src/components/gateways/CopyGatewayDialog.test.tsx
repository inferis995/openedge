import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { areasApi } from '@/api/areas';
import { gatewaysApi } from '@/api/gateways';
import { sitesApi } from '@/api/sites';
import { tagsApi } from '@/api/tags';
import i18n from '@/i18n';
import type { Gateway, Tag } from '@/types';
import { CopyGatewayDialog } from './CopyGatewayDialog';

const pump: Gateway = {
    id: 4, area_id: 1, name: 'Pump 09', driver_type: 'S7', enabled: true, scan_rate_ms: 1000,
    connection_config: { host: '10.0.0.4', rack: 0, slot: 1, backup: { host: '10.0.0.5' } },
};

beforeEach(async () => {
    await i18n.changeLanguage('en');
    vi.spyOn(areasApi, 'getAll').mockResolvedValue([{ id: 1, site_id: 1, name: 'Line 1', created_at: '' }]);
    vi.spyOn(sitesApi, 'getAll').mockResolvedValue([]);
    vi.spyOn(tagsApi, 'getPage').mockResolvedValue({ tags: [{ id: 1, alias: 'Status', code: 'M0.0' }, { id: 2, alias: 'P09 speed', code: 'DB10.DBD0' }] as Tag[], total: 2 });
});
afterEach(() => vi.restoreAllMocks());

const open = (gateway: Gateway) => render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter initialEntries={['/']}>
            <Routes><Route path="/" element={<CopyGatewayDialog gateway={gateway} onClose={() => {}} />} /><Route path="/gateways/12" element={<p>the copy</p>} /></Routes>
        </MemoryRouter>
    </QueryClientProvider>,
);
const write = (label: string, value: string, n = 0) => fireEvent.change(screen.getAllByLabelText(label)[n], { target: { value } });
const go = () => fireEvent.click(screen.getByRole('button', { name: 'Copy' }));

describe('copy of a gateway', () => {
    it('asks only what differs, shows it on a tag, and opens the copy', async () => {
        const copy = vi.spyOn(gatewaysApi, 'copy').mockResolvedValue({ ...pump, id: 12, name: 'Pump 10', tags: 2, alarms: 1 });
        open(pump);
        expect((screen.getByLabelText('Gateway name') as HTMLInputElement).value).toBe('Pump 10');
        expect(screen.getByText(/the copy talks to the same device/)).toBeTruthy();
        write('IP address of the PLC', '10.0.0.6');
        expect(screen.queryByText(/the copy talks to the same device/)).toBeNull();
        expect(screen.getByText(/The second device, .* is not copied/)).toBeTruthy();

        expect(await screen.findByText('Example: Status stays the same')).toBeTruthy();
        write('Replace', 'P09');
        write('With', 'P10');
        expect(screen.getByText('Example: P09 speed becomes P10 speed')).toBeTruthy();
        write('Replace', 'DB99', 1);
        expect(screen.getByText('"DB99" is not in the first tags')).toBeTruthy();
        write('Replace', '', 1);
        go();
        await waitFor(() => expect(copy).toHaveBeenCalledWith(4, {
            name: 'Pump 10', area_id: 1, enabled: true, connection_config: { host: '10.0.0.6', backup: null }, replace_in_names: { from: 'P09', to: 'P10' },
        }));
        expect(await screen.findByText('the copy')).toBeTruthy();
    });

    it('says why the server refuses it: on the field, or of the tag it names', async () => {
        const copy = vi.spyOn(gatewaysApi, 'copy').mockRejectedValueOnce(new Error('slot must be a number from 0 to 31')).mockRejectedValueOnce(new Error('tag P10 speed: the address is not one of an S7'));
        open(pump);
        write('Gateway name', ' ');
        screen.getByLabelText('Slot').focus();
        go();
        expect(copy).not.toHaveBeenCalled();
        // Next to the button too, and the cursor goes to the field.
        expect(screen.getByText(i18n.t('gatewaysPage.form_incomplete'))).toBeTruthy();
        expect(document.activeElement).toBe(screen.getByLabelText('Gateway name'));
        write('Gateway name', 'Pump 10');
        go();
        await screen.findByText('slot must be a number from 0 to 31');
        expect(screen.getByLabelText('Slot').getAttribute('aria-invalid')).toBe('true');
        await waitFor(() => expect(document.activeElement).toBe(screen.getByLabelText('Slot')));
        go();
        expect((await screen.findByRole('alert')).textContent).toContain('tag P10 speed');
    });

    it('asks a port of its own where two gateways on the same machine cannot share it', async () => {
        const copy = vi.spyOn(gatewaysApi, 'copy').mockResolvedValue({ ...pump, id: 12, tags: 0, alarms: 0 });
        open({ ...pump, driver_type: 'BACNET_IP', connection_config: { local_port: 47808, cov_enabled: true } });
        expect(screen.getByText(/cannot listen on the same port/)).toBeTruthy();
        write('UDP port', '47809');
        go();
        await waitFor(() => expect(copy).toHaveBeenCalledWith(4, expect.objectContaining({ connection_config: { local_port: 47809 } })));
    });
});
