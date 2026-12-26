import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { AxiosError } from 'axios';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { customKPIsApi, type CustomKPI } from '@/api/customKPIs';
import { tagsApi } from '@/api/tags';
import i18n from '@/i18n';
import CustomKPIsPage from './CustomKPIsPage';

vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });

const kpi = (over: Partial<CustomKPI> = {}): CustomKPI => ({
    id: 1, name: 'Aria compressa', tag_id: 7, tag_alias: 'Portata aria', aggregation: 'avg', period: 'day', window_minutes: 1440, unit: 'm³/h',
    multiplier: 1, good_when: 'down', target_value: 1200, active: true,
    current: { value: 1350.5, previous: null, delta_pct: null, unit: 'm³/h', decimals: 1, from: '', to: '', coverage: 100 },
    ...over,
});

beforeEach(async () => {
    await i18n.changeLanguage('it');
    vi.spyOn(tagsApi, 'getAllWithHierarchy').mockResolvedValue([]);
    vi.spyOn(customKPIsApi, 'create').mockReset().mockResolvedValue({ id: 2 });
    vi.spyOn(customKPIsApi, 'update').mockReset().mockResolvedValue();
});

function show(...kpis: CustomKPI[]) {
    vi.spyOn(customKPIsApi, 'list').mockResolvedValue(kpis);
    render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <MemoryRouter><CustomKPIsPage /></MemoryRouter>
        </QueryClientProvider>,
    );
}

describe('the KPIs', () => {
    it('shows what each is worth now, as Italian writes numbers', async () => {
        show(kpi());
        const row = within((await screen.findByText('Aria compressa')).closest('tr') as HTMLElement);
        expect(row.getByText(/1350,5/)).toBeTruthy();
        expect(row.getByText('Al massimo')).toBeTruthy();
        expect(row.getByText('Portata aria')).toBeTruthy();
    });

    it('marks the missing name and tag, goes to the first and sends nothing', async () => {
        show();
        fireEvent.click((await screen.findAllByRole('button', { name: 'Nuovo KPI' }))[0]);
        const form = within(await screen.findByRole('dialog'));
        fireEvent.click(form.getByRole('button', { name: 'Crea KPI' }));
        expect(form.getByLabelText('Nome').getAttribute('aria-invalid')).toBe('true');
        expect(form.getByLabelText('Tag').getAttribute('aria-invalid')).toBe('true');
        expect(document.activeElement).toBe(form.getByLabelText('Nome'));
        expect(customKPIsApi.create).not.toHaveBeenCalled();
    });

    it('goes back to the name when it is taken', async () => {
        show();
        vi.mocked(customKPIsApi.create).mockRejectedValue(new AxiosError('', undefined, undefined, {}, { status: 409, data: { code: 'name_taken' } } as never));
        vi.spyOn(tagsApi, 'getAllWithHierarchy').mockResolvedValue([{ id: 7, code: 'aria', alias: 'Portata aria', data_type: 'REAL' } as never]);
        fireEvent.click((await screen.findAllByRole('button', { name: 'Nuovo KPI' }))[0]);
        const form = within(await screen.findByRole('dialog'));
        await form.findByRole('option', { name: /Portata aria/ });
        fireEvent.change(form.getByLabelText('Nome'), { target: { value: 'Aria compressa' } });
        fireEvent.change(form.getByLabelText('Tag'), { target: { value: '7' } });
        fireEvent.click(form.getByRole('button', { name: 'Crea KPI' }));
        expect(await form.findByText("C'è già un KPI con questo nome.")).toBeTruthy();
        expect(document.activeElement).toBe(form.getByLabelText('Nome'));
    });

    it('changes one, reading the target as it was typed', async () => {
        show(kpi());
        fireEvent.pointerDown(await screen.findByRole('button', { name: /Aria compressa/ }), { button: 0, ctrlKey: false });
        fireEvent.click(await screen.findByRole('menuitem', { name: 'Modifica' }));
        const form = within(await screen.findByRole('dialog'));
        fireEvent.change(form.getByLabelText(/^Al massimo/i), { target: { value: '1150,5' } });
        fireEvent.click(form.getByRole('button', { name: 'Salva modifiche' }));
        await waitFor(() => expect(customKPIsApi.update).toHaveBeenCalledWith(1, expect.objectContaining({ target_value: 1150.5, tag_id: 7, period: 'day' })));
    });
});
