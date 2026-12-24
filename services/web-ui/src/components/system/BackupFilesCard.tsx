import { useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Cloud, Download, FileArchive, Loader2, RotateCcw, Trash2, Upload } from '@/components/icons';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';

import { backupApi, type BackupFile } from '@/api/backup';
import { SettingsCard } from '@/components/settings/SettingsCard';
import RestoreDialog, { type RestoreChoice } from '@/components/system/RestoreDialog';
import { Button } from '@/components/ui/button';
import { StatusBadge } from '@/components/ui/status-badge';
import { formatApiError, showApiError } from '@/lib/api-error-handler';
import { fileSize, when } from '@/lib/backup';
import { confirmAction } from '@/lib/confirm';

interface Props {
    /** Copies go to an S3 storage. */
    offsite: boolean;
    /** An operation is running: nothing else can start. */
    busy: boolean;
    onStarted: () => void;
}

/** The backups that can be restored: on the server, in the S3 storage, on the administrator's computer. */
const BackupFilesCard = ({ offsite, busy, onStarted }: Props) => {
    const { t } = useTranslation();
    const [choice, setChoice] = useState<RestoreChoice | null>(null);
    const [showRemote, setShowRemote] = useState(false);
    const picker = useRef<HTMLInputElement>(null);

    const files = useQuery({ queryKey: ['backup', 'files'], queryFn: backupApi.files });
    const remote = useQuery({ queryKey: ['backup', 'remote'], queryFn: backupApi.remote, enabled: offsite && showRemote, retry: false });

    const download = async (f: BackupFile) => {
        try { await backupApi.download(f.filename); } catch (e) { showApiError(e); }
    };
    const remove = async (f: BackupFile) => {
        if (!(await confirmAction({ title: t('ask.delete_named', { name: f.filename }), description: t('ask.irreversible'), destructive: true }))) return;
        try {
            await backupApi.remove(f.filename);
            toast.success(t('backup.deleted'));
        } catch (e) {
            showApiError(e);
        }
        void files.refetch();
    };
    const picked = (file?: File) => {
        if (file) setChoice({ kind: 'upload', name: file.name, size: file.size, encrypted: file.name.toLowerCase().endsWith('.age'), file });
        if (picker.current) picker.current.value = '';
    };

    const here = (files.data ?? []).filter((f) => f.here);
    const elsewhere = (files.data?.length ?? 0) - here.length;

    return (
        <SettingsCard title={t('backup.files')} description={t('backup.files_desc')}>
            <div className="space-y-3">
                {files.isPending && <Loader2 size={16} className="animate-spin text-muted-foreground" aria-label={t('backup.loading')} />}
                {files.isError && <p role="alert" className="text-sm text-destructive">{formatApiError(files.error).message}</p>}
                {files.data && here.length === 0 && <p className="text-sm text-muted-foreground">{t('backup.files_none')}</p>}
                {here.length > 0 && (
                    <ul className="max-h-96 divide-y overflow-y-auto rounded-md border">
                        {here.map((f) => (
                            <li key={f.filename} className="flex flex-col gap-2 p-3 sm:flex-row sm:items-center sm:justify-between">
                                <div className="min-w-0 space-y-1">
                                    <p className="flex items-center gap-2 text-sm font-medium">
                                        <FileArchive size={16} className="shrink-0 text-muted-foreground" aria-hidden />{when(f.created_at)}
                                        <span className="font-normal text-muted-foreground">{fileSize(f.size_bytes)}</span>
                                    </p>
                                    <p className="break-all font-mono text-xs text-muted-foreground">{f.filename}</p>
                                    <div className="flex flex-wrap gap-1">
                                        {f.encrypted && <StatusBadge tone="info" dot={false}>{t('backup.tag_encrypted')}</StatusBadge>}
                                        {f.s3_key && <StatusBadge tone="info" dot={false}>{t('backup.tag_offsite')}</StatusBadge>}
                                        {f.tested_at && <StatusBadge tone="good">{t('backup.tag_tested')}</StatusBadge>}
                                    </div>
                                </div>
                                <div className="flex shrink-0 gap-1">
                                    <Button variant="outline" size="sm" disabled={busy}
                                        onClick={() => setChoice({ kind: 'file', name: f.filename, size: f.size_bytes, encrypted: f.encrypted })}>
                                        <RotateCcw size={14} className="mr-2" aria-hidden />{t('ask.restore_go')}
                                    </Button>
                                    <Button variant="ghost" size="sm" onClick={() => void download(f)} aria-label={t('backup.download_named', { name: f.filename })}>
                                        <Download size={16} aria-hidden />
                                    </Button>
                                    <Button variant="ghost" size="sm" disabled={busy} onClick={() => void remove(f)} aria-label={t('backup.delete_named', { name: f.filename })}>
                                        <Trash2 size={16} className="text-destructive" aria-hidden />
                                    </Button>
                                </div>
                            </li>
                        ))}
                    </ul>
                )}
                {elsewhere > 0 && <p className="text-xs text-muted-foreground">{t('backup.files_elsewhere', { count: elsewhere })}</p>}

                <div className="flex flex-wrap gap-2">
                    <Button variant="outline" size="sm" disabled={busy} onClick={() => picker.current?.click()}>
                        <Upload size={14} className="mr-2" aria-hidden />{t('backup.restore_upload')}
                    </Button>
                    <input ref={picker} type="file" accept=".gz,.age,.zip" className="hidden" aria-label={t('backup.restore_upload')} data-testid="restore-file"
                        onChange={(e) => picked(e.target.files?.[0])} />
                    {offsite && (
                        <Button variant="outline" size="sm" aria-expanded={showRemote} onClick={() => setShowRemote((v) => !v)}>
                            <Cloud size={14} className="mr-2" aria-hidden />{t('backup.remote_show')}
                        </Button>
                    )}
                </div>
                <p className="text-xs text-muted-foreground">{t('backup.restore_upload_help')}</p>

                {offsite && showRemote && (
                    <div className="space-y-2 rounded-md border p-3">
                        {remote.isFetching && <Loader2 size={16} className="animate-spin text-muted-foreground" aria-label={t('backup.loading')} />}
                        {remote.isError && <p role="alert" className="break-words text-sm text-destructive">{formatApiError(remote.error).message}</p>}
                        {remote.data?.length === 0 && <p className="text-sm text-muted-foreground">{t('backup.remote_none')}</p>}
                        <ul className="max-h-72 divide-y overflow-y-auto">
                            {remote.data?.map((f) => (
                                <li key={f.filename} className="flex flex-col gap-2 py-2 sm:flex-row sm:items-center sm:justify-between">
                                    <p className="min-w-0 break-all font-mono text-xs">{f.filename} <span className="text-muted-foreground">{fileSize(f.size_bytes)}</span></p>
                                    <Button variant="outline" size="sm" disabled={busy}
                                        onClick={() => setChoice({ kind: 'remote', name: f.filename, size: f.size_bytes, encrypted: f.encrypted })}>
                                        <RotateCcw size={14} className="mr-2" aria-hidden />{t('ask.restore_go')}
                                    </Button>
                                </li>
                            ))}
                        </ul>
                    </div>
                )}
            </div>
            {choice && <RestoreDialog choice={choice} onClose={() => setChoice(null)} onStarted={onStarted} />}
        </SettingsCard>
    );
};

export default BackupFilesCard;
