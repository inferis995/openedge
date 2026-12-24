import { render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import i18n from '@/i18n';
import { systemApi, type NotificationChannelStatus } from '@/api/system';
import NotificationDelivery from './NotificationDelivery';

const ago = (min: number) => new Date(Date.now() - min * 60_000).toISOString();
const channel = (c: Partial<NotificationChannelStatus>): NotificationChannelStatus => ({
    channel: 'slack', enabled: true, pending: 0, oldest_pending_at: null, last_sent_at: null, last_error: '', last_error_at: null,
    sent_24h: 0, failed_24h: 0, ...c,
});
const show = (list: NotificationChannelStatus[]) => {
    vi.spyOn(systemApi, 'getNotificationStatus').mockResolvedValue(list);
    return render(<QueryClientProvider client={new QueryClient()}><NotificationDelivery /></QueryClientProvider>);
};

describe('delivery of the notifications', () => {
    beforeEach(async () => { vi.restoreAllMocks(); await i18n.changeLanguage('en'); });

    it('says which channel does not deliver, since when and why', async () => {
        show([
            channel({ channel: 'email', pending: 3, oldest_pending_at: ago(12), last_sent_at: ago(60), last_error: 'smtp: 421 try later', last_error_at: ago(1) }),
            channel({ channel: 'teams', sent_24h: 4, last_sent_at: ago(2), last_error: 'http 503', last_error_at: ago(30) }),
            channel({ channel: 'telegram', enabled: false }),
        ]);
        const [email, teams, ...rest] = await screen.findAllByRole('listitem');
        expect(rest).toHaveLength(0);
        expect(email.textContent).toContain('Not delivering');
        expect(email.textContent).toContain('Queued: 3, the oldest 12 min. ago');
        expect(email.textContent).toContain('smtp: 421 try later');
        // An error older than the last delivery is over.
        expect(teams.textContent).toContain('Working');
        expect(teams.textContent).not.toContain('503');
    });

    it('says so when the state cannot be read', async () => {
        vi.spyOn(systemApi, 'getNotificationStatus').mockRejectedValue(new Error('500'));
        render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><NotificationDelivery /></QueryClientProvider>);
        expect(await screen.findByText('The delivery status is not available.')).toBeTruthy();
    });
});
