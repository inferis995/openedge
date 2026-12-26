import { useState } from 'react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import '@testing-library/jest-dom/vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { historyApi, type HistoryReport } from '@/api/history';
import { chartTheme } from '@/hooks/useChartTheme';
import i18n from '@/i18n';
import { AnalysisPanel, type AnalysisPanelProps, type AnalysisView } from './AnalysisPanel';

vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });

const H = 3600e3, from = Date.parse('2026-12-23T21:00:00Z'), to = from + 8 * H;
const base = {
    code: '', path: 'Sede / Forno', decimals: 1, historize: true, source: 'raw', readings: 100, bad_readings: 0, uncertain_readings: 0,
    good_seconds: 28_800, bad_seconds: 0, known_seconds: 28_800, percent_good: 100, longest_silence_seconds: 60, sample_average: 1,
};
const report = {
    start: from, end: to, tz: 'Europe/Rome', interval: '1h', times: [0, 1, 2, 3].map((i) => from + i * H),
    tags: [
        {
            ...base, id: 1, name: 'temperatura', data_type: 'REAL', unit: '°C', line: 'linear', average: 60, stddev: 2, min: 50, min_at: from + H, max: 70, max_at: from + 2 * H,
            range: 20, delta: 1, increase: 900, integral: 480, slope_per_hour: 0.1, r2: 0.1, percentiles: { p5: 51, p25: 55, p50: 60, p75: 65, p95: 69 },
            histogram: { edges: [50, 60, 70], hours: [2, 6] }, trace: [50, 55, 60, 65], limits: [{ name: 'high', value: 65, above: true, seconds: 3600, percent: 12.5, times: 2, longest_seconds: 3000 }],
        },
        {
            ...base, id: 2, name: 'pompa', data_type: 'BOOL', unit: '', line: 'step', value_labels: { 0: 'Ferma', 1: 'In marcia' }, average: 0.75, stddev: 0.4, min: 0, min_at: from, max: 1, max_at: from + H,
            range: 1, delta: 1, increase: 3, integral: 6, slope_per_hour: 0, r2: 0, trace: [0, 1, 1, 1],
            states: [{ value: 1, label: 'In marcia', seconds: 21_600, percent: 75, entries: 3, longest_seconds: 14_400 }, { value: 0, label: 'Ferma', seconds: 7200, percent: 25, entries: 3, longest_seconds: 3600 }],
        },
    ],
    correlations: [{ a: 1, b: 2, r: 0.93, points: 4, best_lag_seconds: 0, best_r: 0.93 }],
} as unknown as HistoryReport;

function Panel({ first, ...rest }: { first: AnalysisView } & Partial<AnalysisPanelProps>) {
    const [view, setView] = useState(first);
    return <AnalysisPanel pens={[{ id: 1, color: 'red' }, { id: 2, color: 'blue' }]} period={{ from, to }} tz="Europe/Rome" view={view} onViewChange={setView} {...rest} />;
}
const show = (first: AnalysisView, rest: Partial<AnalysisPanelProps> = {}) => {
    const client = new QueryClient({ defaultOptions: { queries: { retryDelay: 0 } } });
    const ui = (more: Partial<AnalysisPanelProps> = {}) => <QueryClientProvider client={client}><Panel first={first} {...rest} {...more} /></QueryClientProvider>;
    const r = render(ui());
    return { again: (more: Partial<AnalysisPanelProps>) => r.rerender(ui(more)) };
};
let ask: ReturnType<typeof vi.spyOn>;

beforeEach(async () => {
    vi.restoreAllMocks();
    localStorage.clear();
    await i18n.changeLanguage('it');
    ask = vi.spyOn(historyApi, 'analysis').mockResolvedValue(report);
});
afterEach(() => vi.useRealTimers());

