import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render, screen, within } from '@testing-library/react';
import type { EChartsOption } from 'echarts';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { energyApi, type Amount, type Balance, type BalanceNode, type DayCarrier, type Meter } from '@/api/energy';
import { sitesApi } from '@/api/sites';
import i18n from '@/i18n';
import EnergyDashboardPage from '@/pages/EnergyDashboardPage';
import { Consumption } from './Consumption';
import { MeterBalance } from './MeterBalance';
import { MeterProfile } from './MeterProfile';

const drawn: EChartsOption[] = [];
vi.mock('echarts-for-react', () => ({ default: ({ option }: { option: EChartsOption }) => { drawn.push(option); return null; } }));

const amount = (kwh: number, coverage: number, over: Partial<Amount> = {}): Amount => ({
    quantity: kwh, kwh, primary_kwh: 0, tep: 0, co2_location: 0, co2_market: 0, cost: kwh / 4, days: 1, known_hours: 24 * coverage, period_hours: 24, coverage, ...over,
});
const node = (id: number, name: string, a: Amount, over: Partial<BalanceNode> = {}) =>
    ({ meter: { id, name, carrier: 'electricity', enabled: true } as Meter, amount: a, ...over }) as BalanceNode;
const balance: Balance = {
    roots: [node(1, 'Generale', amount(100, 1), {
        children: [node(2, 'Forno', amount(60, 0.62)), node(3, 'Pompe', amount(0, 0, { days: 0 }))],
        unmetered: amount(40, 0.5), unmetered_pct: 40,
    })],
    bands: [], by_carrier: { electricity: amount(100, 1) }, cost_centers: {}, totals: amount(100, 1),
} as unknown as Balance;

const wrap = (ui: React.ReactElement) => render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter>{ui}</MemoryRouter></QueryClientProvider>,
);

beforeEach(async () => {
    await i18n.changeLanguage('it');
    drawn.length = 0;
});
afterEach(() => { vi.restoreAllMocks(); });

describe('the balance of the meters', () => {
    it('says what each figure is known for, and leaves empty a meter without readings', () => {
        render(<MeterBalance balance={balance} units={{ electricity: 'kWh' }} lang="it" />);
        const row = (name: string) => within(screen.getByRole('table')).getByText(name).closest('tr') as HTMLElement;
        expect(row('Generale').textContent).not.toContain('tempo con dati');
        expect(row('Forno').textContent).toContain('tempo con dati: 62%');
        expect(row('Non misurato').textContent).toContain('tempo con dati: 50%');
        expect(row('Pompe').textContent).not.toMatch(/\d kWh/);
        expect(within(row('Pompe')).getAllByText('–')).toHaveLength(3);
    });
});

describe('the consumption day by day', () => {
    const day = (d: string, kwh: number, coverage: number): DayCarrier =>
        ({ day: d, carrier: 'electricity', quantity: kwh, kwh, cost: 1, co2_location_kg: 0, known_hours: 24 * coverage, period_hours: 24, coverage }) as DayCarrier;
    const show = (days: DayCarrier[]) => render(<Consumption balance={balance} days={days} before={[]} units={{ electricity: 'kWh' }} lang="it" />);

    it('has a gap where nothing was measured and a lighter bar for part of a day', () => {
        show([day('2026-12-20', 50, 1), day('2026-12-21', 20, 0.4), day('2026-12-22', 0, 0)]);
        const [bars] = drawn[0].series as { data: unknown[] }[];
        expect(bars.data).toEqual([50, { value: 20, itemStyle: { opacity: 0.5 } }, null]);
        expect(screen.getByText(i18n.t('vx.energy.partial_days'))).toBeTruthy();
    });

    it('compares with the days before only when all that was used then is known', () => {
        const water = (d: string): DayCarrier => ({ ...day(d, 0, 1), carrier: 'water' });
        render(<Consumption balance={balance} days={[day('2026-12-20', 50, 1), day('2026-12-21', 50, 1), day('2026-12-22', 50, 1)]}
            before={[day('2026-12-17', 0, 0), water('2026-12-17'), day('2026-12-18', 40, 1), water('2026-12-18'), day('2026-12-19', 0, 1), water('2026-12-19')]}
            units={{ electricity: 'kWh' }} lang="it" />);
        const line = (drawn[0].series as { name: string; data: unknown[] }[]).find((s) => s.name === 'Periodo prima');
        expect(line?.data).toEqual([null, 40, 0]);
    });

    it('says nothing of the days when all of them are whole', () => {
        show([day('2026-12-20', 50, 1)]);
        expect(screen.queryByText(i18n.t('vx.energy.partial_days'))).toBeNull();
    });
});

