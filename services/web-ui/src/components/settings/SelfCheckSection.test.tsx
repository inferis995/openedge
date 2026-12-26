import { render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import { diagnosticsApi } from '@/api/diagnostics';
import i18n from '@/i18n';
import { SelfCheckSection } from './SelfCheckSection';

const show = () => render(
    <QueryClientProvider client={new QueryClient()}>
        <SelfCheckSection />
    </QueryClientProvider>,
);

describe('SelfCheckSection', () => {
    beforeEach(async () => { await i18n.changeLanguage('en'); });

    it('shows what is broken, since when, and what is over', async () => {
        vi.spyOn(diagnosticsApi, 'problems').mockResolvedValue({
            checks: [
                { key: 'database', level: 'ok', value: '1 ms' },
                { key: 'disk:/backups', level: 'critical', value: '3% (4.1 GB)', since: '2026-01-10T03:00:00Z' },
                { key: 'clock', level: 'unknown', value: '' },
            ],
            recent: [{ key: 'broker', severity: 'critical', value: '', message: '', started_at: '2026-01-09T03:00:00Z', resolved_at: '2026-01-09T03:12:00Z' }],
        });
        show();
        expect(await screen.findByText('Free disk space /backups')).toBeTruthy();
        expect(screen.getByText(/3% \(4\.1 GB\) — since /)).toBeTruthy();
        expect(screen.getByText('not known')).toBeTruthy();
        expect(screen.getByText('MQTT broker')).toBeTruthy();
    });

    it('names every check of the server in both languages', () => {
        for (const lng of ['it', 'en']) {
            for (const key of ['database', 'broker', 'redis', 'historian', 'historian_loss', 'disk', 'backup', 'clock']) {
                expect(i18n.exists(`diagnosticsPage.selfcheck.${key}`, { lng }), `${lng} ${key}`).toBe(true);
            }
        }
    });
});
