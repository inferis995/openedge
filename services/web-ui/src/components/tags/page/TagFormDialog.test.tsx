import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import i18n from '@/i18n';
import { historyApi } from '@/api/history';
import type { CreateTagDto, Tag } from '@/types';
import { TagFormDialog } from './TagFormDialog';

const create = vi.fn().mockResolvedValue(undefined), update = vi.fn().mockResolvedValue(undefined);

function open(editing: Tag | null, prefill?: Partial<CreateTagDto>) {
    render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <TagFormDialog open onOpenChange={() => { /* stays */ }} editing={editing} prefill={prefill} selectedGatewayId="7" selectedGatewayDriverType="S7"
                tags={[]} forecastAvailable={false} create={create} update={update} onAlarmsSaved={() => { /* none */ }} />
        </QueryClientProvider>,
    );
}

const tag = {
    id: 1, gateway_id: 7, code: 'DB1.DBD0', alias: 'forno', data_type: 'REAL', eu_unit: '°C',
    historize: true, historize_mode: 'change', historize_deadband: 0, historize_min_interval_ms: 0, historize_max_interval_s: null, trend_line: 'auto',
} as Tag;

describe('the history in the form of a tag', () => {
    beforeEach(async () => {
        await i18n.changeLanguage('it');
        create.mockClear();
        update.mockClear();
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
        const { data } = update.mock.calls[0][0] as { data: Partial<CreateTagDto> };
        expect(data).toMatchObject({ historize: true, historize_mode: 'change', historize_deadband: 0.5, historize_min_interval_ms: 0, historize_max_interval_s: null, trend_line: 'auto' });
        expect(data).not.toHaveProperty('deadband_value');
    });

    it('is on for a new tag, whatever it was filled with', async () => {
        open(null, { code: 'ns=2;s=Level', alias: 'Level', data_type: 'BOOL', gateway_id: 7 });
        fireEvent.click(screen.getByRole('button', { name: i18n.t('tagsPage.create_submit') }));
        await waitFor(() => expect(create).toHaveBeenCalled());
        expect(create.mock.calls[0][0]).toMatchObject({ code: 'ns=2;s=Level', data_type: 'BOOL', historize: true, historize_mode: 'change' });
    });

    it('cannot be saved while it is wrong', () => {
        open(tag);
        fireEvent.click(screen.getByLabelText(/A intervalli/));
        fireEvent.change(screen.getByLabelText('Una lettura ogni'), { target: { value: '' } });
        expect(screen.getByRole('button', { name: i18n.t('tagsPage.update_submit') })).toHaveProperty('disabled', true);
    });
});
