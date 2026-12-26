import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import '@testing-library/jest-dom/vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { historyApi, type HistoryAnswer, type HistoryQuery, type HistorySeries, type Quality } from '@/api/history';
import i18n from '@/i18n';
import { ReadingsTable, type ReadingsTableProps } from './ReadingsTable';

type R = [number, number | null, Quality?];
const H = 3600e3, to = Date.parse('2026-12-24T05:00:00Z'), from = to - 48 * H;

const TAGS: Record<number, Partial<HistorySeries> & { all: R[] }> = {
    // One reading every eight hours, and an outage.
    1: { name: 'analisi', unit: 'mg/l', data_type: 'REAL', decimals: 1, all: [[from - 2 * H, 7.1], [from + 6 * H, 7.2], [from + 14 * H, null, 2], [from + 22 * H, 7.4, 1], [from + 30 * H, 7.5]] },
    2: { name: 'pompa', unit: '', data_type: 'BOOL', decimals: 0, value_labels: { 0: 'Ferma', 1: 'In marcia' }, all: [[from + 6 * H, 1], [from + 7 * H, 0]] },
    3: { name: 'veloce', unit: 'mm/s', data_type: 'REAL', decimals: 2, all: Array.from({ length: 120 }, (_, i): R => [to - 60_000 + i * 100, i]) },
};

/** Answers as the server does: readings oldest first, or a value for each hour. */
const server = async (q: HistoryQuery): Promise<HistoryAnswer> => {
    const start = Number(q.start), end = Number(q.end);
    return {
        start, end, now: to, tz: 'Europe/Rome',
        series: q.tag_ids.map((id) => {
            const { all, ...tag } = TAGS[id];
            const base = { id, code: '', path: '', historize: true, line: 'step', ...tag } as HistorySeries;
            if (q.mode === 'interval') {
                const times = Array.from({ length: 60 }, (_, i) => start + i * H);
                return { ...base, mode: 'interval', source: 'raw', times, columns: Object.fromEntries((q.functions ?? []).map((f) => [f, times.map((_, i) => (i === 1 ? null : i / 4))])) };
            }
            const inside = all.filter(([t]) => t >= start && t < end), given = inside.slice(0, q.limit);
            const before = all.filter(([t]) => t < start).pop();
            return {
                ...base, mode: 'raw', source: 'raw', times: given.map((r) => r[0]), columns: { value: given.map((r) => r[1]) }, quality: given.map((r) => r[2] ?? 0),
                ...(before && { before: { time: before[0], value: before[1], quality: before[2] ?? 0 } }),
                ...(inside.length > given.length && { truncated: true, next: inside[given.length][0] }),
            };
        }),
    };
};

function show(props: Partial<ReadingsTableProps> = {}) {
    const client = new QueryClient({ defaultOptions: { queries: { retryDelay: 0 } } });
    const ui = (more: Partial<ReadingsTableProps> = {}) => (
        <QueryClientProvider client={client}>
            <ReadingsTable pens={[{ id: 1, color: 'red' }]} period={{ from, to }} tz="Europe/Rome" {...props} {...more} />
        </QueryClientProvider>
    );
    const r = render(ui());
    return { again: (more: Partial<ReadingsTableProps>) => r.rerender(ui(more)) };
}
const rows = () => within(screen.getByRole('table')).getAllByRole('row').slice(1).map((r) => [...r.querySelectorAll('td')].map((c) => c.textContent?.replace(/\u00a0/g, ' ')));

vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
let ask: ReturnType<typeof vi.spyOn>;
beforeEach(async () => {
    vi.restoreAllMocks();
    await i18n.changeLanguage('it');
    ask = vi.spyOn(historyApi, 'query').mockImplementation(server);
    vi.spyOn(historyApi.storage, 'list').mockResolvedValue({ tags: [], total: 1, default_max_interval_s: 600, retention_days: 30, readings_24h: 0, historized: 1 });
});
afterEach(() => vi.useRealTimers());

