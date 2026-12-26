import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render, screen } from '@testing-library/react';
import ReactECharts from 'echarts-for-react';
import { beforeEach, expect, it, vi } from 'vitest';
import i18n from '@/i18n';
import { oeeApi, type OEEHistoryRow } from '@/api/dashboard';
import { OEEHistoryChart } from './OEEHistoryChart';

vi.mock('@/api/dashboard', async (original) => ({ ...await original<object>(), oeeApi: { historyV2: vi.fn() } }));

const hour = (h: number, o: Partial<OEEHistoryRow> = {}) => ({
    bucket_start: `2026-06-01T0${h}:00:00Z`, bucket_end: `2026-06-01T0${h + 1}:00:00Z`, bucket_size: 'hour', date: '2026-06-01',
    oee: 60, availability: 80, performance: 75, quality: null, availability_source: 'tag', performance_source: 'tag', quality_source: 'none', planned_min: 60, known_min: 60, run_min: 48, downtime_min: 12, coverage: 100,
    pieces_produced: 40, pieces_good: null, notes: [], ...o,
} as OEEHistoryRow);

beforeEach(async () => { await i18n.changeLanguage('it'); });

it('leaves a hole where nothing is known, and tells why', async () => {
    vi.mocked(oeeApi.historyV2).mockResolvedValue({ tz: 'Europe/Rome', from: '2026-06-01T02:00:00+02:00', to: '2026-06-01T06:00:00+02:00', rows: [
        hour(0), hour(1, { oee: null, availability: null, performance: null, known_min: 0, coverage: 0 }), hour(2), hour(3),
    ] });
    render(<QueryClientProvider client={new QueryClient()}><OEEHistoryChart line={4} period="24h" target={85} /></QueryClientProvider>);
    expect(await screen.findByText('Obiettivo 85%')).toBeTruthy();
    // The quality has nothing to be measured with: no empty chart for it.
    expect(screen.getByText('Non misurato')).toBeTruthy();
    expect(screen.getAllByRole('img')).toHaveLength(3);
    const option = vi.mocked(ReactECharts).mock.calls[0][0].option as {
        series: { connectNulls: boolean; data: { value: [number, number | null] }[] }[]; tooltip: { formatter: (p: { dataIndex: number }[]) => string };
    };
    expect(option.series[0].connectNulls).toBe(false);
    expect(option.series[0].data.map((d) => d.value[1])).toEqual([60, null, 60, 60]);
    expect(option.tooltip.formatter([{ dataIndex: 1 }])).toContain('Nessun dato');
    expect(option.tooltip.formatter([{ dataIndex: 0 }])).toContain('lun 01/06, 02:00');
});
