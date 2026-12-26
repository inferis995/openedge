import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render, screen } from '@testing-library/react';
import type { ReactNode } from 'react';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { utilityApi, type Balance, type Night, type Performance } from '@/api/utility';
import i18n from '@/i18n';
import { useNavigationStore } from '@/stores/useNavigationStore';
import PvPage from './PvPage';
import WaterPage from './WaterPage';

vi.mock('@/api/utility', async (original) => ({
    ...await original<object>(),
    utilityApi: { districts: vi.fn(), balance: vi.fn(), nights: vi.fn(), plants: vi.fn(), performance: vi.fn() },
}));

const show = (page: ReactNode) => render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter>{page}</MemoryRouter>
    </QueryClientProvider>,
);

const balance = (over: Partial<Balance>): Balance => ({ input_m3: 1800, output_m3: 1440, loss_m3: 360, loss_pct: 20, coverage: 1, meters: [], ...over });
const night = (over: Partial<Night>): Night => ({
    night: '2026-12-21', mnf_m3h: 8, at: null, avg_m3h: 9, buckets: 8, buckets_expected: 8, over_threshold: false, computed_at: '2026-12-21T04:05:00Z', ...over,
});

beforeEach(async () => {
    await i18n.changeLanguage('it');
    useNavigationStore.setState({ selectedOrgId: 1 });
});

const district = (threshold: number | null) => vi.mocked(utilityApi.districts).mockResolvedValue([
    { id: 1, name: 'Nord', inputs: [1], outputs: [2], night_start_min: 120, night_end_min: 240, mnf_threshold_m3h: threshold, alarm_event_id: null },
] as never);

describe('a water district', () => {
    beforeEach(() => {
        district(10);
        vi.mocked(utilityApi.nights).mockResolvedValue([]);
    });

    it('whose meters say nothing has no balance, and a page all the same', async () => {
        vi.mocked(utilityApi.balance).mockResolvedValue(balance({ input_m3: null, output_m3: null, loss_m3: null, loss_pct: null, coverage: 0 }));
        show(<WaterPage />);
        expect(await screen.findByText(i18n.t('vx.water.unknown'))).toBeTruthy();
        expect(screen.getAllByText('–').length).toBeGreaterThanOrEqual(4);
    });

    it('says of which part of the day its balance is, and which nights prove nothing', async () => {
        vi.mocked(utilityApi.balance).mockResolvedValue(balance({ coverage: 0.75 }));
        vi.mocked(utilityApi.nights).mockResolvedValue([night({ buckets: 1 }), night({ night: '2026-12-20', buckets: 7, mnf_m3h: 12 })]);
        show(<WaterPage />);
        expect(await screen.findByText(i18n.t('vx.water.partial', { value: '75%' }))).toBeTruthy();
        expect((await screen.findAllByText(i18n.t('vx.water.night_short'))).length).toBeGreaterThan(0);
        expect(screen.getAllByText('7 intervalli su 8').length).toBeGreaterThan(0);
        expect(screen.queryByText(i18n.t('vx.water.no_leak'))).toBeNull();
    });
});

describe('a water district is said to have no leak', () => {
    beforeEach(() => {
        vi.mocked(utilityApi.balance).mockResolvedValue(balance({}));
    });

    it.each([
        ['after a night under its threshold', 10, [night({})], 'vx.water.no_leak'],
        ['not before the first night', 10, [], 'vx.water.no_verdict'],
        ['not after a night with hardly any data', 10, [night({ buckets: 3 })], 'vx.water.no_verdict'],
    ])('%s', async (_, threshold, nights, badge) => {
        district(threshold);
        vi.mocked(utilityApi.nights).mockResolvedValue(nights);
        show(<WaterPage />);
        expect(await screen.findByText(i18n.t(badge))).toBeTruthy();
        expect(screen.queryAllByText(i18n.t('vx.water.no_leak'))).toHaveLength(badge === 'vx.water.no_leak' ? 1 : 0);
    });

    it('not without a threshold', async () => {
        district(null);
        vi.mocked(utilityApi.nights).mockResolvedValue([night({})]);
        show(<WaterPage />);
        expect((await screen.findAllByText(i18n.t('utility.water.no_threshold'))).length).toBeGreaterThan(0);
        expect(screen.queryByText(i18n.t('vx.water.no_leak'))).toBeNull();
    });
});

describe('a photovoltaic plant', () => {
    it('without a sensor of the irradiance has no ratio, and a page all the same', async () => {
        const known: Performance = {
            energy_kwh: 300, export_kwh: null, irradiation_kwh_m2: null, reference_yield_h: null, specific_yield_kwh_kwp: 3, performance_ratio: null, availability_pct: null,
            sun_hours: null, producing_sun_hours: null, coverage: null, energy_coverage: 1, export_coverage: null, irradiation_coverage: null,
        };
        vi.mocked(utilityApi.plants).mockResolvedValue([{ id: 1, name: 'Tetto', peak_power_kwp: 100 }] as never);
        vi.mocked(utilityApi.performance).mockResolvedValue({ performance: known, days: [{ ...known, day: '2026-12-21' }] });
        show(<PvPage />);
        expect((await screen.findAllByText('lun 21 dic')).length).toBeGreaterThan(0);
        expect(screen.getAllByText('300').length).toBeGreaterThanOrEqual(2);
        expect(screen.getAllByText('–').length).toBeGreaterThan(0);
    });
});
