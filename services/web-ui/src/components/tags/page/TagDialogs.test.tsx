import type { ReactElement } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import i18n from '@/i18n';
import { alarmWorkflowApi } from '@/api/alarmWorkflow';
import { rulesApi } from '@/api/calc';
import { tagsApi } from '@/api/tags';
import { TagAlarmsTab } from '../TagAlarmsTab';
import { TagFormDialog } from './TagFormDialog';

const show = (ui: ReactElement) => render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>{ui}</QueryClientProvider>,
);

beforeEach(() => i18n.changeLanguage('it'));
afterEach(() => vi.restoreAllMocks());

describe('tag form', () => {
    it('asks for name and address before sending a new tag', () => {
        const create = vi.fn().mockResolvedValue({});
        show(
            <TagFormDialog open onOpenChange={() => {}} editing={null} selectedGatewayId="2" selectedGatewayDriverType="S7"
                tags={[]} forecastAvailable={false} create={create} update={vi.fn()} onAlarmsSaved={() => {}} />,
        );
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
