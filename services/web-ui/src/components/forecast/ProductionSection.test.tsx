import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render, screen, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, expect, it, vi } from 'vitest';
import i18n from '@/i18n';
import { oeeForecastApi, type OEEForecast } from '@/api/forecast';
import { ProductionSection } from './ProductionSection';

vi.mock('@/api/forecast', async (original) => ({ ...await original<object>(), oeeForecastApi: { list: vi.fn() } }));

const band = (q50: number) => ({ q10: q50 - 5, q50, q90: q50 + 5 });
const line = (o: Partial<OEEForecast>): OEEForecast => ({ profile_id: 1, name: 'Linea', target_oee: 80, missing: [], ...o });

beforeEach(async () => { await i18n.changeLanguage('it'); });

it('tells a factor that is left out from one there is, and why a line has no forecast', async () => {
    vi.mocked(oeeForecastApi.list).mockResolvedValue([
        line({ profile_id: 1, name: 'A', period: 'day', end: '2026-06-01T22:00:00Z', oee: band(70), availability: band(90), performance: band(78), missing: ['good'] }),
        line({ profile_id: 2, name: 'B', target_oee: 62.5, missing: ['planned_time'] }),
        line({ profile_id: 3, name: 'C', missing: ['produced'] }),
    ]);
    render(<QueryClientProvider client={new QueryClient()}><MemoryRouter><ProductionSection tags={[]} /></MemoryRouter></QueryClientProvider>);
    const row = async (name: string) => (await screen.findByText(name)).closest('tr') as HTMLElement;
    const a = within(await row('A')).getAllByRole('cell').map((c) => c.textContent);
    expect(a.slice(3, 6)).toEqual(['90 %', '78 %', 'non prevista']);
    expect((await row('B')).textContent).toContain('Nessun tempo di produzione pianificato');
    // The target as it was set, not rounded.
    expect((await row('B')).textContent).toContain('62,5 %');
    expect((await row('C')).textContent).toContain('Serve una previsione affidabile');
});
