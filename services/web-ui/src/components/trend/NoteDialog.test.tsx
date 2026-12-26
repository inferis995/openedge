import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeAll, describe, expect, it, vi } from 'vitest';
import { historyApi } from '@/api/history';
import i18n from '@/i18n';
import { NoteDialog } from './NoteDialog';

describe('a note', () => {
    beforeAll(async () => { await i18n.changeLanguage('it'); });

    it('says beside the field what is missing or wrong, and goes there', async () => {
        const create = vi.spyOn(historyApi.notes, 'create').mockResolvedValue({ id: 1 } as never);
        const onSaved = vi.fn(), at = Date.UTC(2026, 11, 23, 8);
        render(
            <QueryClientProvider client={new QueryClient()}>
                <NoteDialog draft={{ start: at, end: null, tagId: null }} tz="Europe/Rome" pens={[]} onClose={vi.fn()} onSaved={onSaved} />
            </QueryClientProvider>);
        const save = screen.getByRole('button', { name: 'Salva nota' });
        const text = screen.getByLabelText('Testo'), end = screen.getByLabelText(/Fino a/);

        fireEvent.click(save);
        expect(text.getAttribute('aria-invalid')).toBe('true');
        expect(screen.getByRole('alert').textContent).toBe('Scrivi cosa è successo');
        expect(document.activeElement).toBe(text);

        fireEvent.change(text, { target: { value: 'cambio filtro' } });
        fireEvent.change(end, { target: { value: '2026-12-23T08:00:00' } });
        fireEvent.click(save);
        expect(text.getAttribute('aria-invalid')).toBe('false');
        expect(document.activeElement).toBe(end);
        expect(create).not.toHaveBeenCalled();

        fireEvent.change(end, { target: { value: '2026-12-23T10:00:00' } });
        fireEvent.click(save);
        await waitFor(() => expect(onSaved).toHaveBeenCalled());
        expect(create).toHaveBeenCalledWith({ tag_id: null, start: at, end: at + 3600e3, body: 'cambio filtro' });
    });
});
