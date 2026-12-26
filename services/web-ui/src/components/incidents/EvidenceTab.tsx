import { useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Paperclip, Upload } from '@/components/icons';
import { incidentsApi, type Evidence, type Incident } from '@/api/incidents';
import { useTimes } from '@/components/incidents/shared';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { saveBlob } from '@/lib/download';
import { formatBytes } from '@/lib/format';

/** The files that prove what happened, each kept with its fingerprint. */
export function EvidenceTab({ org, x, manager }: { org: number; x: Incident; manager: boolean }) {
    const { t } = useTranslation();
    const { short } = useTimes(x.timezone);
    const qc = useQueryClient();
    const picker = useRef<HTMLInputElement>(null);
    const list = useQuery({ queryKey: ['nis2', 'evidence', org, x.id], queryFn: () => incidentsApi.evidence(org, x.id) });
    const [note, setNote] = useState('');
    const upload = useMutation({
        mutationFn: (file: File) => {
            const fd = new FormData();
            fd.append('file', file);
            fd.append('note', note);
            fd.append('client_id', `${file.name}-${file.size}-${file.lastModified}`);
            return incidentsApi.uploadEvidence(org, x.id, fd);
        },
        onSuccess: () => { setNote(''); void qc.invalidateQueries({ queryKey: ['nis2'] }); },
        onError: (e) => showApiError(e, t('nis2.ev.upload_failed')),
    });
    const del = useMutation({
        mutationFn: (eid: number) => incidentsApi.deleteEvidence(org, x.id, eid),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['nis2'] }),
        onError: (e) => showApiError(e, t('nis2.ev.delete_failed')),
    });
    const download = (e: Evidence) => void incidentsApi.evidenceBlob(org, x.id, e.id).then((b) => saveBlob(b, e.filename)).catch((err) => showApiError(err));
    const askDelete = async (e: Evidence) => {
        if (await confirmAction({ title: t('nis2.ev.delete_title', { name: e.filename }), description: t('nis2.ev.delete_help'), confirmLabel: t('common.delete'), destructive: true })) del.mutate(e.id);
    };
    const rows = list.data ?? [];
    return (
        <div className="overflow-hidden rounded-lg border bg-card">
            <div className="grid items-end gap-3 border-b p-4 sm:grid-cols-[minmax(0,1fr)_auto] sm:px-5">
                <Field label={t('nis2.ev.note')} htmlFor="ev-note" optional>
                    <Input id="ev-note" value={note} onChange={(e) => setNote(e.target.value)} />
                </Field>
                <Button variant="outline" onClick={() => picker.current?.click()} disabled={upload.isPending}><Upload className="size-4" aria-hidden />{t(upload.isPending ? 'nis2.ev.uploading' : 'nis2.ev.upload')}</Button>
                <input ref={picker} type="file" hidden aria-label={t('nis2.ev.upload')} onChange={(e) => { const f = e.target.files?.[0]; if (f) upload.mutate(f); e.target.value = ''; }} />
                <p className="text-xs text-muted-foreground sm:col-span-2">{t('nis2.ev.help')}</p>
            </div>
            <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                {rows.length === 0 ? <EmptyState icon={Paperclip} title={t('nis2.ev.empty')} description={t('nis2.ev.empty_help')} /> : (
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('nis2.ev.file')}</TableHead><TableHead className="text-right">{t('nis2.ev.size')}</TableHead><TableHead>{t('nis2.ev.by')}</TableHead>
                            <TableHead>{t('nis2.ev.at')}</TableHead><TableHead>{t('nis2.rep.fingerprint')}</TableHead><TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                        </TableRow></TableHeader>
                        <TableBody>{rows.map((e) => (
                            <TableRow key={e.id}>
                                <TableCell><div>
                                    <button type="button" className="break-all text-left font-medium hover:underline" onClick={() => download(e)}>{e.filename}</button>
                                    {e.note && <span className="block text-muted-foreground">{e.note}</span>}
                                </div></TableCell>
                                <TableCell className="whitespace-nowrap text-right">{formatBytes(e.size)}</TableCell>
                                <TableCell>{e.uploaded_by}</TableCell>
                                <TableCell className="whitespace-nowrap">{short(e.uploaded_at)}</TableCell>
                                <TableCell><span className="font-mono text-xs text-muted-foreground" title={e.sha256}>{e.sha256.slice(0, 12)}</span></TableCell>
                                <TableCell>
                                    <RowActions label={e.filename} actions={[
                                        { id: 'download', label: t('nis2.ev.download'), onSelect: () => download(e) },
                                        ...(manager ? [{ id: 'delete', label: t('common.delete'), onSelect: () => void askDelete(e), destructive: true, separatorBefore: true }] : []),
                                    ]} />
                                </TableCell>
                            </TableRow>
                        ))}</TableBody>
                    </Table>
                )}
            </QueryState>
        </div>
    );
}
