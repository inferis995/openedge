import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, Download } from '@/components/icons';
import { incidentsApi, type Incident, type ReportRef } from '@/api/incidents';
import { DraftView } from '@/components/incidents/DraftView';
import { useTimes } from '@/components/incidents/shared';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { showApiError } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';

/** A report as it was sent: when, how, by whom, its content frozen that day and whether it is still the same. */
export function ReportDialog({ org, x, report, onClose }: { org: number; x: Incident; report: ReportRef; onClose: () => void }) {
    const { t } = useTranslation();
    const { full } = useTimes(x.timezone);
    const doc = useQuery({ queryKey: ['nis2', 'report', org, x.id, report.id], queryFn: () => incidentsApi.report(org, x.id, report.id) });
    const intact = !!doc.data && doc.data.valid && doc.data.in_audit;
    return (
        <Dialog open onOpenChange={(v) => { if (!v) onClose(); }}>
            <DialogContent className="max-w-3xl">
                <DialogHeader>
                    <DialogTitle>{t(`nis2.stage.${report.stage}`)}</DialogTitle>
                    <DialogDescription>{x.number}, {x.title}</DialogDescription>
                </DialogHeader>
                <DetailList>
                    <DetailItem label={t('nis2.submitted_at')}>{full(report.submitted_at)}</DetailItem>
                    <DetailItem label={t('nis2.channel')}>{t(`nis2.channels.${report.channel}`, { defaultValue: report.channel })}</DetailItem>
                    <DetailItem label={t('nis2.protocol')}>{report.protocol || <span className="font-normal text-muted-foreground">–</span>}</DetailItem>
                    {report.recipient && <DetailItem label={t('nis2.rep.recipient')}>{report.recipient}</DetailItem>}
                    <DetailItem label={t('nis2.rep.by')}>{report.submitted_by}</DetailItem>
                    {report.note && <DetailItem label={t('nis2.note')}>{report.note}</DetailItem>}
                    <DetailItem label={t('nis2.rep.fingerprint')}>
                        <span className="flex flex-col items-end gap-1">
                            <span className="break-all font-mono text-xs font-normal">{report.sha256}</span>
                            {doc.data && intact && <StatusBadge tone="good">{t('nis2.rep.intact')}</StatusBadge>}
                        </span>
                    </DetailItem>
                    {report.audit_seq && <DetailItem label={t('nis2.rep.audit')}>{report.audit_seq}</DetailItem>}
                </DetailList>
                {doc.data && !intact && <Alert variant="destructive"><AlertTriangle aria-hidden /><AlertDescription>{t('nis2.rep.altered_help')}</AlertDescription></Alert>}
                <QueryState isLoading={doc.isLoading} error={doc.error} onRetry={() => void doc.refetch()} skeleton="form">
                    {doc.data?.snapshot.draft && <DraftView d={doc.data.snapshot.draft} />}
                </QueryState>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.close')}</Button>
                    <Button onClick={() => void incidentsApi.reportPdf(org, x.id, report.id).then((b) => saveBlob(b, `${x.number.toLowerCase()}-${report.stage}-${report.id}.pdf`))
                        .catch((e) => showApiError(e, t('nis2.pdf_failed')))}>
                        <Download className="size-4" aria-hidden />{t('nis2.download_pdf')}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
