import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import '@/i18n';
import { backupApi, type BackupJob, type BackupOverview } from '@/api/backup';
import { systemApi, type GlobalSettings } from '@/api/system';
import { useConfirmStore } from '@/lib/confirm';
import BackupPanel from './BackupPanel';

vi.mock('@/api/system', () => ({ systemApi: { updateSettings: vi.fn() } }));
vi.mock('@/api/backup', () => ({
    backupApi: {
        overview: vi.fn(), files: vi.fn(), remote: vi.fn(), audit: vi.fn(), run: vi.fn(), test: vi.fn(), remove: vi.fn(), download: vi.fn(),
        testS3: vi.fn(), upload: vi.fn(), cancelUpload: vi.fn(), restore: vi.fn(), dropPrevious: vi.fn(), restartServices: vi.fn(),
    },
}));

const job = (over: Partial<BackupJob>): BackupJob => ({
    id: 1, kind: 'scheduled', status: 'ok', percent: 100, started_at: '2026-06-01T01:00:00Z', finished_at: '2026-06-01T01:01:00Z', ...over,
});
const overview = (over: Partial<BackupOverview> = {}): BackupOverview => ({
    enabled: true, schedule: '0 3 * * *', timezone: 'Europe/Rome', next_run: '2026-06-02T01:00:00Z', active: true, encrypted: false, offsite: false,
    test_schedule: 'monthly', job: null, last_backup: job({}), last_success: job({}), last_test: null, last_restore: null,
    previous_databases: [], free_bytes: 1e10, writable: true, ...over,
});
const stored = { backup_enabled: 'true', backup_schedule: '0 3 * * *', backup_s3_access_key: 'key', backup_s3_secret_key: '' } as GlobalSettings;
const show = (settings: GlobalSettings = stored) => render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <BackupPanel settings={settings} onSaved={vi.fn()} />
    </QueryClientProvider>);

