import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, expect, it, vi } from 'vitest';
import { calcApi, type CalculatedTag } from '@/api/calc';
import i18n from '@/i18n';
import { useAuthStore } from '@/stores/useAuthStore';
import CalculatedTagsPage from './CalculatedTagsPage';

vi.mock('@/api/calc', async (original) => ({
    ...await original<object>(),
    calcApi: { list: vi.fn(), update: vi.fn(), create: vi.fn(), test: vi.fn(), remove: vi.fn(), dependencies: vi.fn() },
}));
vi.mock('@/api/areas', () => ({ areasApi: { getAll: vi.fn().mockResolvedValue([{ id: 3, site_id: 1, name: 'Reparto' }]) } }));
vi.mock('@/api/sites', () => ({ sitesApi: { getAll: vi.fn().mockResolvedValue([{ id: 1, name: 'Sede' }]) } }));
vi.mock('@/components/calc/ExpressionEditor', async () => {
    const { useEffect } = await import('react');
    return { ExpressionEditor: ({ onResult }: { onResult: (ok: boolean) => void }) => { useEffect(() => onResult(true), [onResult]); return null; } };
});

const tag = {
    tag_id: 9, alias: 'potenza_media', unit: 'kW', decimals: 1, historize: true, deadband: 0.5, gateway_id: 1, area_id: 3, area_name: 'Reparto', site_name: 'Sede',
    asset_id: null, expression: 'avg(potenza, "15m")', inputs: [], trigger: 'on_change', period_ms: 0, enabled: true, description: '', updated_at: '',
    status: { last_value: 1, last_quality: 0, last_eval_at: null, last_error: '', evaluations: 1 },
} as CalculatedTag;

beforeEach(async () => {
    await i18n.changeLanguage('it');
    useAuthStore.setState({ user: { id: 1, username: 'x', role: 'admin' } as never });
    vi.mocked(calcApi.list).mockResolvedValue([tag]);
    vi.mocked(calcApi.update).mockResolvedValue(tag as never);
});

it('leaves how a calculated tag is stored as it was set on the storage page', async () => {
    render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <MemoryRouter><CalculatedTagsPage /></MemoryRouter>
        </QueryClientProvider>,
    );
    fireEvent.click((await screen.findAllByRole('button', { name: /Modifica/ }))[0]);
    fireEvent.click(await screen.findByRole('button', { name: i18n.t('common.save') }));
    await waitFor(() => expect(calcApi.update).toHaveBeenCalledWith(9, expect.objectContaining({ alias: 'potenza_media', historize: true, deadband: 0.5 })));
});
