import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render, screen } from '@testing-library/react';
import type { ComponentProps } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { historyApi, type HistoryAnswer } from '@/api/history';
import i18n from '@/i18n';
import { Stage } from './chart/stage';
import { ChartNotices } from './ChartNotices';

const answer = {
    start: 0, end: 24 * 3600e3, now: 24 * 3600e3, tz: 'Europe/Rome',
    series: [{ id: 1, mode: 'raw', times: [1000], columns: { value: [5] } }],
} as unknown as HistoryAnswer;

const show = (p: Partial<ComponentProps<typeof ChartNotices>>) => render(
    <QueryClientProvider client={new QueryClient()}>
        <ChartNotices orgId={2} stage={new Stage()} ids={[1]} answer={answer} error={null} loading={false} settled fetching={false} offline={false} tz="Europe/Rome"
            onRetry={() => {}} onGo={() => {}} {...p} />
    </QueryClientProvider>,
);

describe('what the chart says over the curves', () => {
    beforeEach(async () => { await i18n.changeLanguage('it'); vi.spyOn(historyApi, 'range').mockResolvedValue({ first: null, last: null, tags: [] }); });
    afterEach(() => { vi.restoreAllMocks(); });

    it('is nothing when all is well', () => {
        const { container } = show({});
        expect(container.textContent).toBe('');
    });
    it('is that another period is being read, when that takes a while', async () => {
        show({ settled: false, fetching: true });
        expect(screen.queryByText('Leggo lo storico…')).toBeNull();
        expect(await screen.findByText('Leggo lo storico…')).toBeTruthy();
    });
    it('is why a period could not be read; of a renewal, how old the values are', () => {
        const error = new Error('troppi dati');
        const { unmount } = show({ error, settled: false });
        expect(screen.getByText(/Lo storico non si è potuto leggere. troppi dati/)).toBeTruthy();
        unmount();
        show({ error });
        expect(screen.getByText(/Non riesco ad aggiornare/)).toBeTruthy();
    });
    it('is how often it is asked for while nothing comes live', () => {
        show({ offline: true });
        expect(screen.getByText('Connessione persa: aggiorno ogni 3 min')).toBeTruthy();
    });
    it('is when the first reading was, with the year when the chart is of another one', async () => {
        const first = Date.UTC(new Date().getUTCFullYear(), 0, 14, 11);
        vi.mocked(historyApi.range).mockResolvedValue({ first, last: first, tags: [{ tag_id: 1, first, last: { time: first, value: 5 } }] } as never);
        show({ answer: { ...answer, series: [{ ...answer.series[0], times: [], columns: { value: [] } }] } });
        expect(await screen.findByText(new RegExp(`la prima è di 14/01/${new Date().getUTCFullYear()}, 12:00:00`))).toBeTruthy();
    });
});
