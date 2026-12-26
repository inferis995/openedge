import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import '@/i18n';
import { backupApi, type BackupJob, type BackupUpload } from '@/api/backup';
import RestoreDialog, { type RestoreChoice } from './RestoreDialog';

vi.mock('@/api/backup', () => ({ backupApi: { upload: vi.fn(), cancelUpload: vi.fn(), restore: vi.fn() } }));

const name = 'openedge_x_20260101_030000.sql.gz';
const sent: RestoreChoice = { kind: 'upload', name, size: 100, encrypted: false, file: new File([new Uint8Array(100)], name) };
const listed: RestoreChoice = { kind: 'file', name, size: 100, encrypted: false };

const show = (choice: RestoreChoice) => {
    const onClose = vi.fn();
    const onStarted = vi.fn();
    const { unmount } = render(<RestoreDialog choice={choice} onClose={onClose} onStarted={onStarted} />);
    return { onClose, onStarted, unmount };
};
const button = (name: RegExp) => screen.getByRole('button', { name });
const go = () => fireEvent.click(button(/^(ripristina|restore)$/i));
const escape = () => fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });

/** An upload that has sent `n` of the 100 bytes and ends when told to. */
const sending = (n: number) => {
    let end: (e?: Error) => void = () => undefined;
    vi.mocked(backupApi.upload).mockImplementationOnce((_file, up: BackupUpload, onProgress) => {
        Object.assign(up, { id: 'u1', chunk: 10, sent: n });
        onProgress(n, false);
        return new Promise((resolve, reject) => { end = (e) => (e ? reject(e) : resolve()); });
    });
    return { end: (e?: Error) => end(e) };
};

describe('restore dialog', () => {
    beforeEach(() => {
        vi.resetAllMocks();
        vi.mocked(backupApi.cancelUpload).mockResolvedValue(undefined);
    });

    it('is not closed by a stray key while the file is being sent, only by Cancel', async () => {
        sending(93);
        const { onClose, unmount } = show(sent);
        go();
        await screen.findByText('93%');
        escape();
        expect(onClose).not.toHaveBeenCalled();
        fireEvent.click(button(/^(annulla|cancel)$/i));
        expect(onClose).toHaveBeenCalledTimes(1);
        unmount();
        expect(vi.mocked(backupApi.upload).mock.calls[0][3].aborted).toBe(true);
        expect(backupApi.cancelUpload).toHaveBeenCalledWith('u1');
    });

    it('is closed by Escape when nothing is going on', () => {
        const { onClose } = show(sent);
        escape();
        expect(onClose).toHaveBeenCalledTimes(1);
    });

    it('cannot be cancelled any more once the restore has been asked for', async () => {
        let start: (j: BackupJob) => void = () => undefined;
        vi.mocked(backupApi.restore).mockReturnValue(new Promise((r) => { start = r; }));
        const { onClose, onStarted } = show(listed);
        go();
        await waitFor(() => expect(backupApi.restore).toHaveBeenCalled());
        expect(button(/^(annulla|cancel)$/i)).toHaveProperty('disabled', true);
        escape();
        expect(onClose).not.toHaveBeenCalled();
        start({} as BackupJob);
        await waitFor(() => expect(onStarted).toHaveBeenCalled());
        expect(onClose).toHaveBeenCalledTimes(1);
    });

    it('does not take back a file whose restore may have started', async () => {
        vi.mocked(backupApi.upload).mockImplementation(async (_file, up) => { Object.assign(up, { id: 'u1', chunk: 10, sent: 100 }); });
        vi.mocked(backupApi.restore).mockReturnValue(new Promise(() => undefined));
        const { unmount } = show(sent);
        go();
        await waitFor(() => expect(backupApi.restore).toHaveBeenCalledWith({ upload: 'u1' }, ''));
        unmount();
        expect(backupApi.cancelUpload).not.toHaveBeenCalled();
    });

    it('goes on with an upload that stopped half way', async () => {
        const first = sending(40);
        const { onClose } = show(sent);
        go();
        await screen.findByText('40%');
        first.end(new Error('Network Error'));
        expect(await screen.findByRole('alert')).toBeTruthy();
        vi.mocked(backupApi.upload).mockImplementationOnce(async (_file, up) => {
            expect(up).toEqual({ id: 'u1', chunk: 10, sent: 40 });
            up.sent = 100;
        });
        vi.mocked(backupApi.restore).mockResolvedValue({} as BackupJob);
        fireEvent.click(button(/continua l'invio|continue sending/i));
        await waitFor(() => expect(onClose).toHaveBeenCalled());
        expect(backupApi.restore).toHaveBeenCalledWith({ upload: 'u1' }, '');
        expect(backupApi.cancelUpload).not.toHaveBeenCalled();
    });

    it('says that it is waiting for the connection', async () => {
        vi.mocked(backupApi.upload).mockImplementation((_file, _up, onProgress) => {
            onProgress(40, true);
            return new Promise(() => undefined);
        });
        show(sent);
        go();
        expect(await screen.findByText(/connessione con il server interrotta|connection to the server is lost/i)).toBeTruthy();
    });
});
