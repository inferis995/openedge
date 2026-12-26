import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { FileText } from '@/components/icons';
import { incidentsApi, type Incident, type ReportRef } from '@/api/incidents';
import { ReportDialog } from '@/components/incidents/ReportDialog';
import { useTimes } from '@/components/incidents/shared';
import { RowActions } from '@/components/table/RowActions';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import { fromLocalInput } from '@/lib/incidents';

/** What was sent, each one a document that no longer changes, and the report the CSIRT may ask for. */
export function ReportsTab({ org, x, manager, onDone }: { org: number; x: Incident; manager: boolean; onDone: () => void }) {
    const { t } = useTranslation();
    const { short } = useTimes(x.timezone);
    const [due, setDue] = useState('');
    const [verify, setVerify] = useState<Record<number, boolean>>({});
    const [reading, setReading] = useState<ReportRef | null>(null);
    const request = useMutation({
        mutationFn: () => incidentsApi.requestIntermediate(org, x.id, { due_at: fromLocalInput(due) as string }),
        onSuccess: () => { setDue(''); onDone(); },
        onError: (e) => showApiError(e, t('nis2.update_failed')),
    });
    const check = (r: ReportRef) => void incidentsApi.report(org, x.id, r.id).then((s) => setVerify((v) => ({ ...v, [r.id]: s.valid && s.in_audit })))
        .catch((e) => showApiError(e));
    const pdf = (r: ReportRef) => void incidentsApi.reportPdf(org, x.id, r.id).then((b) => saveBlob(b, `${x.number.toLowerCase()}-${r.stage}-${r.id}.pdf`))
        .catch((e) => showApiError(e, t('nis2.pdf_failed')));
    const reports = x.reports ?? [];
    return (
        <div className="space-y-6">
            <div className="overflow-hidden rounded-lg border bg-card">
                {reports.length === 0 ? <EmptyState icon={FileText} title={t('nis2.rep.empty')} description={t('nis2.rep.empty_help')} /> : (
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('nis2.rep.stage')}</TableHead><TableHead>{t('nis2.submitted_at')}</TableHead><TableHead>{t('nis2.protocol')}</TableHead>
                            <TableHead>{t('nis2.channel')}</TableHead><TableHead>{t('nis2.rep.by')}</TableHead><TableHead>{t('nis2.rep.fingerprint')}</TableHead><TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                        </TableRow></TableHeader>
                        <TableBody>{reports.map((r) => (
                            <TableRow key={r.id}>
                                <TableCell><div>
                                    <button type="button" className="text-left font-medium hover:underline" onClick={() => setReading(r)}>{t(`nis2.stage.${r.stage}`)}</button>
                                    {r.drill && <Badge variant="outline" className="ml-2">{t('nis2.drill')}</Badge>}
                                </div></TableCell>
                                <TableCell className="whitespace-nowrap">{short(r.submitted_at)}</TableCell>
                                <TableCell>{r.protocol || <span className="text-muted-foreground">–</span>}</TableCell>
                                <TableCell>{t(`nis2.channels.${r.channel}`, { defaultValue: r.channel })}</TableCell>
                                <TableCell>{r.submitted_by}</TableCell>
                                <TableCell>
                                    <span className="flex flex-wrap items-center gap-x-2 max-sm:justify-end">
                                        <span className="font-mono text-xs text-muted-foreground" title={r.sha256}>{r.sha256.slice(0, 12)}</span>
                                        {verify[r.id] !== undefined && <StatusBadge tone={verify[r.id] ? 'good' : 'critical'}>{t(verify[r.id] ? 'nis2.rep.intact' : 'nis2.rep.altered')}</StatusBadge>}
                                    </span>
                                </TableCell>
                                <TableCell>
                                    <RowActions label={t(`nis2.stage.${r.stage}`)} actions={[
                                        { id: 'read', label: t('nis2.rep.read'), onSelect: () => setReading(r), primary: true },
                                        { id: 'pdf', label: t('nis2.download_pdf'), onSelect: () => pdf(r) },
                                        { id: 'verify', label: t('nis2.rep.verify'), onSelect: () => check(r) },
                                    ]} />
                                </TableCell>
                            </TableRow>
                        ))}</TableBody>
                    </Table>
                )}
            </div>
            {manager && (
                <section className="space-y-3 rounded-lg border bg-card p-4 sm:px-5">
                    <div>
                        <h3 className="text-base font-semibold">{t('nis2.rep.intermediate_title')}</h3>
                        <p className="max-w-[80ch] text-sm text-muted-foreground">{t('nis2.rep.intermediate_help')}</p>
                    </div>
                    <form className="flex flex-wrap items-end gap-3" onSubmit={(e) => { e.preventDefault(); if (due) request.mutate(); }}>
                        <Field label={t('nis2.rep.intermediate_due')} htmlFor="rep-due" className="w-full sm:w-64">
                            <Input id="rep-due" type="datetime-local" value={due} onChange={(e) => setDue(e.target.value)} />
                        </Field>
                        <Button type="submit" variant="outline" disabled={!due || request.isPending}>{t('nis2.rep.intermediate_request')}</Button>
                    </form>
                </section>
            )}
            {reading && <ReportDialog org={org} x={x} report={reading} onClose={() => setReading(null)} />}
        </div>
    );
}
