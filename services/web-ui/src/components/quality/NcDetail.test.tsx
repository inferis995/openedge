import { afterEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import i18n from '@/i18n';
import { DispositionEditor } from './NcDetail';

afterEach(() => vi.restoreAllMocks());

it('does not propose a disposition with a figure it cannot read', async () => {
    await i18n.changeLanguage('it');
    const nc = { id: 1, qty_affected: 20, unit_cost: 3 } as Parameters<typeof DispositionEditor>[0]['nc'];
    render(<QueryClientProvider client={new QueryClient()}><MemoryRouter><DispositionEditor nc={nc} currency="EUR" onDone={() => {}} /></MemoryRouter></QueryClientProvider>);
    const cost = screen.getByRole('textbox', { name: 'Costo' }) as HTMLInputElement;
    const propose = screen.getByRole('button', { name: i18n.t('qnc.propose') }) as HTMLButtonElement;
    expect(propose.disabled).toBe(false);
    fireEvent.change(cost, { target: { value: '1.500' } });
    expect(cost.value).toBe('1.500');
    expect(screen.getByRole('alert').textContent).toMatch(/senza separare le migliaia/);
    expect(propose.disabled).toBe(true);
    fireEvent.change(cost, { target: { value: '1500,5' } });
    expect(screen.queryByRole('alert')).toBeNull();
    expect(propose.disabled).toBe(false);
});