describe('backup section', () => {
    beforeEach(() => {
        vi.resetAllMocks();
        vi.mocked(backupApi.overview).mockResolvedValue(overview());
        vi.mocked(backupApi.files).mockResolvedValue([]);
        vi.mocked(backupApi.cancelUpload).mockResolvedValue(undefined);
    });

    it('says that the last backup failed, and why', async () => {
        vi.mocked(backupApi.overview).mockResolvedValue(overview({ last_backup: job({ status: 'failed', message: 'no space left on device' }) }));
        show();
        expect((await screen.findByRole('alert')).textContent).toContain('no space left on device');
    });

    it('shows no alarm when all is well, and the time of the server', async () => {
        show();
        expect((await screen.findAllByText(/Europe\/Rome/)).length).toBeGreaterThan(0);
        expect(screen.queryByRole('alert')).toBeNull();
    });

    it('follows a running operation, and nothing else can start', async () => {
        vi.mocked(backupApi.overview).mockResolvedValue(overview({ job: job({ kind: 'restore', status: 'running', phase: 'data', percent: 42 }) }));
        show();
        expect((await screen.findByRole('progressbar')).getAttribute('aria-valuenow')).toBe('42');
        expect(screen.getByRole('button', { name: /fai un backup ora|back up now/i })).toHaveProperty('disabled', true);
    });

    it('lists every database a restore replaced, and deletes the one chosen', async () => {
        const old = (day: string, size: number) => ({ name: `plant_before_restore_202606${day}_100000`, size_bytes: size, replaced_at: `2026-06-${day}T08:00:00Z` });
        vi.mocked(backupApi.overview).mockResolvedValue(overview({ previous_databases: [old('02', 3 * 2 ** 30), old('01', 2 ** 30)] }));
        show();
        const command = await screen.findByText('./scripts/restore.sh --undo plant_before_restore_20260601_100000');
        const [last, first] = screen.getAllByRole('button', { name: /^(elimina|delete)$/i });
        expect(last.parentElement?.textContent).toContain('3 GB');
        expect(first.parentElement?.textContent).toContain('1 GB');
        expect(first.parentElement?.contains(command)).toBe(true);
        fireEvent.click(first);
        await waitFor(() => expect(useConfirmStore.getState().request).toBeTruthy());
        expect(useConfirmStore.getState().request?.title).toMatch(/1 giu 2026|Jun 1, 2026|1 Jun 2026/);
        useConfirmStore.getState().settle(true);
        await waitFor(() => expect(backupApi.dropPrevious).toHaveBeenCalledWith('plant_before_restore_20260601_100000'));
    });

    it('offers to reload the page only when the server has started again', async () => {
        const running = job({ id: 7, kind: 'restore', status: 'running', phase: 'swap', percent: 0 });
        const done = job({ id: 3, kind: 'restore' });
        const answers: (BackupOverview | Error)[] = [
            overview({ job: running }), overview({ job: { ...running, status: 'ok' }, last_restore: done }), new Error('502'),
        ];
        vi.mocked(backupApi.overview).mockImplementation(async () => {
            const next = answers.shift() ?? overview({ last_restore: done });
            if (next instanceof Error) throw next;
            return next;
        });
        const asked = vi.fn();
        const stop = useConfirmStore.subscribe((s) => { if (s.request) asked(answers.length, s.request.title); });
        show();
        await waitFor(() => expect(asked).toHaveBeenCalled(), { timeout: 12_000 });
        stop();
        expect(asked.mock.calls[0][0]).toBe(0);
        expect(asked.mock.calls[0][1]).toMatch(/ripristino completato|restore completed/i);
        expect(vi.mocked(backupApi.overview).mock.calls.length).toBeGreaterThanOrEqual(4);
    }, 15_000);

    it('asks the private key of an encrypted backup, and does not upload twice when it is wrong', async () => {
        vi.mocked(backupApi.upload).mockImplementation(async (file, up) => { Object.assign(up, { id: 'u1', sent: file.size }); });
        vi.mocked(backupApi.restore).mockRejectedValueOnce(new Error('this key does not open this backup')).mockResolvedValueOnce(job({ kind: 'restore', status: 'running' }));
        show();
        fireEvent.change(await screen.findByTestId('restore-file'), { target: { files: [new File(['x'], 'openedge_x_20260101_030000.sql.gz.age')] } });
        const dialog = await screen.findByRole('dialog');
        const go = within(dialog).getByRole('button', { name: /^(ripristina|restore)$/i });
        expect(go).toHaveProperty('disabled', true);
        fireEvent.change(within(dialog).getByRole('textbox'), { target: { value: 'AGE-SECRET-KEY-1WRONG' } });
        fireEvent.click(go);
        expect((await within(dialog).findByRole('alert')).textContent).toContain('this key does not open this backup');
        fireEvent.change(within(dialog).getByRole('textbox'), { target: { value: 'AGE-SECRET-KEY-1RIGHT' } });
        fireEvent.click(go);
        await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
        expect(backupApi.upload).toHaveBeenCalledTimes(1);
        expect(backupApi.restore).toHaveBeenLastCalledWith({ upload: 'u1' }, 'AGE-SECRET-KEY-1RIGHT');
        expect(backupApi.cancelUpload).not.toHaveBeenCalled();
    });

    it('saves the settings, and tries the storage before that', async () => {
        vi.mocked(backupApi.testS3).mockResolvedValue({ ok: false, error: 'the bucket does not exist' });
        show();
        fireEvent.click(await screen.findByRole('switch', { name: /s3/i }));
        fireEvent.change(screen.getByLabelText('Bucket'), { target: { value: ' plant ' } });
        fireEvent.change(screen.getByLabelText(/prova di ripristino automatica|automatic restore test/i), { target: { value: 'weekly' } });
        fireEvent.click(screen.getByRole('button', { name: /prova la connessione|test the connection/i }));
        expect(await screen.findByText('the bucket does not exist')).toBeTruthy();
        expect(vi.mocked(backupApi.testS3).mock.calls[0][0]).toMatchObject({ backup_s3_bucket: 'plant', backup_s3_enabled: 'true' });
        expect(vi.mocked(backupApi.testS3).mock.calls[0][0]).not.toHaveProperty('backup_enabled');
        fireEvent.click(screen.getByRole('button', { name: /^(salva|save)/i }));
        await waitFor(() => expect(systemApi.updateSettings).toHaveBeenCalled());
        expect(vi.mocked(systemApi.updateSettings).mock.calls[0][0].backup).toMatchObject({
            backup_schedule: '0 3 * * *', backup_test_schedule: 'weekly', backup_s3_bucket: 'plant', backup_s3_addressing: 'auto', backup_s3_secret_key: '',
        });
    });

    it('switches automatic backups off even when the schedule stored is wrong', async () => {
        show({ ...stored, backup_schedule: '0 3 * *', backup_s3_enabled: 'true', backup_s3_bucket: 'plant', backup_s3_retention_days: 'x' });
        const save = () => screen.getByRole('button', { name: /^(salva|save)/i });
        expect((await screen.findAllByRole('alert')).length).toBe(2);
        fireEvent.click(screen.getByRole('switch', { name: /automatic/i }));
        expect(save()).toHaveProperty('disabled', true); // the storage's days are still there to see
        fireEvent.click(screen.getByRole('switch', { name: /s3/i }));
        expect(screen.queryByRole('alert')).toBeNull();
        fireEvent.click(save());
        await waitFor(() => expect(systemApi.updateSettings).toHaveBeenCalled());
        const sent = vi.mocked(systemApi.updateSettings).mock.calls[0][0].backup;
        expect(sent).toMatchObject({ backup_enabled: 'false', backup_s3_enabled: 'false' });
        // The server refuses what is not right, whether it is used or not.
        expect(sent).not.toHaveProperty('backup_schedule');
        expect(sent).not.toHaveProperty('backup_s3_retention_days');
    });
});
