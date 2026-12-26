import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, expect, it, vi } from 'vitest';
import { reportsApi } from '@/api/reports';
import i18n from '@/i18n';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import SchedulesTab from './SchedulesTab';

vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });

beforeEach(async () => {
    await i18n.changeLanguage('it');
    useAuthStore.setState({ user: { id: 1, username: 'x', role: 'admin', org_id: 2 } as never });
    useNavigationStore.setState({ selectedOrgId: 2 });
    vi.spyOn(reportsApi, 'meta').mockResolvedValue({ aggregates: [], preset_calendars: {}, shipped_templates: {}, server_timezone: 'UTC' });
    vi.spyOn(reportsApi, 'recipients').mockResolvedValue([]);
    vi.spyOn(reportsApi, 'settings').mockResolvedValue({ timezone: '' } as never);
    vi.spyOn(reportsApi, 'schedules').mockResolvedValue([]);
    vi.spyOn(reportsApi, 'templates').mockResolvedValue([{ id: 5, name: 'Turni' } as never]);
    vi.spyOn(reportsApi, 'saveSchedule').mockReset().mockResolvedValue({} as never);
});

async function newSchedule() {
    render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <SchedulesTab onTemplates={() => {}} />
        </QueryClientProvider>,
    );
    fireEvent.click(await screen.findByRole('button', { name: 'Nuova programmazione' }));
    const form = within(await screen.findByRole('dialog'));
    return { form, save: form.getByRole('button', { name: 'Salva programmazione' }) };
}

it('marks a missing name instead of sending the schedule', async () => {
    const { form, save } = await newSchedule();
    fireEvent.click(save);
    const name = form.getByLabelText('Nome');
    expect(form.getByText('Scrivi un nome.')).toBeTruthy();
    expect(document.activeElement).toBe(name);
    expect(reportsApi.saveSchedule).not.toHaveBeenCalled();

    fireEvent.change(name, { target: { value: 'Ogni mattina' } });
    fireEvent.click(save);
    await waitFor(() => expect(reportsApi.saveSchedule).toHaveBeenCalledWith(expect.objectContaining({ name: 'Ogni mattina', template_id: 5 })));
});

it('says in words what else is wrong, and goes to the first of it', async () => {
    const { form, save } = await newSchedule();
    const type = (label: string | RegExp, value: string) => fireEvent.change(form.getByLabelText(label), { target: { value } });
    type('Nome', 'Ogni mattina');
    type('Si ripete', 'custom');
    type('Espressione cron', '0 25 * * *');
    type('Altri indirizzi', 'mario');
    fireEvent.click(form.getByLabelText('PDF'));
    fireEvent.click(form.getByLabelText('Excel'));
    fireEvent.click(save);
    expect(document.activeElement).toBe(form.getByLabelText('Espressione cron'));
    expect(form.getByText(/Servono cinque campi/)).toBeTruthy();
    expect(form.getByText('"mario" non è un indirizzo email.')).toBeTruthy();
    expect(form.getByText('Scegli almeno un tipo di file.')).toBeTruthy();
    expect(reportsApi.saveSchedule).not.toHaveBeenCalled();
});

it('covers the last day that is chosen', async () => {
    const { form, save } = await newSchedule();
    const type = (label: string | RegExp, value: string) => fireEvent.change(form.getByLabelText(label), { target: { value } });
    type('Nome', 'Novembre');
    type('Periodo coperto', 'custom');
    type('Dal', '2026-11-01');
    type('Al', '2026-11-30');
    expect(form.getByLabelText('Al')).toHaveProperty('value', '2026-11-30');
    fireEvent.click(save);
    await waitFor(() => expect(reportsApi.saveSchedule).toHaveBeenCalledWith(expect.objectContaining({
        period: expect.objectContaining({ kind: 'custom', from: '2026-11-01', to: '2026-12-01' }),
    })));
});
