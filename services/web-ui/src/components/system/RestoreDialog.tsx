import { useEffect, useRef, useState } from 'react';
import { AlertTriangle, Loader2 } from '@/components/icons';
import { useTranslation } from 'react-i18next';

import { backupApi, type RestoreSource } from '@/api/backup';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { formatApiError } from '@/lib/api-error-handler';
import { fileSize } from '@/lib/backup';

export type RestoreChoice =
    | { kind: 'file' | 'remote'; name: string; size: number; encrypted: boolean }
    | { kind: 'upload'; name: string; size: number; encrypted: boolean; file: File };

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
    const [percent, setPercent] = useState<number | null>(null);
    const [error, setError] = useState('');
    // Kept after a refusal: a mistyped key does not cost another upload.
    const uploaded = useRef('');
    const abort = useRef<AbortController | null>(null);

    useEffect(() => () => {
        abort.current?.abort();
        if (uploaded.current) void backupApi.cancelUpload(uploaded.current).catch(() => undefined);
    }, []);

    const go = async () => {
        setBusy(true);
        setError('');
        try {
            let source: RestoreSource;
            if (choice.kind === 'upload') {
                if (!uploaded.current) {
                    abort.current = new AbortController();
                    setPercent(0);
                    uploaded.current = await backupApi.upload(choice.file, setPercent, abort.current.signal);
                    setPercent(null);
                }
                source = { upload: uploaded.current };
            } else {
                source = choice.kind === 'file' ? { file: choice.name } : { remote: choice.name };
            }
            await backupApi.restore(source, identity);
            uploaded.current = ''; // the server's now
            onStarted();
            onClose();
        } catch (e) {
            if (!abort.current?.signal.aborted) setError(formatApiError(e).message);
        } finally {
            setPercent(null);
            setBusy(false);
        }
    };

    return (
        <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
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
                    {percent !== null && (
                        <div className="space-y-1" aria-live="polite">
                            <p className="flex justify-between text-xs text-muted-foreground"><span>{t('backup.uploading')}</span><span className="tabular-nums">{percent}%</span></p>
                            <div className="h-2 overflow-hidden rounded-full bg-muted" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={percent} aria-label={t('backup.uploading')}>
                                <div className="h-full rounded-full bg-primary transition-all" style={{ width: `${percent}%` }} />
                            </div>
                        </div>
                    )}
                    {error && (
                        <p role="alert" className="flex gap-2 break-words text-sm text-destructive">
                            <AlertTriangle size={16} className="mt-0.5 shrink-0" aria-hidden />{error}
                        </p>
                    )}
                </div>
                <DialogFooter className="gap-2">
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button variant="destructive" onClick={() => void go()} disabled={busy || (choice.encrypted && !identity.trim())}>
                        {busy && <Loader2 size={16} className="mr-2 animate-spin" aria-hidden />}{t('ask.restore_go')}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
};

export default RestoreDialog;
