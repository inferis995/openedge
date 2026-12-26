import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { WorkOrder } from '@/api/buildings';
import '@/i18n';
import i18n from '@/i18n';

const api = vi.hoisted(() => ({ workOrder: vi.fn(), act: vi.fn(), check: vi.fn(), addLabor: vi.fn(), addPhoto: vi.fn(), parts: vi.fn(), photoBlob: vi.fn() }));
vi.mock('@/api/buildings', async (orig) => ({ ...(await orig<typeof import('@/api/buildings')>()), cmmsApi: api }));
vi.mock('@/components/custom-fields/CustomFieldsCard', () => ({ CustomFieldsCard: () => null }));

import WorkOrderPhone from './WorkOrderPhone';

const order = (o: Partial<WorkOrder> = {}): WorkOrder => ({
    id: 7, number: 'WO-7', title: 'Change the filter', description: '', asset_id: 1, asset: 'Unit 1', source: 'manual', kind: 'corrective', priority: 'high',
    status: 'in_progress', assignee: 'demo', notes: '', labor_hours: 0, labor_cost: 0, parts_cost: 0, total_cost: 0, created_by: 'demo', created_at: '2026-12-01T08:00:00Z',
    allowed: ['assign', 'hold', 'complete'], photos: 0, checklist: [{ id: 1, position: 1, text: 'Switch it off', done: true, done_by: 'demo', note: '' }],
    parts: [], labor: [], photo_list: [], events: [], ...o,
});
const show = (o?: Partial<WorkOrder>) => {
    api.workOrder.mockResolvedValue(order(o));
    render(<QueryClientProvider client={new QueryClient()}><MemoryRouter><WorkOrderPhone id={7} /></MemoryRouter></QueryClientProvider>);
    return screen.findByRole('heading', { level: 1, name: 'Change the filter' });
};

beforeEach(async () => {
    await i18n.changeLanguage('en');
    for (const f of Object.values(api)) f.mockReset();
    api.act.mockResolvedValue(order());
});
afterEach(cleanup);

describe('the technician\'s work order', () => {
    it('starts with one press and offers nothing else', async () => {
        await show({ status: 'assigned', allowed: ['assign', 'start', 'cancel'] });
        const bar = within(screen.getByTestId('work-order-actions'));
        expect(bar.getAllByRole('button').map((b) => b.textContent)).toEqual(['Start the job']);
        fireEvent.click(bar.getByRole('button'));
        await waitFor(() => expect(api.act).toHaveBeenCalledWith(7, 'start', { notes: '', assignee: '' }));
    });

    it('asks for the notes when completing and sends them', async () => {
        await show();
        fireEvent.click(within(screen.getByTestId('work-order-actions')).getByRole('button', { name: 'Complete' }));
        const dialog = await screen.findByRole('dialog');
        fireEvent.change(within(dialog).getByRole('textbox'), { target: { value: 'Filter replaced' } });
        fireEvent.click(within(dialog).getByRole('button', { name: 'Complete the job' }));
        await waitFor(() => expect(api.act).toHaveBeenCalledWith(7, 'complete', { notes: 'Filter replaced', assignee: '' }));
    });

    it('does not complete while a step is open, and says how many', async () => {
        await show({ checklist: [{ id: 1, position: 1, text: 'Switch it off', done: false, done_by: '', note: '' }] });
        const bar = within(screen.getByTestId('work-order-actions'));
        expect((bar.getByRole('button', { name: 'Complete' }) as HTMLButtonElement).disabled).toBe(true);
        expect(bar.getByText('Steps still to do: 1')).toBeTruthy();
    });

    it('adds the hours half an hour at a time', async () => {
        api.addLabor.mockResolvedValue(order({ labor_hours: 1 }));
        await show();
        const more = screen.getByRole('button', { name: 'Half an hour more' });
        fireEvent.click(more);
        fireEvent.click(more);
        fireEvent.click(screen.getByRole('button', { name: 'Add hours' }));
        await waitFor(() => expect(api.addLabor).toHaveBeenCalledWith(7, 1));
    });

    it('ticks a step only while the job is on', async () => {
        await show({ status: 'on_hold', allowed: ['assign', 'resume', 'cancel'] });
        expect((screen.getByRole('checkbox', { name: 'Switch it off' }) as HTMLButtonElement).disabled).toBe(true);
    });
});