describe('AnalysisPanel', () => {
    it('asks once for all its views', async () => {
        const onInstant = vi.fn();
        show('stats', { onInstant });
        const row = (await screen.findByText('temperatura')).closest('tr') as HTMLElement;
        expect(within(row).getByText('60,0')).toBeInTheDocument();
        fireEvent.click(within(row).getByRole('button', { name: '24/12 00:00:00' }));
        expect(onInstant).toHaveBeenCalledWith(from + 2 * H);

        fireEvent.click(screen.getByRole('radio', { name: 'Distribuzione' }));
        expect(screen.getByText(/Per metà del tempo è stato tra 55,0\s°C e 65,0\s°C\./)).toBeInTheDocument();
        expect(screen.getByText(/^Tra 60 e 70\s°C: 6 h, 75% del tempo$/)).toBeInTheDocument();

        fireEvent.click(screen.getByRole('radio', { name: 'Stati' }));
        const running = screen.getByText('In marcia').closest('tr') as HTMLElement;
        expect([...running.querySelectorAll('td')].map((c) => c.textContent)).toEqual(['In marcia', '6 h', '75%', '3', '4 h']);

        fireEvent.click(screen.getByRole('radio', { name: 'Confronto' }));
        expect(screen.getByText('Si muovono insieme')).toBeInTheDocument();
        expect(screen.getByText(/Correlazione 0,93 su 4 punti, uno ogni 1 ora/)).toBeInTheDocument();
        expect(ask).toHaveBeenCalledTimes(1);
    });
    it('gives a state the colour of its band in the chart', async () => {
        show('states', { pens: [{ id: 2, color: chartTheme(false).series[3] }] });
        const swatch = async (state: string) => (await screen.findByText(state)).querySelector('span') as HTMLElement;
        expect(await swatch('In marcia')).toHaveStyle({ backgroundColor: chartTheme(false).series[3] });
        expect(await swatch('Ferma')).toHaveStyle({ backgroundColor: chartTheme(false).muted });
    });
    it('does not give the place of a text among the texts for its value', async () => {
        const recipe = { ...base, id: 3, name: 'ricetta', data_type: 'STRING', unit: '', line: 'step', states: [{ value: 3, seconds: 60, percent: 100, entries: 1, longest_seconds: 60 }] };
        ask.mockResolvedValue({ ...report, tags: [recipe], correlations: [] } as unknown as HistoryReport);
        show('states', { pens: [{ id: 3, color: 'red' }] });
        expect(await screen.findByText('(vuoto)')).toBeInTheDocument();
    });
    it('measures against a threshold typed there', async () => {
        show('limits');
        expect(await screen.findByText('allarme alto')).toBeInTheDocument();
        fireEvent.change(screen.getByLabelText('Valore, °C'), { target: { value: 'tanto' } });
        fireEvent.click(screen.getByRole('button', { name: 'Aggiungi soglia' }));
        expect(screen.getByRole('alert')).toHaveTextContent('Scrivi un numero');
        fireEvent.change(screen.getByLabelText('Valore, °C'), { target: { value: '62,5' } });
        fireEvent.click(screen.getByRole('button', { name: 'Aggiungi soglia' }));
        await waitFor(() => expect(ask).toHaveBeenCalledTimes(2));
        expect(ask.mock.calls[1][0]).toMatchObject({ limits: { 1: [{ value: 62.5, above: true }] } });
    });
    it('says what went wrong, and tries again', async () => {
        ask.mockRejectedValueOnce(new Error('database lento')).mockRejectedValueOnce(new Error('database lento'));
        show('stats');
        expect(await screen.findByText('database lento')).toBeInTheDocument();
        fireEvent.click(screen.getByRole('button', { name: 'Riprova' }));
        expect(await screen.findByText('temperatura')).toBeInTheDocument();
    });
    it('does not ask again for every second that passes', async () => {
        const { again } = show('stats');
        await screen.findByText('temperatura');
        vi.useFakeTimers();
        again({ period: { from: from + 1000, to: to + 1000 } });
        again({ period: { from: from + 2000, to: to + 2000 } });
        expect(ask).toHaveBeenCalledTimes(1);
        await act(() => vi.advanceTimersByTimeAsync(61_000));
        expect(ask).toHaveBeenCalledTimes(2);
        expect(ask.mock.calls[1][0]).toMatchObject({ start: from + 2000, end: to + 2000 });
        // Another period is asked for at once.
        again({ period: { from: from - H, to: to - H } });
        await act(() => vi.advanceTimersByTimeAsync(10));
        expect(ask).toHaveBeenCalledTimes(3);
    });
});
