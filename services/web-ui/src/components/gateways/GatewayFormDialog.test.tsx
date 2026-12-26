import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { areasApi } from '@/api/areas';
import { gatewaysApi } from '@/api/gateways';
import { sitesApi } from '@/api/sites';
import i18n from '@/i18n';
import type { Gateway } from '@/types';
import { GatewayFormDialog } from './GatewayFormDialog';

const plc: Gateway = {
    id: 4, area_id: 1, name: 'PLC', driver_type: 'S7', enabled: true, scan_rate_ms: 1000, connection_config: { host: '10.0.0.4', rack: 0, slot: 1 },
};

beforeEach(async () => {
    await i18n.changeLanguage('en');
    Element.prototype.scrollIntoView = () => {}; // not in jsdom, and the select calls it
    vi.spyOn(areasApi, 'getAll').mockResolvedValue([{ id: 1, site_id: 1, name: 'Line 1', created_at: '' }, { id: 2, site_id: 1, name: 'Line 2', created_at: '' }]);
    vi.spyOn(sitesApi, 'getAll').mockResolvedValue([]);
});
afterEach(() => vi.restoreAllMocks());

const open = (editing: Gateway | null, onClose = () => {}) => render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <GatewayFormDialog editing={editing} defaultAreaId={1} onClose={onClose} />
    </QueryClientProvider>,
);

it("puts the server's refusal next to the field it names, and moves the gateway to another area", async () => {
    const save = vi.spyOn(gatewaysApi, 'update').mockRejectedValueOnce(new Error('slot must be a number from 0 to 31')).mockResolvedValue(plc);
    const onClose = vi.fn();
    open(plc, onClose);
    fireEvent.change(screen.getByLabelText('IP address of the PLC'), { target: { value: '10.0.0.9' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save gateway' }));
    await screen.findByText('slot must be a number from 0 to 31');
    expect(screen.getByLabelText('Slot').getAttribute('aria-invalid')).toBe('true');
    expect(onClose).not.toHaveBeenCalled();

    fireEvent.keyDown(screen.getByLabelText('Area'), { key: 'ArrowDown' });
    fireEvent.click(await screen.findByRole('option', { name: 'Line 2' }));
    expect(screen.getByText(i18n.t('gatewaysPage.area_move'))).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Save gateway' }));
    await waitFor(() => expect(onClose).toHaveBeenCalled());
    expect(save).toHaveBeenLastCalledWith(4, expect.objectContaining({ area_id: 2, connection_config: { host: '10.0.0.9', rack: 0, slot: 1 } }));
});

it('creates a gateway switched off, with its place on the map', async () => {
    const create = vi.spyOn(gatewaysApi, 'create').mockResolvedValue(plc);
    open(null);
    fireEvent.change(screen.getByLabelText('Gateway name'), { target: { value: 'Pump' } });
    fireEvent.change(screen.getByLabelText('IP address of the PLC'), { target: { value: '10.0.0.7' } });
    fireEvent.click(screen.getByRole('button', { name: /^Position on the map/ }));
    fireEvent.change(screen.getByLabelText('Latitude and longitude'), { target: { value: '-33.8, 151.2' } });
    fireEvent.click(screen.getByRole('switch', { name: 'Enabled' }));
    fireEvent.click(screen.getByRole('button', { name: 'Create gateway' }));
    await waitFor(() => expect(create).toHaveBeenCalledWith(expect.objectContaining({ name: 'Pump', enabled: false, latitude: -33.8, longitude: 151.2 })));
});

it('saves a gateway south and west, and takes it off the map when its position is emptied', async () => {
    const save = vi.spyOn(gatewaysApi, 'update').mockResolvedValue(plc);
    const onClose = vi.fn();
    open({ ...plc, latitude: -34.6037, longitude: -58.3816 }, onClose);
    fireEvent.click(screen.getByRole('button', { name: 'Save gateway' }));
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
    expect(save).toHaveBeenLastCalledWith(4, expect.objectContaining({ latitude: -34.6037, longitude: -58.3816 }));

    fireEvent.change(screen.getByLabelText('Latitude and longitude'), { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save gateway' }));
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(2));
    expect(save).toHaveBeenLastCalledWith(4, expect.objectContaining({ latitude: null, longitude: null }));
});

it("takes the first device's value for a setting of the second one that is emptied", async () => {
    const save = vi.spyOn(gatewaysApi, 'update').mockResolvedValue(plc);
    open({ ...plc, driver_type: 'ETHERNET_IP', connection_config: { host: '10.0.0.4', path: '1,2', backup: { host: '10.0.0.5' } } });
    const path = screen.getAllByLabelText('Path')[1] as HTMLInputElement;
    fireEvent.change(path, { target: { value: '1,5' } });
    fireEvent.change(path, { target: { value: '' } });
    expect(path.placeholder).toBe('1,2');
    fireEvent.click(screen.getByRole('button', { name: 'Save gateway' }));
    await waitFor(() => expect(save).toHaveBeenCalledWith(4, expect.objectContaining({ connection_config: { host: '10.0.0.4', path: '1,2', backup: { host: '10.0.0.5' } } })));
});
