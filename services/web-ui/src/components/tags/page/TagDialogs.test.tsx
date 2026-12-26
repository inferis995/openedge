import type { ReactElement } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import i18n from '@/i18n';
import { alarmWorkflowApi } from '@/api/alarmWorkflow';
import { rulesApi } from '@/api/calc';
import { tagsApi } from '@/api/tags';
import type { Tag } from '@/types';
import { TagAlarmsTab } from '../TagAlarmsTab';
import { TagFormDialog } from './TagFormDialog';
import { TagWriteDialog } from './TagWriteDialog';

const show = (ui: ReactElement) => render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>{ui}</QueryClientProvider>,
);

const SAVED = {
    id: 7, gateway_id: 2, code: '30012', alias: 'Pressione aria', data_type: 'REAL', historize: true, historize_deadband: 0,
} as Tag;

function form(editing: Tag | null) {
    const create = vi.fn().mockResolvedValue({}), update = vi.fn().mockResolvedValue({});
    show(
        <TagFormDialog open onOpenChange={() => {}} editing={editing} selectedGatewayId="2" selectedGatewayDriverType="S7"
            tags={[]} forecastAvailable={false} create={create} update={update} onAlarmsSaved={() => {}} />,
    );
    return { create, update };
}

beforeEach(() => i18n.changeLanguage('it'));
afterEach(() => vi.restoreAllMocks());

describe('tag form', () => {
    it('shows the saved deadband and sends it by the name the server knows', async () => {
        const { update } = form(SAVED);
        const deadband = document.getElementById('deadband') as HTMLInputElement;
        expect(deadband.value).toBe('0');
        fireEvent.change(deadband, { target: { value: '0.5' } });
        fireEvent.click(screen.getByRole('button', { name: /^salva/i }));
        await waitFor(() => expect(update).toHaveBeenCalledTimes(1));
        expect(update.mock.calls[0][0]).toMatchObject({ id: 7, data: { code: '30012', historize_deadband: 0.5 } });
    });

    it('asks for name and address before sending a new tag', () => {
        const { create } = form(null);
        fireEvent.click(screen.getByRole('button', { name: 'Crea tag' }));
        expect(create).not.toHaveBeenCalled();
        expect(document.getElementById('alias')?.getAttribute('aria-invalid')).toBe('true');
        expect(document.getElementById('code')?.getAttribute('aria-invalid')).toBe('true');
    });
});

describe('tag alarms', () => {
    it('does not offer to save a list it could not read', async () => {
        vi.spyOn(console, 'error').mockImplementation(() => {});
        vi.spyOn(tagsApi, 'getTagAlarms').mockRejectedValue(new Error('timeout'));
        vi.spyOn(tagsApi, 'getCurrentValue').mockRejectedValue(new Error('timeout'));
        vi.spyOn(alarmWorkflowApi, 'policies').mockResolvedValue([]);
        vi.spyOn(rulesApi, 'list').mockResolvedValue([]);
        show(<TagAlarmsTab tagId={7} dataType="REAL" />);
        expect(await screen.findByRole('alert')).toBeTruthy();
        expect(screen.queryByRole('button', { name: 'Salva allarmi' })).toBeNull();
    });
});

describe('writing a value by hand', () => {
    it.each([[0.0034, 0.0034], [Math.fround(71.28873), 71.28873], [123456789, 123456789], [0.1 + 0.2, 0.1 + 0.2]])(
        'confirming %f unchanged writes the same number', async (current, sent) => {
            const write = vi.spyOn(tagsApi, 'writeTag').mockResolvedValue(undefined as never);
            show(<TagWriteDialog onClose={() => {}} target={{ id: 7, alias: 'Setpoint', dataType: 'REAL', currentValue: current, tag: { ...SAVED, eu_decimals: 1 } as Tag }} />);
            fireEvent.click(screen.getByRole('button', { name: i18n.t('tagsPage.write') }));
            await waitFor(() => expect(write).toHaveBeenCalledWith(7, { value: sent }));
        });
});
