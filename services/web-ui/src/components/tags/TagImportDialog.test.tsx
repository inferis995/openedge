import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import i18n from '@/i18n';
import { tagsApi, type TagSheetImportResult } from '@/api/tags';
import TagImportDialog from './TagImportDialog';

const answer = (more: Partial<TagSheetImportResult>): TagSheetImportResult => ({
    rows: [], problems: [], columns: ['alias', 'code', 'data_type'], created: 0, updated: 0, unchanged: 0, invalid: 0, applied: false, ...more,
});
const file = new File(['x'], 'tag.csv', { type: 'text/csv' });

function drop() {
    render(<QueryClientProvider client={new QueryClient()}><TagImportDialog open onOpenChange={() => {}} gatewayId={2} driverType="S7" /></QueryClientProvider>);
    fireEvent.change(document.querySelector('input[type=file]')!, { target: { files: [file] } });
}

beforeEach(() => i18n.changeLanguage('it'));
afterEach(() => vi.restoreAllMocks());

it('says what is wrong row by row, with the names of the form', async () => {
    vi.spyOn(tagsApi, 'importSheet').mockResolvedValue(answer({
        invalid: 5, problems: [{ line: 1, code: 'unknown_column', value: 'Colore' }],
        rows: [
            { line: 2, alias: 'a', address: 'DB1.DBD0', data_type: 'REAL', action: 'invalid', problems: [{ line: 2, field: 'historize_min_interval_ms', code: 'ambiguous_number', value: '1.234' }] },
            { line: 3, alias: 'b', address: 'DB1.DBD0', data_type: 'REAL', action: 'invalid', problems: [{ line: 3, field: 'code', code: 'duplicate_address', value: '2' }] },
            { line: 4, alias: 'c', address: 'X', data_type: 'REAL', action: 'invalid', problems: [{ line: 4, field: 'code', code: 'invalid', value: 'address: not an S7 address' }] },
            { line: 5, alias: 'd', address: 'DB1.DBD4', data_type: 'REAL', action: 'invalid', problems: [{ line: 5, field: 'historize_min_interval_ms', code: 'out_of_range', min: 0, max: 86_400_000, value: 'too long' }] },
            { line: 6, alias: 'e', address: 'DB1.DBX8.0', data_type: 'BOOL', action: 'invalid', problems: [{ line: 6, code: 'invalid', value: 'a BOOL has no limits' }] },
        ],
    }));
    drop();
    expect(await screen.findByText('Intervallo minimo: «1.234» si può leggere in due modi. Scrivilo senza separatore delle migliaia')).toBeTruthy();
    expect(screen.getByText('Indirizzo già usato alla riga 2 di questo file')).toBeTruthy();
    expect(screen.getByText('Indirizzo: il server non lo accetta: not an S7 address')).toBeTruthy();
    expect(screen.getByText('Intervallo minimo: da 0 a 86400')).toBeTruthy();
    expect(screen.getByText('Il server non lo accetta: a BOOL has no limits')).toBeTruthy();
    expect(screen.getByText('Colonna «Colore» non riconosciuta: viene ignorata')).toBeTruthy();
    expect((screen.getByRole('button', { name: /^Importa 0/ }) as HTMLButtonElement).disabled).toBe(true);
});

it('names what changes and then writes it', async () => {
    const send = vi.spyOn(tagsApi, 'importSheet').mockResolvedValueOnce(answer({
        updated: 1, rows: [{ line: 2, alias: 'a', address: 'DB1.DBD0', data_type: 'REAL', action: 'update', changes: ['eu_unit', 'write_access'] }],
    })).mockResolvedValue(answer({ updated: 1, applied: true }));
    drop();
    expect(await screen.findByText('Cambia: Unità, Chi può scrivere')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Importa 1 tag' }));
    await waitFor(() => expect(send).toHaveBeenLastCalledWith(2, file, true));
});
