import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import '@/i18n';
import i18n from '@/i18n';
import { alarmWorkflowApi, type AlarmState, type ConsoleAlarm } from '@/api/alarmWorkflow';
import { MobileConsoleList } from './MobileAlarmList';

const row = (id: number, state: AlarmState, over: Partial<ConsoleAlarm> = {}): ConsoleAlarm => ({
    id, tag_id: id, point: `t:${id}`, tag: `tag_${id}`, site_id: 1, site: 'Site', area_id: 1, area: 'Area',
    alarm_type: 'HIGH', severity: 'critical', message: `Alarm ${id}`, priority: 2, state, core_state: state,
    status: state === 'RTNUN' ? 'CLEARED' : 'ACTIVE', raised_at: '2026-12-06T10:00:00Z', response_target_s: 600,
    overdue: false, comment_required: false, ...over,
});

const show = (rows: ConsoleAlarm[], onAck = vi.fn()) => {
    vi.spyOn(alarmWorkflowApi, 'console').mockResolvedValue(rows);
    render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <MemoryRouter><MobileConsoleList orgId={2} empty={<p>none</p>} onAck={onAck} /></MemoryRouter>
        </QueryClientProvider>,
    );
    return onAck;
};

beforeEach(async () => { await i18n.changeLanguage('en'); });
afterEach(() => vi.restoreAllMocks());

describe('the alarm console on a phone', () => {
    it('keeps an alarm back to normal until someone acknowledges it', async () => {
        const onAck = show([row(1, 'RTNUN'), row(2, 'UNACK'), row(3, 'ACKED', { acked_at: '2026-12-06T10:05:00Z' })]);
        await screen.findAllByRole('link');
        const cards = screen.getAllByRole('listitem');
        // What is still on comes first, as on the desktop console.
        expect(cards.map((c) => within(c).getByRole('link').getAttribute('href'))).toEqual(['/alarms/2', '/alarms/1', '/alarms/3']);
        expect(cards[1].textContent).toContain('Back to normal, unacked');
        fireEvent.click(within(cards[1]).getByRole('button', { name: 'Acknowledge tag_1' }));
        expect(onAck).toHaveBeenCalledWith(1);
        expect(within(cards[2]).queryByRole('button')).toBeNull();
    });

    it('shows shelved alarms only when asked, and filters by state', async () => {
        show([row(1, 'UNACK'), row(2, 'SHLVD')]);
        expect(await screen.findAllByRole('link')).toHaveLength(1);
        fireEvent.click(screen.getByRole('button', { name: /Shelved/ }));
        expect(screen.getByRole('listitem').textContent).toContain('Alarm 2');
    });

    it('says the alarms were not read, never that there are none', async () => {
        vi.spyOn(alarmWorkflowApi, 'console').mockRejectedValue(new Error('down'));
        render(
            <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
                <MemoryRouter><MobileConsoleList orgId={2} empty={<p>none</p>} onAck={vi.fn()} /></MemoryRouter>
            </QueryClientProvider>,
        );
        expect(await screen.findByText('Could not load alarms')).toBeTruthy();
        expect(screen.queryByText('none')).toBeNull();
    });
});
