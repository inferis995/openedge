import { useEffect, useRef, useState } from 'react';
import { AlertTriangle, Loader2 } from '@/components/icons';
import { useTranslation } from 'react-i18next';

import { backupApi, type BackupUpload, type RestoreSource } from '@/api/backup';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { formatApiError } from '@/lib/api-error-handler';
import { fileSize } from '@/lib/backup';

export type RestoreChoice =
    | { kind: 'file' | 'remote'; name: string; size: number; encrypted: boolean }
    | { kind: 'upload'; name: string; size: number; encrypted: boolean; file: File };

const NOTHING: BackupUpload = { id: '', chunk: 0, sent: 0 };

interface Props {
    choice: RestoreChoice;
    onClose: () => void;
    onStarted: () => void;
}

/** Says what a restore does, takes the private key when one is needed, sends the file, starts it. */
const RestoreDialog = ({ choice, onClose, onStarted }: Props) => {
    const { t } = useTranslation();
    const [identity, setIdentity] = useState('');
    const [busy, setBusy] = useState(false);
    // Asked for: from here on the restore goes ahead, whatever happens to this dialog.
    const [starting, setStarting] = useState(false);
    const [progress, setProgress] = useState<{ percent: number; waiting: boolean } | null>(null);
    const [unfinished, setUnfinished] = useState(false);
    const [error, setError] = useState('');
    // Kept after a refusal: a mistyped key does not cost another upload, nor a
    // connection that drops what was sent before.
    const uploaded = useRef<BackupUpload>(NOTHING);
    const abort = useRef<AbortController | null>(null);

    useEffect(() => () => {
        abort.current?.abort();
        if (uploaded.current.id) void backupApi.cancelUpload(uploaded.current.id).catch(() => undefined);
    }, []);

    const start = async (source: RestoreSource) => {
        const mine = uploaded.current;
        uploaded.current = NOTHING; // the server's now
        setStarting(true);
        try {
            await backupApi.restore(source, identity);
        } catch (e) {
            uploaded.current = mine;
            throw e;
        } finally {
            setStarting(false);
        }
    };

    const go = async () => {
        setBusy(true);
        setError('');
        setUnfinished(false);
        try {
            if (choice.kind === 'upload') {
                if (!uploaded.current.id) uploaded.current = { ...NOTHING };
                const up = uploaded.current;
                if (up.sent < choice.size) {
                    abort.current = new AbortController();
                    setProgress({ percent: Math.floor((100 * up.sent) / choice.size), waiting: false });
                    try {
                        await backupApi.upload(choice.file, up, (percent, waiting) => setProgress({ percent, waiting }), abort.current.signal);
                    } finally {
                        setProgress(null);
                        setUnfinished(!!up.id && up.sent < choice.size);
                    }
                }
                await start({ upload: up.id });
            } else {
                await start(choice.kind === 'file' ? { file: choice.name } : { remote: choice.name });
            }
            onStarted();
            onClose();
        } catch (e) {
            if (!abort.current?.signal.aborted) setError(formatApiError(e).message);
        } finally {
            setBusy(false);
        }
    };

    return (
        // Escape or a click outside while it works would throw hours of upload away: Cancel is there for that.
        <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
            <DialogContent className="max-w-lg">
                <DialogHeader>
                    <DialogTitle>{t('ask.restore')}</DialogTitle>
                    <DialogDescription className="break-all font-mono text-xs">{choice.name} · {fileSize(choice.size)}</DialogDescription>
                </DialogHeader>
                <div className="space-y-4 text-sm">
                    <ul className="list-disc space-y-1 pl-5 text-muted-foreground">
                        <li>{t('backup.restore_step_copy')}</li>
                        <li>{t('backup.restore_step_swap')}</li>
                        <li>{t('backup.restore_step_after')}</li>
                    </ul>
                    {choice.encrypted && (
                        <div className="grid gap-1">
                            <Label htmlFor="bk-identity">{t('backup.identity')}</Label>
                            <Textarea id="bk-identity" value={identity} onChange={(e) => setIdentity(e.target.value)} rows={2} spellCheck={false}
                                autoComplete="off" placeholder="AGE-SECRET-KEY-1…" className="font-mono text-xs" disabled={busy} />
                            <p className="text-xs text-muted-foreground">{t('backup.identity_help')}</p>
                        </div>
                    )}
                    {progress && (
                        <div className="space-y-1" aria-live="polite">
                            <p className="flex justify-between text-xs text-muted-foreground"><span>{t('backup.uploading')}</span><span className="tabular-nums">{progress.percent}%</span></p>
                            <div className="h-2 overflow-hidden rounded-full bg-muted" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={progress.percent} aria-label={t('backup.uploading')}>
                                <div className="h-full rounded-full bg-primary transition-all" style={{ width: `${progress.percent}%` }} />
                            </div>
                            {progress.waiting && <p className="text-xs text-status-warning">{t('backup.upload_waiting')}</p>}
                        </div>
                    )}
                    {error && (
                        <p role="alert" className="flex gap-2 break-words text-sm text-destructive">
                            <AlertTriangle size={16} className="mt-0.5 shrink-0" aria-hidden />{error}
                        </p>
                    )}
                </div>
                <DialogFooter className="gap-2">
                    <Button variant="outline" onClick={onClose} disabled={starting}>{t('common.cancel')}</Button>
                    <Button variant="destructive" onClick={() => void go()} disabled={busy || (choice.encrypted && !identity.trim())}>
                        {busy && <Loader2 size={16} className="mr-2 animate-spin" aria-hidden />}{unfinished ? t('backup.upload_continue') : t('ask.restore_go')}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
};

export default RestoreDialog;
