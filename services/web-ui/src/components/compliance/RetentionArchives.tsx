import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Archive as ArchiveIcon, Download, ShieldCheck } from '@/components/icons';

import { complianceApi } from '@/api/compliance';
import { RowActions } from '@/components/table/RowActions';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import { formatBytes } from '@/lib/format';
import { fmtDay } from '@/lib/mesFormat';
import Hash from './Hash';
import TabIntro from './TabIntro';
import { stamp } from './stamp';

/** What was archived before being deleted: the signed files, to take away or to check. */
export default function RetentionArchives() {
    const { t, i18n } = useTranslation();
    const num = (n: number) => n.toLocaleString(i18n.language);
    const { data: list = [], isLoading, error, refetch } = useQuery({ queryKey: ['ret-archives'], queryFn: complianceApi.archives });
    const download = async (id: number, cls: string) => {
        try {
            saveBlob(await complianceApi.downloadArchive(id), `archive-${id}-${cls}.zip`);
        } catch (e) {
            showApiError(e, t('compliance.audit.export_failed'));
        }
    };
    const verify = async (id: number) => {
        try {
            const c = await complianceApi.verifyArchive(id);
            if (c.ok) showApiSuccess(t('compliance.archives.ok', { rows: num(c.rows), files: c.files }));
            else showApiError(new Error((c.problems ?? []).join('; ')), t('compliance.archives.bad'));
        } catch (e) {
            showApiError(e, t('compliance.archives.bad'));
        }
    };
    return (
        <div className="space-y-4">
            <TabIntro text={t('compliance.archives.help')} />
            <QueryState isLoading={isLoading} error={list.length ? undefined : error} onRetry={() => void refetch()}>
                <div className="rounded-lg border bg-card">
                    {list.length === 0 ? <EmptyState icon={ArchiveIcon} title={t('compliance.archives.empty')} description={t('compliance.archives.empty_hint')} /> : (
                        <Table>
                            <TableHeader><TableRow>
                                <TableHead className="text-right">{t('compliance.audit.seq')}</TableHead><TableHead>{t('compliance.when')}</TableHead><TableHead>{t('compliance.retention.class')}</TableHead>
                                <TableHead className="text-right">{t('compliance.archives.rows')}</TableHead><TableHead className="text-right">{t('compliance.archives.deleted')}</TableHead>
                                <TableHead>{t('compliance.archives.file')}</TableHead><TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                            </TableRow></TableHeader>
                            <TableBody>
                                {list.map((a) => (
                                    <TableRow key={a.id}>
                                        <TableCell className="text-right">{a.id}</TableCell>
                                        <TableCell className="sm:whitespace-nowrap">{stamp(a.created_at)}</TableCell>
                                        <TableCell><div>{t(`compliance.class.${a.data_class}`)}{a.range_to && <span className="block text-xs text-muted-foreground">{t('compliance.archives.up_to', { day: fmtDay(a.range_to) })}</span>}</div></TableCell>
                                        <TableCell className="text-right">{num(a.rows)}</TableCell>
                                        <TableCell className="text-right">{num(a.deleted_rows)}</TableCell>
                                        <TableCell><div>{formatBytes(a.size_bytes)}<span className="block"><Hash value={a.sha256} /></span></div></TableCell>
                                        <TableCell>
                                            <RowActions label={t('compliance.archives.name', { id: a.id })} actions={[
                                                { id: 'verify', label: t('compliance.archives.verify'), icon: ShieldCheck, onSelect: () => void verify(a.id) },
                                                { id: 'download', label: t('compliance.archives.download'), icon: Download, onSelect: () => void download(a.id, a.data_class) },
                                            ]} />
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    )}
                </div>
            </QueryState>
        </div>
    );
}
