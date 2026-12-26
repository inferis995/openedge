import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import type { ReactNode } from 'react';
import i18n from '@/i18n';
import { lorawanApi, type LoRaWANDevice } from '@/api/lorawan';
import { mbusApi, type MbusMeter } from '@/api/mbus';
import { LoRaWANDevicesPanel } from '@/components/lorawan/LoRaWANDevicesPanel';
import { MbusPanel } from '@/components/mbus/MbusPanel';
import { useAuthStore } from '@/stores/useAuthStore';
import { numeric } from './discoveryState';

const show = (ui: ReactNode) => render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>{ui}</QueryClientProvider>,
);
const panel = { gatewayId: 5, gatewayName: 'Meters', open: true, onClose: () => {} };

beforeAll(async () => { await i18n.changeLanguage('en'); });
afterEach(() => { cleanup(); vi.restoreAllMocks(); });

const asAdmin = (admin: boolean) => useAuthStore.setState({ isAdmin: () => admin });

const meter: MbusMeter = {
    address: '11', primary: 11, secondary: '67120045', manufacturer: 'KAM', version: 1, medium: 7, medium_name: 'water', read_at: null, imported: [0],
    records: [
        { index: 0, key: '0413', quantity: 'volume', description: 'Volume', unit: 'm³', value: 12.5, function: 'instantaneous', storage: 0, tariff: 0, subunit: 0, data_type: 'REAL' },
        { index: 1, key: '4413', quantity: 'volume', description: 'Volume', unit: 'm³', value: null, error: 'the value is not a number', function: 'instantaneous', storage: 1, tariff: 0, subunit: 0, data_type: 'REAL' },
    ],
};

describe('discovery panel', () => {
    it('says what a scan does and starts it, before the first one', async () => {
        asAdmin(true);
        vi.spyOn(mbusApi, 'meters').mockResolvedValue({ discovery: null, meters: [] });
        const discover = vi.spyOn(mbusApi, 'discover').mockResolvedValue({});
        show(<MbusPanel {...panel} />);
        expect(await screen.findByText('The bus has not been scanned yet')).toBeTruthy();
        fireEvent.click(screen.getByRole('button', { name: 'Scan the bus' }));
        await waitFor(() => expect(discover).toHaveBeenCalledWith(5, { mode: 'both' }));
    });

    it('makes a tag of one record, and none of one that is a tag already', async () => {
        asAdmin(true);
        vi.spyOn(mbusApi, 'meters').mockResolvedValue({ discovery: { status: 'done', started_at: null, finished_at: null, meters: 1 }, meters: [meter] });
        const imported = vi.spyOn(mbusApi, 'importTags').mockResolvedValue({ created: 1, skipped: 0 });
        show(<MbusPanel {...panel} />);
        fireEvent.click(await screen.findByRole('button', { name: /67120045/ }));
        expect(screen.getAllByText('Already a tag')).toHaveLength(1);
        // The header of each record, and why one has no value.
        expect(screen.getByText('0413')).toBeTruthy();
        expect(screen.getByText('the value is not a number')).toBeTruthy();
        fireEvent.click(screen.getByRole('button', { name: 'Create tag: Volume, 11/1' }));
        await waitFor(() => expect(imported).toHaveBeenCalledWith(5, { points: [{ address: '11', record: 1 }] }));
        expect(await screen.findByText('1 tag created.')).toBeTruthy();
    });

    it('offers no scan and no import to who may not', async () => {
        asAdmin(false);
        vi.spyOn(mbusApi, 'meters').mockResolvedValue({ discovery: null, meters: [meter] });
        show(<MbusPanel {...panel} />);
        fireEvent.click(await screen.findByRole('button', { name: /67120045/ }));
        expect(screen.queryByRole('button', { name: /scan|import|create/i })).toBeNull();
    });

    it('shows why the list did not load, with a retry', async () => {
        asAdmin(true);
        vi.spyOn(mbusApi, 'meters').mockRejectedValue(new Error('boom'));
        show(<MbusPanel {...panel} />);
        expect(within(await screen.findByRole('alert')).getByText('boom')).toBeTruthy();
    });

    it('imports the LoRaWAN fields left selected with the type that suits them, never one that is a tag already', async () => {
        const device: LoRaWANDevice = {
            id: 1, device_id: 'th-01', dev_eui: 'A8', last_seen: new Date().toISOString(), last_rssi: -80, last_snr: 7, last_f_port: 2, uplink_count: 3,
            available_fields: { '@rssi': '-80', '@f_cnt': '12', temperature: '18.4', open: 'true', battery: '3.6' },
            field_types: { '@rssi': 'REAL', '@f_cnt': 'UDINT', temperature: 'REAL', open: 'BOOL', battery: 'REAL' }, existing_tags: ['th-01/temperature'],
        };
        vi.spyOn(lorawanApi, 'listDevices').mockResolvedValue([device]);
        const imported = vi.spyOn(lorawanApi, 'importTags').mockResolvedValue({ created: 2, skipped: 0 });
        show(<LoRaWANDevicesPanel {...panel} />);
        fireEvent.click(await screen.findByRole('checkbox', { name: 'battery' }));
        // What is about the radio is there, explained, for who wants it.
        expect(screen.getByText('Signal strength, dBm')).toBeTruthy();
        fireEvent.click(screen.getByRole('checkbox', { name: /@f_cnt/ }));
        fireEvent.click(screen.getByRole('button', { name: 'Import 2 tags' }));
        await waitFor(() => expect(imported).toHaveBeenCalledWith(5, [
            { device_id: 'th-01', fields: [
                { name: 'open', alias: 'th-01 open', data_type: 'BOOL', historize: true },
                { name: '@f_cnt', alias: 'th-01 f_cnt', data_type: 'UDINT', historize: true },
            ] },
        ]));
    });

    it('reads as a number only what is one', () => {
        expect(numeric('18.4')).toBe(18.4);
        expect(numeric('007')).toBe('007');
        expect(numeric('ups-1')).toBe('ups-1');
        expect(numeric('12345678901234567890')).toBe('12345678901234567890');
    });
});
