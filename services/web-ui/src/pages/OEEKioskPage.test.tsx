import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, expect, it, vi } from 'vitest';
import i18n from '@/i18n';
import { oeeApi, type OEEOverview, type OEESnapshot } from '@/api/dashboard';
import OEEKioskPage from './OEEKioskPage';

vi.mock('@/api/dashboard', async (original) => ({ ...await original<object>(), oeeApi: { snapshot: vi.fn() } }));
const snapshot = vi.mocked(oeeApi.snapshot);

const o = (over: Partial<OEESnapshot> = {}) => ({
    oee: 60, availability: 80, performance: 75, quality: null, availability_source: 'tag', performance_source: 'tag', quality_source: 'none',
    missing: ['quality'], notes: [], window_minutes: 480, target: 85, planned_minutes: 480, known_minutes: 480, run_minutes: 384, downtime_minutes: 96, coverage: 100, ...over,
} as OEESnapshot);
const answer = (lines: OEESnapshot[]) => ({
    mode: 'profiles', rollup: o({ target: 50 }), profiles: lines.map((s, i) => ({ profile_id: i + 1, name: `Linea ${i + 1}`, enabled: true, snapshot: s })),
} as unknown as OEEOverview);

let queries: QueryClient;
const open = () => {
    queries = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={queries}><MemoryRouter><OEEKioskPage /></MemoryRouter></QueryClientProvider>);
};

beforeEach(async () => {
    await i18n.changeLanguage('it');
    snapshot.mockReset();
});

it('judges each reading by its own target', async () => {
    snapshot.mockResolvedValue(answer([o()]));
    open();
    expect(await screen.findByText('Obiettivo raggiunto, 50%')).toBeTruthy();
    expect(screen.getByText("Sotto l'obiettivo, 85%")).toBeTruthy();
    expect(screen.getAllByText('Non misurato')).toHaveLength(2);
});

it('writes the window of all the lines in the language', async () => {
    snapshot.mockResolvedValue({ ...answer([o()]), rollup: o({ window_minutes: 90 }) });
    open();
    expect(await screen.findByText('Ultime 1,5 ore')).toBeTruthy();
});

it('says why a line has no figure, and gives it none', async () => {
    snapshot.mockResolvedValue(answer([o({ oee: null, availability: null, performance: null, known_minutes: 0, coverage: 0 })]));
    open();
    expect((await screen.findAllByText('Nessun dato')).length).toBeGreaterThan(0);
    expect(screen.getByText('–', { selector: 'p' })).toBeTruthy();
    expect(screen.queryByText("Sotto l'obiettivo, 85%")).toBeNull();
});

it('keeps the last figures when the server does not answer, and says from when they are', async () => {
    snapshot.mockResolvedValueOnce(answer([o()])).mockRejectedValue(new Error('no answer'));
    open();
    await screen.findByText('Linea 1');
    await act(() => queries.refetchQueries());
    await waitFor(() => expect(screen.getByText(/^Dati fermi alle/)).toBeTruthy());
    expect(screen.getByText('Linea 1')).toBeTruthy();
});

it('lists one row of lines at a time where the screen is not high', async () => {
    window.innerWidth = 1280;
    window.innerHeight = 720;
    snapshot.mockResolvedValue(answer(Array.from({ length: 5 }, () => o())));
    open();
    expect(await screen.findByText('Pagina 1 di 2')).toBeTruthy();
    expect(screen.getAllByRole('listitem')).toHaveLength(4);
});