describe('ReadingsTable', () => {
    it('says when each reading came, after how long, and until when there was none', async () => {
        const onInstant = vi.fn();
        show({ onInstant });
        await screen.findByRole('table');
        expect(rows()).toEqual([
            ['23/12/2026 12:00:00', '7,5', 'Valida', '8 h'],
            ['23/12/2026 04:00:00', '7,4', 'Incerta', '8 h'],
            ['22/12/2026 20:00:00', 'nessun dato', 'fino al 23/12/2026 04:00:00', '8 h'],
            ['22/12/2026 12:00:00', '7,2', 'Valida', '8 h'],
            ["All'inizio del periodo valeva 7,1, letto il 22/12/2026 04:00:00"],
        ]);
        fireEvent.click(screen.getByRole('button', { name: /23\/12\/2026 12:00:00/ }));
        expect(onInstant).toHaveBeenCalledWith(from + 30 * H);
        fireEvent.click(screen.getByRole('radio', { name: 'Dalla più vecchia' }));
        await waitFor(() => expect(rows()[0][0]).toMatch(/^All'inizio/));
    });
    it('puts the tags side by side, and one alone when it is chosen', async () => {
        show({ pens: [{ id: 1, color: 'red' }, { id: 2, color: 'blue', name: 'pompa' }] });
        await screen.findByRole('table');
        expect(rows()).toContainEqual(['22/12/2026 12:00:00', '7,2', 'In marcia']);
        expect(rows()).toContainEqual(['22/12/2026 13:00:00', '', 'Ferma']);
        // A pen that came without its name has it from the server.
        await screen.findByRole('option', { name: 'analisi' });
        fireEvent.change(screen.getByLabelText('Tag da vedere'), { target: { value: '2' } });
        await waitFor(() => expect(rows()[0]).toEqual(['22/12/2026 13:00:00', 'Ferma', 'Valida', '1 h']));
    });
    it('goes on a page at a time, in the period as it was', async () => {
        const { again } = show({ pens: [{ id: 3, color: 'red' }] });
        await screen.findByRole('table');
        expect(rows()).toHaveLength(50);
        expect(rows()[0]).toEqual(['24/12/2026 05:59:11,900', '119,00', 'Valida', '100 ms']);
        fireEvent.click(screen.getByRole('button', { name: /Più vecchie/ }));
        await waitFor(() => expect(rows()[0][1]).toBe('69,00'));
        const asked = ask.mock.calls.length;
        again({ period: { from: from + 120_000, to: to + 120_000 } });
        await act(async () => {});
        expect(ask.mock.calls).toHaveLength(asked);
        expect(rows()[0][1]).toBe('69,00');
        fireEvent.click(screen.getByRole('button', { name: /Più vecchie/ }));
        await waitFor(() => expect(rows()).toHaveLength(20));
        expect(screen.getByRole('button', { name: /Più vecchie/ })).toBeDisabled();
        // Back at the first page it is the period of the present.
        fireEvent.click(screen.getByRole('button', { name: /Più recenti/ }));
        await waitFor(() => expect(rows()).toHaveLength(50));
        fireEvent.click(screen.getByRole('button', { name: /Più recenti/ }));
        await waitFor(() => expect(Number((ask.mock.calls.at(-1)?.[0] as HistoryQuery).end)).toBe(to + 120_000));
        // Another period begins from its first page.
        again({ period: { from: from - 48 * H, to: from } });
        expect(await screen.findByText('Nessuna lettura in questo periodo')).toBeInTheDocument();
    });
    it('says what the value was when nothing was read', async () => {
        show({ period: { from: to - H, to } });
        expect(await screen.findByText('Nessuna lettura in questo periodo')).toBeInTheDocument();
        expect(screen.getByRole('listitem')).toHaveTextContent(/analisi: 7,5\s*mg\/l, letto il 23\/12\/2026 12:00:00/);
    });
    it('says when the period begins before the readings that are kept', async () => {
        const { again } = show();
        await screen.findByRole('table');
        expect(screen.queryByText(/si conservano/)).toBeNull();
        again({ period: { from: Date.now() - 30 * 24 * H - 60_000, to } });
        await waitFor(() => expect(historyApi.storage.list).toHaveBeenCalled());
        await act(async () => {});
        expect(screen.queryByText(/si conservano/)).toBeNull();
        again({ period: { from: Date.now() - 40 * 24 * H, to } });
        expect(await screen.findByText(/Le letture si conservano 30 giorni/)).toBeInTheDocument();
    });
    it('gives values at an interval, with the functions chosen', async () => {
        show();
        await screen.findByRole('table');
        fireEvent.click(screen.getByRole('radio', { name: 'A intervalli' }));
        expect(await screen.findByRole('columnheader', { name: 'Media nel tempo, mg/l' })).toBeInTheDocument();
        expect(ask.mock.calls.at(-1)?.[0]).toMatchObject({ mode: 'interval', interval: '15m', functions: ['average', 'min', 'max'] });
        fireEvent.change(screen.getByLabelText('Un valore ogni'), { target: { value: '1h' } });
        fireEvent.click(screen.getByRole('radio', { name: 'Dalla più vecchia' }));
        await waitFor(() => expect(ask.mock.calls.at(-1)?.[0]).toMatchObject({ interval: '1h' }));
        await waitFor(() => expect(rows().slice(0, 3)).toEqual([
            ['22/12/2026 06:00', '0,0', '0,0', '0,0'], ['22/12/2026 07:00', '–', '–', '–'], ['22/12/2026 08:00', '0,5', '0,5', '0,5'],
        ]));
        expect(screen.getByText(/50 righe di 60/)).toBeInTheDocument();
    });
    it('says why it could not be read, and tries again', async () => {
        ask.mockRejectedValueOnce(new Error('database lento')).mockRejectedValueOnce(new Error('database lento'));
        show();
        expect(await screen.findByText('database lento')).toBeInTheDocument();
        fireEvent.click(screen.getByRole('button', { name: 'Riprova' }));
        expect(await screen.findByRole('table')).toBeInTheDocument();
    });
});
