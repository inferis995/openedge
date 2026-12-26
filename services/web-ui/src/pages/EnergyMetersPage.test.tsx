import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import type { EChartsOption } from 'echarts';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { energyApi } from '@/api/energy';
import i18n from '@/i18n';
import EnergyMetersPage from './EnergyMetersPage';

vi.mock('@/api/energy', async (original) => ({ ...await original<object>(), energyApi: { meters: vi.fn(), profile: vi.fn() } }));
vi.mock('@/api/sites', () => ({ sitesApi: { getAll: vi.fn().mockResolvedValue([]) } }));
vi.mock('@/api/areas', () => ({ areasApi: { getAll: vi.fn().mockResolvedValue([]) } }));
vi.mock('@/api/tags', () => ({ tagsApi: { getAllTags: vi.fn().mockResolvedValue([]) } }));
vi.mock('echarts-for-react', () => ({ default: ({ option }: { option: EChartsOption }) => <p>{(option.xAxis as { data: string[] }).data.join(' ')}</p> }));

describe('the profile of a meter', () => {
    beforeEach(async () => { await i18n.changeLanguage('it'); });

    it('opens on today where the meter is, with the hours of there', async () => {
        vi.mocked(energyApi.meters).mockResolvedValue([{ id: 4, name: 'generale', kind: 'general', carrier: 'electricity', mode: 'counter', parent_id: null, site_id: 1, enabled: true }] as never);
        // Half past midnight of Christmas in Rome is still the 24th in Greenwich.
        const profile = vi.mocked(energyApi.profile).mockResolvedValue({
            day: '2026-12-25', timezone: 'Europe/Rome', points: [{ start: '2026-12-24T23:00:00Z', quantity: 2, average_kw: 8, known_s: 900 }, { start: '2026-12-24T23:15:00Z', quantity: 2, average_kw: 8, known_s: 900 }],
        });
        render(
            <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
                <MemoryRouter><EnergyMetersPage /></MemoryRouter>
            </QueryClientProvider>,
        );
        await screen.findByText('generale');
        fireEvent.click(screen.getByRole('button', { name: i18n.t('energy.meters.profile') }));
        const day = await screen.findByDisplayValue('2026-12-25');
        expect(profile).toHaveBeenCalledWith(4, undefined);
        expect(await screen.findByText('00:00 00:15')).toBeTruthy();
        fireEvent.change(day, { target: { value: '2026-12-20' } });
        await waitFor(() => expect(profile).toHaveBeenLastCalledWith(4, '2026-12-20'));
    });
});
