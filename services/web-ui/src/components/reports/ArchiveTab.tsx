import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Archive, Download } from '@/components/icons';

import { type ArchiveEntry, type ReportFormat, reportsApi } from '@/api/reports';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { saveBlob } from '@/lib/download';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { dateTime, DELIVERY_TONE, FORMAT_LABEL, humanSize, periodText, useCanManageReports } from './shared';

/** The reports made so far, with their files. */
export default function ArchiveTab() {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const qc = useQueryClient();
    const canManage = useCanManageReports();
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const { data: archive = [], isLoading, error, refetch } = useQuery({
        queryKey: ['report-archive', orgId], queryFn: reportsApi.archive, refetchInterval: 15000,
    });
    const remove = useMutation({
        mutationFn: reportsApi.deleteArchive,
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['report-archive'] }),
        onError: (e) => showApiError(e),
    });
    const download = async (a: ArchiveEntry, format: ReportFormat) => {
        try {
            const { blob, name } = await reportsApi.download(a.id, format);
            saveBlob(blob, name);
        } catch (e) {
            showApiError(e);
        }
    };
    const copyLink = async (a: ArchiveEntry, format: ReportFormat) => {
        try {
            const { path, expires_at } = await reportsApi.link(a.id, format);
            await navigator.clipboard.writeText(window.location.origin + path);
            toast.success(t('scheduledReports.link_copied', { date: dateTime(expires_at, lang) }));
        } catch (e) {
            showApiError(e);
        }
    };

    return (
        <QueryState isLoading={isLoading} error={archive.length === 0 ? error : undefined} onRetry={() => void refetch()}>
            {archive.length === 0 ? (
                <EmptyState icon={Archive} title={t('scheduledReports.no_archive')} description={t('scheduledReports.no_archive_desc')} className="rounded-lg border bg-card" />
            ) : (
                <Card className="overflow-hidden">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('scheduledReports.archive.title')}</TableHead>
                                <TableHead>{t('scheduledReports.archive.period')}</TableHead>
                                <TableHead>{t('scheduledReports.archive.generated')}</TableHead>
                                <TableHead>{t('scheduledReports.archive.delivery')}</TableHead>
                                <TableHead>{t('scheduledReports.archive.files')}</TableHead>
                                <TableHead className="w-12" />
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {archive.map((a) => (
                                <TableRow key={a.id}>
                                    <TableCell className="font-medium">{a.title}</TableCell>
                                    <TableCell title={a.timezone}>{periodText(a, lang)}</TableCell>
                                    <TableCell className="text-muted-foreground">{dateTime(a.created_at, lang)}</TableCell>
                                    <TableCell>
                                        <span title={a.delivery.error ?? a.delivery.note ?? a.delivery.recipients?.join(', ')}>
                                            <StatusBadge tone={DELIVERY_TONE[a.delivery_status] ?? 'neutral'}>
                                                {t(`scheduledReports.delivery.${a.delivery_status}`, { defaultValue: a.delivery_status })}
                                            </StatusBadge>
                                        </span>
                                        {a.delivery.error && a.delivery_status !== 'sent' && (
                                            <p className="max-w-72 text-xs text-muted-foreground max-sm:text-right">{a.delivery.error}</p>
                                        )}
                                    </TableCell>
                                    <TableCell>
                                        <div className="flex flex-wrap gap-2 max-sm:justify-end">
                                            {a.files.map((f) => (
                                                <Button key={f.format} variant="outline" size="sm" onClick={() => void download(a, f.format)}>
                                                    <Download size={16} aria-hidden /> {FORMAT_LABEL[f.format]}
                                                    <span className="font-normal text-muted-foreground">{humanSize(f.size, lang)}</span>
                                                </Button>
                                            ))}
                                        </div>
                                    </TableCell>
                                    <TableCell className="py-1">
                                        <RowActions label={a.title} actions={[
                                            ...a.files.map((f) => ({
                                                id: `link-${f.format}`, label: t('scheduledReports.copy_link', { format: FORMAT_LABEL[f.format] }),
                                                onSelect: () => void copyLink(a, f.format),
                                            })),
                                            ...(canManage ? [{
                                                id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true,
                                                onSelect: () => void confirmAction({ title: t('scheduledReports.delete_archive'), destructive: true })
                                                    .then((ok) => ok && remove.mutate(a.id)),
                                            }] : []),
                                        ]} />
                                    </TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </Card>
            )}
        </QueryState>
    );
}
