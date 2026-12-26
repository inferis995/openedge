import { beforeAll, describe, expect, it } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import type { DriverStatus, GatewayDiagnostics } from '@/api/gateways';
import i18n from '@/i18n';
import { DiagnosticsView } from './DiagnosticsView';

const now = () => new Date().toISOString();
const status = (s: Partial<DriverStatus> = {}): DriverStatus => ({
    driver: 's7', version: '3.0', at: now(), started_at: '2026-06-01T08:00:00Z', state: 'online', since: '2026-06-01T08:00:01Z', drops: 0,
    tags: { total: 3, good: 3, uncertain: 0, bad: 0, waiting: 0, disabled: 0, forced: 0 }, scans: null, reads: 1200, published: 300, backlog_bytes: 0,
    writes_ok: 0, writes_failed: 0, problems: null, ...s,
});
const show = (driver: DriverStatus | null, more: Partial<GatewayDiagnostics> = {}) => render(
    <MemoryRouter>
        <DiagnosticsView data={{ id: 4, name: 'PLC', driver_type: 'S7', enabled: true, connection_status: 'online', current: true, silent: false, driver, ...more }} />
    </MemoryRouter>,
);

beforeAll(async () => { await i18n.changeLanguage('en'); });

describe('diagnostics of a gateway', () => {
    it('has nothing to say against one that works', () => {
        show(status());
        expect(screen.queryByRole('alert')).toBeNull();
        expect(screen.getByText('Every tag is good.')).toBeTruthy();
    });

    it('says why the device does not answer, which one of the pair is read, and what each tag has', () => {
        show(status({
            state: 'error', error: 'connection refused', device: 'backup', tags: { total: 250, good: 10, uncertain: 1, bad: 239, waiting: 0, disabled: 0, forced: 0 },
            problems: [{ tag_id: 9, alias: 'Pressure', address: 'DB1.DBD0', quality: 2, reason: 'comm_failure', message: 'timeout', since: '2026-06-01T09:00:00Z' }],
        }));
        expect(screen.getByText('connection refused')).toBeTruthy();
        expect(screen.getByText('The second device is being read')).toBeTruthy();
        const row = within(screen.getByRole('link', { name: 'Pressure' }).closest('tr') as HTMLElement);
        expect(row.getByRole('link').getAttribute('href')).toBe('/tags?gateway_id=4&q=DB1.DBD0');
        expect(row.getByText('timeout')).toBeTruthy();
        expect(row.getByText(i18n.t('quality.reason.comm_failure'))).toBeTruthy();
        // The driver lists the first ones only.
        expect(screen.getByText('Only the first is listed.')).toBeTruthy();
    });

    it('compares the time of the readings with the one asked', () => {
        show(status({
            scans: [
                { every_ms: 1000, tags: 40, last_ms: 90, average_ms: 82.4, longest_ms: 300, overruns: 0 },
                { every_ms: 100, tags: 5, last_ms: 130, average_ms: 120, longest_ms: 400, overruns: 7 },
            ],
        }));
        expect(within(screen.getByText('1 s').closest('tr') as HTMLElement).getByText('In time')).toBeTruthy();
        expect(within(screen.getByText('100 ms').closest('tr') as HTMLElement).getByText('Slower than asked')).toBeTruthy();
    });

    it('says that the data is old, and why', () => {
        const { unmount } = show(status({ at: '2026-06-01T10:00:00Z' }), { current: false });
        expect(screen.getByText(/^Old data, of/)).toBeTruthy();
        expect(screen.getByText('The driver is not running: this is the last thing it said.')).toBeTruthy();
        unmount();
        // The time is the server's, not the one of a driver whose clock may be wrong.
        show(status({ at: '2020-01-01T00:00:00Z' }), { silent: true, received_at: '2026-06-01T10:20:30Z' });
        expect(screen.getByText('The driver has given no news for more than a minute.')).toBeTruthy();
        expect(screen.getByText(/^Old data, of .*:20:30/)).toBeTruthy();
    });

    it('does not mind a driver whose clock is wrong', () => {
        show(status({ at: '2020-01-01T00:00:00Z' }));
        expect(screen.queryByRole('alert')).toBeNull();
    });

    it('tells the commands nobody confirmed from the ones that failed', () => {
        show(status({ writes_ok: 5, writes_failed: 1, writes_unconfirmed: 2 }));
        expect(screen.getByText('1 failed')).toBeTruthy();
        expect(screen.getByText('2 not confirmed')).toBeTruthy();
    });

    it('tells a driver that never spoke from a gateway that is off', () => {
        const { unmount } = show(null, { current: false });
        expect(screen.getByText('The driver has not said anything yet')).toBeTruthy();
        unmount();
        show(null, { current: false, enabled: false });
        expect(screen.getByText('The gateway is switched off')).toBeTruthy();
    });
});
