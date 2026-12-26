import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import '@/i18n';
import i18n from '@/i18n';
import { alarmsApi, type AlarmDetail } from '@/api/alarms';
import { favoritesApi } from '@/api/favorites';
import { toast } from 'sonner';
import AlarmDetailPage from './AlarmDetailPage';
import BottomNav from '@/components/layout/BottomNav';
import { moved } from '@/hooks/useFavorites';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { useAuthStore } from '@/stores/useAuthStore';

const alarm: AlarmDetail = {
    id: 42, tag_id: 13, definition_id: null, status: 'ACTIVE', alarm_type: 'HIGH', severity: 'critical',
    message: 'Pressione alta', value_at_trigger: 9.5, trigger_time: '2026-12-06T10:00:00Z', clear_time: null,
    bg_ack_user: null, ack_time: null, ack_comment: '', tag_name: 'pressione_linea', tag_code: '40001', unit: 'bar',
    gateway_id: 1, gateway_name: 'MB', area_name: 'Linea', site_name: 'Plant', org_id: 2,
};

function wrap(ui: React.ReactNode, path: string, route: string) {
    return render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <MemoryRouter initialEntries={[path]}>
                <Routes><Route path={route} element={ui} /></Routes>
            </MemoryRouter>
        </QueryClientProvider>,
    );
}

afterEach(() => vi.restoreAllMocks());

describe('alarm detail', () => {
    it('acknowledges with a comment', async () => {
        await i18n.changeLanguage('en');
        vi.spyOn(favoritesApi, 'list').mockResolvedValue([]);
        vi.spyOn(alarmsApi, 'getAlarm').mockResolvedValue(alarm);
        const ack = vi.spyOn(alarmsApi, 'acknowledgeAlarm').mockResolvedValue(undefined);
        wrap(<AlarmDetailPage />, '/alarms/42', '/alarms/:id');
        await screen.findByText('pressione_linea');
        expect(screen.getByText('9.50 bar')).toBeTruthy();
        const trend = new URL(screen.getByRole('link', { name: 'Open in the trend' }).getAttribute('href') ?? '', 'http://x');
        expect(trend.searchParams.get('pens')).toBe('13~c1.t');
        expect(Date.parse(trend.searchParams.get('from') ?? '')).toBeLessThan(Date.parse(alarm.trigger_time));
        fireEvent.change(screen.getByLabelText('Comment (optional)'), { target: { value: 'valvola chiusa a mano' } });
        fireEvent.click(screen.getByRole('button', { name: /ack/i }));
        await waitFor(() => expect(ack).toHaveBeenCalledWith(42, 'valvola chiusa a mano'));
    });

    it('gives a power peak in kW, not in the unit of the counter it was read from', async () => {
        await i18n.changeLanguage('en');
        vi.spyOn(favoritesApi, 'list').mockResolvedValue([]);
        vi.spyOn(alarmsApi, 'getAlarm').mockResolvedValue({ ...alarm, alarm_type: 'energy_peak', value_at_trigger: 70, unit: 'kWh' });
        wrap(<AlarmDetailPage />, '/alarms/42', '/alarms/:id');
        expect(await screen.findByText('70.00 kW')).toBeTruthy();
    });

    it('asks for the comment when the alarm requires one, and says so when refused', async () => {
        await i18n.changeLanguage('en');
        vi.spyOn(favoritesApi, 'list').mockResolvedValue([]);
        vi.spyOn(alarmsApi, 'getAlarm').mockResolvedValue({ ...alarm, state: 'RTNUN', status: 'CLEARED', clear_time: '2026-12-06T10:03:00Z', comment_required: true });
        const ack = vi.spyOn(alarmsApi, 'acknowledgeAlarm').mockRejectedValue(
            Object.assign(new Error('400'), { response: { data: { error: 'a comment is required', code: 'comment_required' } } }));
        wrap(<AlarmDetailPage />, '/alarms/42', '/alarms/:id');
        const err = vi.spyOn(toast, 'error');
        const box = await screen.findByLabelText('Comment (required)');
        const button = screen.getByRole('button', { name: /ack/i }) as HTMLButtonElement;
        expect(button.disabled).toBe(true);
        fireEvent.change(box, { target: { value: 'visto' } });
        expect(button.disabled).toBe(false);
        fireEvent.click(button);
        await waitFor(() => expect(ack).toHaveBeenCalledWith(42, 'visto'));
        await waitFor(() => expect(err).toHaveBeenCalledWith('A comment is required to acknowledge this alarm'));
    });

    it('offers no acknowledgement for an alarm already acknowledged, and shows its comment', async () => {
        await i18n.changeLanguage('it');
        vi.spyOn(favoritesApi, 'list').mockResolvedValue([]);
        vi.spyOn(alarmsApi, 'getAlarm').mockResolvedValue({
            ...alarm, status: 'ACKNOWLEDGED', bg_ack_user: 'operatore', ack_time: '2026-12-06T10:05:00Z', ack_comment: 'visto',
        });
        wrap(<AlarmDetailPage />, '/alarms/42', '/alarms/:id');
        await screen.findByText('visto');
        expect(screen.queryByLabelText('Commento (facoltativo)')).toBeNull();
        expect(screen.getByText('Confermato da')).toBeTruthy();
    });

    it('says when the alarm is not there', async () => {
        await i18n.changeLanguage('en');
        vi.spyOn(alarmsApi, 'getAlarm').mockRejectedValue(new Error('404'));
        wrap(<AlarmDetailPage />, '/alarms/9', '/alarms/:id');
        await screen.findByText('Alarm not found');
    });
});

describe('bottom navigation', () => {
    it('has the four places, the menu and the unacknowledged count', async () => {
        await i18n.changeLanguage('en');
        useAuthStore.setState({ token: 't' });
        vi.spyOn(alarmsApi, 'getActiveAlarms').mockResolvedValue([
            { ...alarm, id: 1 }, { ...alarm, id: 2 }, { ...alarm, id: 3, status: 'ACKNOWLEDGED' },
        ]);
        const menu = vi.fn();
        wrap(<BottomNav onMenuClick={menu} />, '/alarms', '/alarms');
        expect(screen.getByRole('navigation', { name: 'Main navigation' })).toBeTruthy();
        expect(screen.getByRole('link', { name: /Alarms/ }).getAttribute('aria-current')).toBe('page');
        expect(screen.getByRole('link', { name: /Home/ }).getAttribute('href')).toBe('/m');
        await screen.findByText('2 alarms to acknowledge');
        fireEvent.click(screen.getByRole('button', { name: 'Menu' }));
        expect(menu).toHaveBeenCalled();
        useAuthStore.setState({ token: null });
    });
});

describe('small hooks', () => {
    it('moves a favorite up and down within bounds', () => {
        expect(moved([1, 2, 3], 3, -1)).toEqual([1, 3, 2]);
        expect(moved([1, 2, 3], 1, -1)).toEqual([1, 2, 3]);
        expect(moved([1, 2, 3], 9, 1)).toEqual([1, 2, 3]);
    });

    it('follows the browser going offline and back', () => {
        const online = vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(true);
        const { result } = renderHook(() => useOnlineStatus());
        expect(result.current).toBe(true);
        online.mockReturnValue(false);
        act(() => { window.dispatchEvent(new Event('offline')); });
        expect(result.current).toBe(false);
    });
});
