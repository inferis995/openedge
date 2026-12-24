import { useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Download, FileArchive, History, Trash2, Upload } from '@/components/icons';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';

import { backupApi, type BackupFile } from '@/api/backup';
import RestoreDialog, { type RestoreChoice } from '@/components/system/RestoreDialog';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { DataTablePagination } from '@/components/ui/data-table';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { InfoTip, Section } from '@/components/verticals/kit';
import { usePagination } from '@/hooks/useDataTable';
import { showApiError } from '@/lib/api-error-handler';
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
        if (!(await confirmAction({ title: t('backup.delete_ask', { when: when(f.created_at) }), description: `${f.filename}. ${t('ask.irreversible')}`, destructive: true }))) return;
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
    const { visible, ...pagination } = usePagination(here, 10);

    const restore = (f: Pick<BackupFile, 'filename' | 'size_bytes' | 'encrypted'>, kind: 'file' | 'remote') =>
        setChoice({ kind, name: f.filename, size: f.size_bytes, encrypted: f.encrypted });

    const upload = (
        <Button variant="outline" size="sm" disabled={busy} onClick={() => picker.current?.click()}>
            <Upload size={16} aria-hidden />{t('backup.restore_upload')}
        </Button>
    );

    return (
        <Section title={t('backup.files')} description={t('backup.files_desc')}
            actions={
                <>
                    <InfoTip label={t('backup.restore_upload')}>{t('backup.restore_upload_help')}</InfoTip>
                    {offsite && (
                        <Button variant="outline" size="sm" aria-expanded={showRemote} onClick={() => setShowRemote((v) => !v)}>
                            {showRemote ? t('backup.remote_hide') : t('backup.remote_show')}
                        </Button>
                    )}
                    {upload}
                    <input ref={picker} type="file" accept=".gz,.age,.zip" className="hidden" aria-label={t('backup.restore_upload')} data-testid="restore-file"
                        onChange={(e) => picked(e.target.files?.[0])} />
                </>
            }>
            {files.isPending && <PageSkeleton rows={2} />}
            {files.isError && <ErrorState title={t('backup.files_failed')} error={files.error} onRetry={() => void files.refetch()} />}
            {files.data && (
                <div className="overflow-hidden rounded-lg border bg-card">
                    {here.length === 0 ? <EmptyState icon={FileArchive} title={t('backup.files_none')} description={t('backup.files_none_desc')} /> : (
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('backup.col_file')}</TableHead>
                                    <TableHead>{t('backup.col_state')}</TableHead>
                                    <TableHead className="text-right">{t('backup.col_size')}</TableHead>
                                    <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {visible.map((f) => (
                                    <TableRow key={f.filename}>
                                        <TableCell>
                                            <div className="min-w-0">
                                                <div className="font-medium">{when(f.created_at)}</div>
                                                <div className="break-all font-mono text-xs text-muted-foreground">{f.filename}</div>
                                            </div>
                                        </TableCell>
                                        <TableCell>
                                            {f.tested_at || f.encrypted || f.s3_key
                                                ? [f.tested_at && t('backup.tag_tested'), f.encrypted && t('backup.tag_encrypted'), f.s3_key && t('backup.tag_offsite')].filter(Boolean).join(', ')
                                                : <span className="text-muted-foreground">–</span>}
                                        </TableCell>
                                        <TableCell className="whitespace-nowrap text-right">{fileSize(f.size_bytes)}</TableCell>
                                        <TableCell>
                                            <RowActions label={f.filename} actions={[
                                                { id: 'restore', label: t('backup.restore_this'), icon: History, onSelect: () => restore(f, 'file'), primary: true, disabled: busy },
                                                { id: 'download', label: t('backup.download'), icon: Download, onSelect: () => void download(f) },
                                                { id: 'delete', label: t('common.delete'), icon: Trash2, onSelect: () => void remove(f), destructive: true, separatorBefore: true, disabled: busy },
                                            ]} />
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    )}
                </div>
            )}
            <DataTablePagination {...pagination} />
            {elsewhere > 0 && <p className="text-sm text-muted-foreground">{t('backup.files_elsewhere', { count: elsewhere })}</p>}

            {offsite && showRemote && (
                <div className="space-y-3 pt-3">
                    <h3 className="text-sm font-semibold">{t('backup.remote_title')}</h3>
                    {remote.isFetching && !remote.data && <PageSkeleton rows={2} />}
                    {remote.isError && <ErrorState title={t('backup.remote_failed')} error={remote.error} onRetry={() => void remote.refetch()} />}
                    {remote.data?.length === 0 && <p className="text-sm text-muted-foreground">{t('backup.remote_none')}</p>}
                    {!!remote.data?.length && (
                        <div className="max-h-96 overflow-y-auto rounded-lg border bg-card">
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('backup.col_file')}</TableHead>
                                        <TableHead className="text-right">{t('backup.col_size')}</TableHead>
                                        <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {remote.data.map((f) => (
                                        <TableRow key={f.filename}>
                                            <TableCell className="break-all font-mono text-xs">{f.filename}</TableCell>
                                            <TableCell className="whitespace-nowrap text-right">{fileSize(f.size_bytes)}</TableCell>
                                            <TableCell className="text-right">
                                                <Button variant="outline" size="sm" disabled={busy} onClick={() => restore(f, 'remote')}>{t('backup.restore_this')}</Button>
                                            </TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                    )}
                </div>
            )}
            {choice && <RestoreDialog choice={choice} onClose={() => setChoice(null)} onStarted={onStarted} />}
        </Section>
    );
};

export default BackupFilesCard;
