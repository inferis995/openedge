import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import i18n from '@/i18n';
import { historyApi } from '@/api/history';
import { tagsApi } from '@/api/tags';
import type { CreateTagDto, Gateway, Tag } from '@/types';
import { NEW_TAG } from '../tagFields';
import { TagFormDialog } from './TagFormDialog';

const create = vi.spyOn(tagsApi, 'create'), update = vi.spyOn(tagsApi, 'update');
const GATEWAY = { id: 7, area_id: 1, name: 'Linea 1', driver_type: 'S7', connection_config: {}, scan_rate_ms: 1000, enabled: true } as Gateway;

function open(editing: Tag | null, prefill?: Partial<CreateTagDto>) {
    render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <MemoryRouter>
                <TagFormDialog editing={editing} prefill={prefill} gateway={GATEWAY} forecastAvailable={false} onClose={() => { /* stays */ }} onChanged={() => { /* none */ }} />
            </MemoryRouter>
        </QueryClientProvider>,
    );
    fireEvent.click(screen.getByRole('button', { name: /^Storico/ }));
}

const tag = {
    ...NEW_TAG, rev: 1, id: 1, gateway_id: 7, code: 'DB1.DBD0', alias: 'forno', data_type: 'REAL', eu_unit: '°C',
    historize: true, historize_mode: 'change', historize_deadband: 0, historize_min_interval_ms: 0, historize_max_interval_s: null, trend_line: 'auto',
} as Tag;

describe('the history in the form of a tag', () => {
    beforeEach(async () => {
        await i18n.changeLanguage('it');
        create.mockReset().mockResolvedValue(tag);
        update.mockReset().mockResolvedValue(tag);
        vi.spyOn(historyApi.storage, 'list').mockResolvedValue({
            tags: [], total: 0, default_max_interval_s: 900, retention_days: 365, readings_24h: 0, historized: 0,
        });
    });

    it('is saved with the names the server reads', async () => {
        open(tag);
        expect(await screen.findByText('Salva quando cambia, e comunque ogni 15 minuti.')).toBeTruthy();
        // A deadband of zero is zero: it used to be shown, and saved, as 0.1.
        expect(screen.getByLabelText('Variazione minima')).toHaveProperty('value', '');
        fireEvent.change(screen.getByLabelText('Variazione minima'), { target: { value: '0,5' } });
        fireEvent.click(screen.getByRole('button', { name: i18n.t('tagsPage.update_submit') }));
        await waitFor(() => expect(update).toHaveBeenCalled());
        expect(update).toHaveBeenCalledWith(1, { historize_deadband: 0.5, rev: 1 });
    });

    it('is on for a new tag, whatever it was filled with', async () => {
        open(null, { code: 'DB1.DBX0.0', alias: 'Level', data_type: 'BOOL', gateway_id: 7 });
        fireEvent.click(screen.getByRole('button', { name: i18n.t('tagsPage.create_submit') }));
        await waitFor(() => expect(create).toHaveBeenCalled());
        expect(create.mock.calls[0][0]).toEqual({ gateway_id: 7, alias: 'Level', code: 'DB1.DBX0.0', data_type: 'BOOL', historize: true });
    });

    it('cannot be saved while it is wrong', () => {
        open(tag);
        fireEvent.click(screen.getByLabelText(/A intervalli/));
        fireEvent.change(screen.getByLabelText('Una lettura ogni'), { target: { value: '' } });
        fireEvent.click(screen.getByRole('button', { name: i18n.t('tagsPage.update_submit') }));
        expect(update).not.toHaveBeenCalled();
        expect(document.activeElement).toBe(screen.getByLabelText('Una lettura ogni'));
    });
});
