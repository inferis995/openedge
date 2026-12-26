import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Paperclip, Trash2 } from '@/components/icons';
import { assessmentApi, type Assessment } from '@/api/assessment';
import { EmptyState } from '@/components/ui/empty-state';
import { IconButton } from '@/components/ui/icon-button';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError } from '@/lib/api-error-handler';
import { download } from '@/lib/assessmentUi';
import { confirmAction } from '@/lib/confirm';
import { formatBytes } from '@/lib/format';
import { fmtWhen } from './format';

/** The files collected during the interview, each with the fingerprint that proves it did not change. */
export function EvidenceTab({ org, a }: { org: number; a: Assessment }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const ev = useQuery({ queryKey: ['asm', 'evidence', org, a.id], queryFn: () => assessmentApi.evidence(org, a.id) });
    const del = useMutation({
        mutationFn: (eid: number) => assessmentApi.deleteEvidence(org, a.id, eid),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['asm', 'evidence', org, a.id] }),
        onError: (e) => showApiError(e, t('asm.evidence_delete_failed')),
    });
    const rows = ev.data ?? [];
    return (
        <QueryState isLoading={ev.isLoading} error={ev.data ? undefined : ev.error} onRetry={() => void ev.refetch()}>
            {rows.length === 0 ? <div className="rounded-lg border bg-card"><EmptyState icon={Paperclip} title={t('asm.no_evidence')} description={t('asm.no_evidence_help')} /></div> : (
                <div className="overflow-hidden rounded-lg border bg-card">
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('asm.file')}</TableHead><TableHead>{t('asm.question')}</TableHead><TableHead className="text-right">{t('asm.size')}</TableHead>
                            <TableHead>{t('asm.uploaded_by')}</TableHead><TableHead>{t('asm.uploaded_at')}</TableHead><TableHead className="max-lg:hidden">SHA-256</TableHead>
                            {a.can_write && <TableHead className="w-12"><span className="sr-only">{t('asm.actions_col')}</span></TableHead>}
                        </TableRow></TableHeader>
                        <TableBody>{rows.map((e) => (
                            <TableRow key={e.id}>
                                <TableCell><button type="button" className="text-left font-medium text-primary underline-offset-2 hover:underline max-sm:text-right"
                                    onClick={() => void download(() => assessmentApi.evidenceBlob(org, a.id, e.id), e.filename, t('asm.download_failed'))}>{e.filename}</button></TableCell>
                                <TableCell className="whitespace-nowrap">{e.question_id || <span className="text-muted-foreground">–</span>}</TableCell>
                                <TableCell className="whitespace-nowrap text-right">{formatBytes(e.size)}</TableCell>
                                <TableCell>{e.uploaded_by}</TableCell>
                                <TableCell className="whitespace-nowrap">{fmtWhen(e.uploaded_at, i18n.language)}</TableCell>
                                <TableCell className="font-mono text-xs text-muted-foreground max-lg:hidden max-sm:hidden!" title={e.sha256}>{e.sha256.slice(0, 16)}…</TableCell>
                                {a.can_write && <TableCell className="text-right"><IconButton size="sm" icon={Trash2} label={t('asm.evidence_delete')}
                                    onClick={async () => { if (await confirmAction({ title: t('asm.evidence_delete_confirm', { name: e.filename }), confirmLabel: t('asm.evidence_delete'), destructive: true })) del.mutate(e.id); }} /></TableCell>}
                            </TableRow>
                        ))}</TableBody>
                    </Table>
                </div>
            )}
        </QueryState>
    );
}
