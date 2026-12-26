import type { ComponentProps } from 'react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { toast } from 'sonner';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import i18n from '@/i18n';
import { systemApi } from '@/api/system';
import HistoryRetentionCard from './HistoryRetentionCard';

vi.mock('@/api/system', () => ({ systemApi: { updateSettings: vi.fn().mockResolvedValue(undefined), getSettings: vi.fn().mockResolvedValue({}) } }));

const show = (props: ComponentProps<typeof HistoryRetentionCard>) => render(
    <QueryClientProvider client={new QueryClient()}><MemoryRouter><HistoryRetentionCard {...props} /></MemoryRouter></QueryClientProvider>,
);
const field = () => screen.getByRole('spinbutton');
const save = () => screen.getByRole('button', { name: /salva|save/i });

describe('the history of the installation', () => {
    beforeEach(async () => {
        await i18n.changeLanguage('it');
        vi.mocked(systemApi.updateSettings).mockClear();
    });

    it('saves a longer window straight away', async () => {
        show({ current: '365', longest: '600' });
        fireEvent.change(field(), { target: { value: '730' } });
        fireEvent.click(save());
        await waitFor(() => expect(systemApi.updateSettings).toHaveBeenCalledWith({ historian_retention_days: 730 }));
    });

    it.each([
        ['365', '90', /si conservano per 365 giorni\. Con 90 giorni/], ['0', '3650', /si conservano per sempre\. Con 3650 giorni/],
    ])('asks before going from %s to %s days', async (from, to, says) => {
        show({ current: from, longest: '600' });
        fireEvent.change(field(), { target: { value: to } });
        fireEvent.click(save());
        const dialog = await screen.findByRole('dialog');
        expect(dialog.textContent).toMatch(says);
        expect(systemApi.updateSettings).not.toHaveBeenCalled();
        fireEvent.click(dialog.querySelectorAll('button')[1]);
        await waitFor(() => expect(systemApi.updateSettings).toHaveBeenCalledWith({
            historian_retention_days: Number(to), confirm_retention_reduction: true,
        }));
    });

    it('cannot be saved while the current window is unknown', () => {
        show({});
        expect(field()).toHaveProperty('disabled', true);
        // Nor does it say "never" of a time that is not known.
        expect(screen.queryByRole('combobox')).toBeNull();
        expect(save()).toHaveProperty('disabled', true);
    });

    it('sets the longest time between two readings, in the unit it is written in', async () => {
        vi.mocked(systemApi.getSettings).mockResolvedValue({ historian_max_interval_s: '3600' } as never);
        const done = vi.spyOn(toast, 'success');
        show({ current: '365', longest: '600' });
        expect(screen.getByDisplayValue('10')).toBeTruthy();
        fireEvent.change(screen.getByDisplayValue('minuti'), { target: { value: 'h' } });
        fireEvent.change(screen.getByDisplayValue('10'), { target: { value: '1' } });
        fireEvent.click(save());
        await waitFor(() => expect(systemApi.updateSettings).toHaveBeenCalledWith({ historian_max_interval_s: 3600 }));
        await waitFor(() => expect(done).toHaveBeenCalled());
    });

    it('does not say saved when the server left it as it was', async () => {
        vi.mocked(systemApi.getSettings).mockResolvedValue({} as never);
        const failed = vi.spyOn(toast, 'error');
        show({ current: '365', longest: '600' });
        fireEvent.change(screen.getByLabelText('Valore che non cambia'), { target: { value: 'never' } });
        fireEvent.click(save());
        await waitFor(() => expect(systemApi.updateSettings).toHaveBeenCalledWith({ historian_max_interval_s: 0 }));
        await waitFor(() => expect(failed).toHaveBeenCalled());
    });
});
