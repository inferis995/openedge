import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import i18n from '@/i18n';
import { areasApi } from '@/api/areas';
import { gatewaysApi } from '@/api/gateways';
import { sitesApi } from '@/api/sites';
import { tagsApi } from '@/api/tags';
import { useNavigationStore } from '@/stores/useNavigationStore';
import type { Area, Gateway, Site, Tag } from '@/types';
import MapPage from './MapPage';

vi.mock('maplibre-gl', () => ({ setWorkerUrl: vi.fn() }));
vi.mock('maplibre-gl/dist/maplibre-gl-worker.mjs?worker&url', () => ({ default: '' }));
vi.mock('react-map-gl/maplibre', () => {
    const Box = ({ children }: { children?: ReactNode }) => <div>{children}</div>;
    const Marker = ({ children, onClick }: { children?: ReactNode; onClick?: (e: unknown) => void }) => (
        <div onClick={(e) => onClick?.({ originalEvent: e })}>{children}</div>
    );
    return { Map: Box, Marker, Popup: Box, Source: Box, Layer: () => null, NavigationControl: () => null };
});
const socket = vi.hoisted(() => ({ values: new Map<number, unknown>(), connected: true }));
vi.mock('@/hooks/useRealtime', () => ({ useRealtime: () => socket }));

const GATEWAY = { id: 1, area_id: 1, name: 'Boiler room', driver_type: 'S7', connection_status: 'online', latitude: 45, longitude: 9 } as unknown as Gateway;
const tag = (id: number, alias: string) => ({ id, gateway_id: 1, alias, code: alias, data_type: 'REAL', eu_unit: 'bar', eu_decimals: 1 } as unknown as Tag);

beforeEach(async () => {
    await i18n.changeLanguage('en');
    useNavigationStore.setState({ selectedOrgId: 1 });
    vi.spyOn(sitesApi, 'getAll').mockResolvedValue([{ id: 1, name: 'Plant' } as Site]);
    vi.spyOn(areasApi, 'getAll').mockResolvedValue([{ id: 1, name: 'Utilities' } as Area]);
    vi.spyOn(gatewaysApi, 'getAll').mockResolvedValue([GATEWAY]);
    vi.spyOn(tagsApi, 'getAllTags').mockResolvedValue([tag(1, 'Simulated'), tag(2, 'Forced'), tag(3, 'Measured')]);
    vi.spyOn(tagsApi, 'getShadows').mockResolvedValue([{ tag_id: 2, value: 2, quality: 0, reason: 'manual', ts: Date.now(), source: 'live' }]);
    socket.values = new Map([
        [1, { value: 4, quality: 1, reason: 'simulated', timestamp: Date.now() }],
        [3, { value: 6, quality: 0, timestamp: Date.now() }],
    ]);
});
afterEach(() => vi.restoreAllMocks());

describe('the values on the map', () => {
    it('say why they are not to be trusted, and which ones a person put there', async () => {
        render(
            <QueryClientProvider client={new QueryClient()}>
                <MemoryRouter><MapPage /></MemoryRouter>
            </QueryClientProvider>,
        );
        fireEvent.click(await screen.findByRole('button', { name: 'Boiler room, online' }));
        const forced = 'A person set this value, it does not come from the device.';
        const simulated = 'The value is generated, there is no device behind it.';
        const noteIn = async (note: string) => (await screen.findByLabelText(note)).closest('li')?.textContent;
        expect(await noteIn(simulated)).toBe('Simulated4.0bar');
        expect(await noteIn(forced)).toBe('Forced2.0bar');
        expect(screen.getByText('Measured').closest('li')?.querySelector('[aria-label]')).toBeNull();

        fireEvent.click(screen.getByText('Forced'));
        expect((await screen.findAllByText(forced)).length).toBe(1);
    });

    it('a gateway whose device does not answer is not one without data', async () => {
        vi.spyOn(gatewaysApi, 'getAll').mockResolvedValue([{ ...GATEWAY, connection_status: 'error' } as Gateway]);
        render(
            <QueryClientProvider client={new QueryClient()}>
                <MemoryRouter><MapPage /></MemoryRouter>
            </QueryClientProvider>,
        );
        expect(await screen.findByRole('button', { name: 'Boiler room, not responding' })).toBeInTheDocument();
    });

    it('stay when nothing arrives any more, but are marked', async () => {
        socket.connected = false;
        vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'], shouldAdvanceTime: true });
        try {
            render(
                <QueryClientProvider client={new QueryClient()}>
                    <MemoryRouter><MapPage /></MemoryRouter>
                </QueryClientProvider>,
            );
            fireEvent.click(await screen.findByRole('button', { name: 'Boiler room, online' }));
            const measured = async () => (await screen.findByText('Measured')).closest('li');
            expect((await measured())?.querySelector('[aria-label]')).toBeNull();
            act(() => { vi.advanceTimersByTime(5100); });
            expect((await measured())?.querySelector('[aria-label]')).not.toBeNull();
            expect((await measured())?.textContent).toBe('Measured6.0bar');
        } finally {
            vi.useRealTimers();
            socket.connected = true;
        }
    });
});
