import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, render, screen } from '@testing-library/react';
import '@/i18n';
import i18n from '@/i18n';
import { ConnectionBanner } from './kit';
import { connectionState, isNetworkError } from '@/lib/connection';

const setOnline = (v: boolean) => {
    vi.spyOn(window.navigator, 'onLine', 'get').mockReturnValue(v);
    act(() => { window.dispatchEvent(new Event(v ? 'online' : 'offline')); });
};

afterEach(() => vi.restoreAllMocks());

describe('connection state', () => {
    it('tells a request without answer from an error answer', () => {
        expect(isNetworkError({ isAxiosError: true, code: 'ERR_NETWORK', message: 'Network Error' })).toBe(true);
        expect(isNetworkError({ isAxiosError: true, code: 'ECONNABORTED' })).toBe(true);
        expect(isNetworkError({ isAxiosError: true, response: { status: 500 } })).toBe(false);
        expect(isNetworkError(new Error('boom'))).toBe(false);
        expect(isNetworkError(null)).toBe(false);
        expect(connectionState(false, [])).toBe('offline');
        expect(connectionState(true, [{ isAxiosError: true, code: 'ERR_NETWORK' }])).toBe('unreachable');
        expect(connectionState(true, [{ isAxiosError: true, response: { status: 404 } }])).toBe('online');
    });
});

describe('ConnectionBanner', () => {
    it('says nothing while connected', async () => {
        await i18n.changeLanguage('it');
        setOnline(true);
        render(<ConnectionBanner />);
        expect(screen.queryByTestId('connection-banner')).toBeNull();
    });

    it('appears when the network goes and goes when it comes back', async () => {
        await i18n.changeLanguage('it');
        setOnline(true);
        const at = new Date(2026, 11, 7, 10, 42).getTime();
        render(<ConnectionBanner lastUpdate={at} />);
        setOnline(false);
        const banner = screen.getByTestId('connection-banner');
        expect(banner.dataset.state).toBe('offline');
        expect(banner.textContent).toContain('Non connesso');
        expect(banner.textContent).toContain('10:42');
        expect(banner.textContent).toMatch(/azioni non vengono registrate/);
        setOnline(true);
        expect(screen.queryByTestId('connection-banner')).toBeNull();
    });

    it('says the server is unreachable when requests get no answer', async () => {
        await i18n.changeLanguage('en');
        setOnline(true);
        render(<ConnectionBanner errors={[{ isAxiosError: true, code: 'ERR_NETWORK' }]} />);
        const banner = screen.getByRole('alert');
        expect(banner.dataset.state).toBe('unreachable');
        expect(banner.textContent).toContain('Server unreachable');
    });
});