describe('the day of a meter', () => {
    const quarter = (i: number, kwh: number | null) =>
        ({ start: new Date(Date.UTC(2026, 11, 20, 0, 15 * i)).toISOString(), quantity: kwh, average_kw: kwh === null ? null : kwh * 4, known_s: kwh === null ? 0 : 900 });
    const show = (known: number) => {
        vi.spyOn(energyApi, 'meta').mockRejectedValue(new Error('offline'));
        vi.spyOn(energyApi, 'profile').mockResolvedValue({
            day: '2026-12-20', timezone: 'Europe/Rome', points: Array.from({ length: 96 }, (_, i) => quarter(i, i < known ? 1 : null)),
        });
        wrap(<MeterProfile meter={{ id: 3, name: 'Pompe', carrier: 'electricity' } as Meter} onClose={() => undefined} />);
    };

    it('says of how much of the day its total is', async () => {
        show(48);
        expect(await screen.findByText('tempo con dati: 50%')).toBeTruthy();
    });

    it('says nothing when the day is whole', async () => {
        show(96);
        expect(await screen.findByText('Totale del giorno')).toBeTruthy();
        expect(screen.queryByText(/tempo con dati/)).toBeNull();
    });
});

describe('the comparison with the period before', () => {
    const show = (coverageBefore: number) => {
        vi.spyOn(sitesApi, 'getAll').mockResolvedValue([]);
        vi.spyOn(energyApi, 'meters').mockResolvedValue([{ id: 1, name: 'Generale' } as Meter]);
        for (const list of ['peaks', 'forecast', 'baselines', 'enpis'] as const) vi.spyOn(energyApi, list).mockResolvedValue([]);
        vi.spyOn(energyApi, 'co2').mockRejectedValue(new Error('offline'));
        vi.spyOn(energyApi, 'meta').mockRejectedValue(new Error('offline'));
        const now = new Date();
        const month = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}`;
        vi.spyOn(energyApi, 'dashboard').mockImplementation(async (p) => ({
            days: [], balance: p.from.startsWith(month) ? balance : { ...balance, totals: amount(80, coverageBefore) },
        }));
        wrap(<EnergyDashboardPage />);
    };

    it('is made between whole periods', async () => {
        show(1);
        expect((await screen.findAllByText('+25,0 % sul periodo prima')).length).toBeGreaterThan(0);
    });

    it('shows the zeros of a plant that was measured and used nothing', async () => {
        show(1);
        vi.spyOn(energyApi, 'dashboard').mockResolvedValue({ days: [], balance: { ...balance, by_carrier: { electricity: amount(0, 1) }, totals: amount(0, 1) } });
        expect(await screen.findByText(i18n.t('energy.bill'))).toBeTruthy();
        expect(screen.queryByText(i18n.t('energy.no_data'))).toBeNull();
    });

    it('is not made with a period known in part, and the page says so', async () => {
        show(0.4);
        expect(await screen.findByText(/nessun confronto con/)).toBeTruthy();
        expect(screen.getByText('tempo con dati: 40%')).toBeTruthy();
        expect(screen.queryByText(/sul periodo prima/)).toBeNull();
    });
});
