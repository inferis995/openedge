import { afterEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import i18n from '@/i18n';
import { haccpApi, type PointStatus } from '@/api/compliance';
import HaccpReadingPage from './HaccpReadingPage';

afterEach(() => vi.restoreAllMocks());

it('says why a reading cannot be recorded, and records the one that can', async () => {
    await i18n.changeLanguage('it');
    const point = { ccp: { id: 3, name: 'Cella', unit: 'ppm', limit_max: 2000, enabled: true }, due: true } as PointStatus;
    vi.spyOn(haccpApi, 'status').mockResolvedValue({ points: [point], actions_required: [], esignature: false });
    const reading = vi.spyOn(haccpApi, 'reading').mockResolvedValue({ record: { within: true } } as Awaited<ReturnType<typeof haccpApi.reading>>);
    render(<QueryClientProvider client={new QueryClient()}><MemoryRouter><HaccpReadingPage /></MemoryRouter></QueryClientProvider>);
    fireEvent.click(await screen.findByRole('button', { name: /Cella/ }));
    const field = screen.getByLabelText(i18n.t('vx.reading.value'));
    const save = screen.getByRole('button', { name: 'Registra' }) as HTMLButtonElement;
    // The minus alone, from its own key, is a number being written.
    fireEvent.change(field, { target: { value: '-' } });
    expect(screen.queryByRole('alert')).toBeNull();
    fireEvent.change(field, { target: { value: '1.500' } });
    expect(screen.getByRole('alert').textContent).toMatch(/senza separare le migliaia/);
    expect(save.disabled).toBe(true);
    fireEvent.change(field, { target: { value: '1500,5' } });
    fireEvent.click(save);
    await waitFor(() => expect(reading).toHaveBeenCalledWith(3, 1500.5, ''));
});
