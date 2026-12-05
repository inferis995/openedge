import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import '@/i18n';
import i18n from '@/i18n';
import { BacnetSchedulesDialog } from './BacnetSchedulesDialog';
import { bacnetApi, type BacnetSchedule } from '@/api/bacnet';

const work = [{ time: '07:00', value: 21 }, { time: '18:00', value: null }];
const schedule: BacnetSchedule = {
    kind: 'schedule', instance: 1, name: "AHU01'Sched", read_at: '2026-12-05T10:00:00Z',
    doc: { kind: 'schedule', instance: 1, name: "AHU01'Sched", value_type: 'real', present_value: 15, default: 15,
        weekly: [work, work, work, work, work, [], []], exceptions: [{ calendar: 1, values: [], priority: 10 }] },
};

describe('schedules dialog', () => {
    it('adds a Saturday slot and writes the whole schedule', async () => {
        await i18n.changeLanguage('en');
        vi.spyOn(bacnetApi, 'schedules').mockResolvedValue([schedule]);
        const write = vi.spyOn(bacnetApi, 'writeSchedule').mockResolvedValue({});
        render(<QueryClientProvider client={new QueryClient()}>
            <BacnetSchedulesDialog gatewayId={5} device={1001} deviceName="AHU-01" open onClose={() => {}} />
        </QueryClientProvider>);
        await screen.findByText("AHU01'Sched");
        expect(screen.getByText('Days of calendar 1')).toBeTruthy();
        // Saturday is the sixth row: its time and value inputs.
        const times = document.querySelectorAll('input[type="time"]');
        const values = screen.getAllByPlaceholderText('value');
        fireEvent.change(times[5], { target: { value: '08:00' } });
        fireEvent.change(values[5], { target: { value: '19.5' } });
        fireEvent.keyDown(values[5], { key: 'Enter' });
        fireEvent.click(screen.getByRole('button', { name: /write to the controller/i }));
        await waitFor(() => expect(write).toHaveBeenCalledTimes(1));
        const doc = write.mock.calls[0][2];
        expect(doc.weekly?.[5]).toEqual([{ time: '08:00', value: 19.5 }]);
        expect(doc.weekly?.[0]).toEqual(work);
        expect(doc.exceptions).toEqual([{ calendar: 1, values: [], priority: 10 }]);
    });
});
