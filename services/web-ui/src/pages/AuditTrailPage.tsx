import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Anchor as AnchorIcon, Download, Link2, Search, ShieldAlert, ShieldCheck } from '@/components/icons';

import { complianceApi, type AuditEntry, type AuditFilter, type VerifyResult } from '@/api/compliance';
import { useAuthStore } from '@/stores/useAuthStore';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import { fmtTime } from '@/lib/mesFormat';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { StatusBadge } from '@/components/ui/status-badge';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { InfoTip } from '@/components/verticals/kit';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';
import { PageHeader } from '@/components/ui/page-header';

const short = (h: string) => (h ? `${h.slice(0, 10)}…` : '—');

/** The tamper-evident audit trail: the chain's state, the records, verification. */
const AuditTrailPage = () => {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { isAdmin } = useAuthStore();
    const [draft, setDraft] = useState<AuditFilter>({});
    const [filter, setFilter] = useState<AuditFilter>({ limit: 200 });
    const [open, setOpen] = useState<AuditEntry | null>(null);
    const [verified, setVerified] = useState<VerifyResult | null>(null);
    const { data: status } = useQuery({ queryKey: ['audit-status'], queryFn: complianceApi.auditStatus, refetchInterval: 60_000 });
    const { data: records = [], isLoading, error: recordsError, refetch: refetchRecords } = useQuery({ queryKey: ['audit-records', filter], queryFn: () => complianceApi.auditRecords(filter) });

    const verify = useMutation({
        mutationFn: () => complianceApi.verify(),
        onSuccess: (r) => {
            setVerified(r);
            qc.invalidateQueries({ queryKey: ['audit-status'] });
            if (r.result.ok) showApiSuccess(t('compliance.audit.intact', { n: r.result.checked }));
        },
        onError: (e) => showApiError(e, t('compliance.audit.verify_failed')),
    });
    const anchor = useMutation({
        mutationFn: complianceApi.anchorNow,
        onSuccess: (a) => {
            qc.invalidateQueries({ queryKey: ['audit-status'] });
            saveBlob(new Blob([JSON.stringify(a, null, 2)], { type: 'application/json' }), `audit-anchor-org${a.digest.org_id}-seq${a.digest.seq}.json`);
            showApiSuccess(t('compliance.audit.anchored', { seq: a.digest.seq }));
        },
        onError: (e) => showApiError(e, t('compliance.audit.anchor_failed')),
    });
    const exportAudit = async (format: 'csv' | 'jsonl') => {
        try {
            saveBlob(await complianceApi.exportAudit(filter, format), `audit-trail.${format}`);
        } catch (e) {
            showApiError(e, t('compliance.audit.export_failed'));
        }
    };

    const last = verified ? { ok: verified.result.ok, at: verified.result.verified_at, seq: verified.result.broken?.seq, kind: verified.result.broken?.kind }
        : status?.last_verification ? { ok: status.last_verification.ok, at: status.last_verification.verified_at, seq: status.last_verification.first_broken_seq, kind: status.last_verification.reason }
            : null;

    return (
        <div className="space-y-6">
            <PageHeader
                title={t('compliance.audit.title')}
                icon={Link2}
                description={t('compliance.audit.subtitle')}
                actions={<>
                <div className="flex flex-wrap gap-2">
                    <Button onClick={() => verify.mutate()} disabled={verify.isPending}><ShieldCheck size={16} /> {t('compliance.audit.verify')}</Button>
                    {isAdmin() && <Button variant="outline" onClick={() => anchor.mutate()} disabled={anchor.isPending}><AnchorIcon size={16} /> {t('compliance.audit.anchor_now')}</Button>}
                    <Button variant="outline" onClick={() => exportAudit('csv')}><Download size={16} /> CSV</Button>
                    <Button variant="outline" onClick={() => exportAudit('jsonl')}><Download size={16} /> JSON</Button>
                </div>
                </>}
            />

            {status?.sealing && <div className="rounded-lg border border-status-warning bg-status-warning/5 p-3 text-sm" role="status">{t('compliance.audit.sealing')}</div>}

            <div className="grid gap-3 md:grid-cols-3">
                <div className={`rounded-lg border p-4 ${last && !last.ok ? 'border-status-critical bg-status-critical/5' : ''}`}>
                    <div className="flex items-center gap-1 text-xs text-muted-foreground">{t('compliance.audit.chain_state')}<InfoTip>{t('vx.audit.chain_help')}</InfoTip></div>
                    {!last ? <div className="text-lg font-semibold">{t('compliance.audit.never_verified')}</div> : last.ok ? (
                        <div className="flex items-center gap-2 text-lg font-semibold text-status-good"><ShieldCheck size={18} /> {t('compliance.audit.state_ok')}</div>
                    ) : (
                        <div className="text-status-critical">
                            <div className="flex items-center gap-2 text-lg font-semibold"><ShieldAlert size={18} /> {t('compliance.audit.state_broken')}</div>
                            <div className="text-sm">{t('compliance.audit.first_broken', { seq: last.seq ?? '?', kind: last.kind ?? '' })}</div>
                        </div>
                    )}
                    {last && <div className="text-xs text-muted-foreground">{fmtTime(last.at)}</div>}
                </div>
                <div className="rounded-lg border p-4">
                    <div className="text-xs text-muted-foreground">{t('compliance.audit.head')}</div>
                    <div className="text-lg font-semibold tabular-nums">#{status?.head.seq ?? '—'}</div>
                    <div className="truncate font-mono text-xs text-muted-foreground" title={status?.head.hash}>{status?.head.hash}</div>
                    {!!status?.head.purged_through_seq && <div className="text-xs">{t('compliance.audit.purged', { seq: status.head.purged_through_seq })}</div>}
                </div>
                <div className="rounded-lg border p-4">
                    <div className="text-xs text-muted-foreground">{t('compliance.audit.last_anchor')}</div>
                    <div className="text-sm">{status?.last_anchor ? `#${status.last_anchor.digest.seq} — ${fmtTime(status.last_anchor.digest.anchored_at)}` : '—'}</div>
                    <div className="text-xs text-muted-foreground">
                        {status?.anchor_dir_configured ? t('compliance.audit.anchor_dir_on') : t('compliance.audit.anchor_dir_off')}
                    </div>
                    <div className="font-mono text-xs text-muted-foreground">{t('compliance.audit.key')}: {status?.signing_key.fingerprint}</div>
                </div>
            </div>

            <form className="grid gap-3 rounded-lg border p-3 md:grid-cols-6" onSubmit={(e) => { e.preventDefault(); setFilter({ ...draft, limit: 200 }); }}>
                <Field label={t('compliance.audit.action')}><Input placeholder="tag. / esign. / login" value={draft.action ?? ''} onChange={(e) => setDraft({ ...draft, action: e.target.value })} /></Field>
                <Field label={t('compliance.audit.user')}><Input value={draft.username ?? ''} onChange={(e) => setDraft({ ...draft, username: e.target.value })} /></Field>
                <Field label={t('compliance.from')}><Input type="date" value={draft.from ?? ''} onChange={(e) => setDraft({ ...draft, from: e.target.value })} /></Field>
                <Field label={t('compliance.to')}><Input type="date" value={draft.to ?? ''} onChange={(e) => setDraft({ ...draft, to: e.target.value })} /></Field>
                <Field label={t('compliance.audit.outcome')}>
                    <NativeSelect className="w-full" value={draft.success ?? ''} onChange={(e) => setDraft({ ...draft, success: e.target.value })}>
                        <option value="">{t('compliance.all')}</option>
                        <option value="true">{t('compliance.audit.succeeded')}</option>
                        <option value="false">{t('compliance.audit.failed')}</option>
                    </NativeSelect>
                </Field>
                <div className="flex items-end gap-2">
                    <Input placeholder={t('compliance.audit.search')} value={draft.q ?? ''} onChange={(e) => setDraft({ ...draft, q: e.target.value })} />
                    <Button type="submit" size="icon" title={t('compliance.audit.search')} aria-label={t('compliance.audit.search')}><Search size={16} /></Button>
                </div>
            </form>

            {isLoading ? <PageSkeleton variant="table" /> : recordsError ? <ErrorState error={recordsError} onRetry={() => void refetchRecords()} /> : records.length === 0 ? <EmptyState icon={Link2} title={t('compliance.audit.empty')} description={t('vx.audit.empty_hint')} /> : (
                <div className="overflow-x-auto rounded-md border">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>#</TableHead>
                                <TableHead>{t('compliance.when')}</TableHead>
                                <TableHead>{t('compliance.audit.user')}</TableHead>
                                <TableHead>{t('compliance.audit.action')}</TableHead>
                                <TableHead>{t('compliance.audit.outcome')}</TableHead>
                                <TableHead>{t('compliance.audit.details')}</TableHead>
                                <TableHead><span className="inline-flex items-center gap-1">{t('vx.audit.hash')}<InfoTip>{t('vx.audit.hash_help')}</InfoTip></span></TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {records.map((r) => {
                                const broken = last && !last.ok && last.seq === r.seq;
                                return (
                                    <TableRow key={r.id} className={`cursor-pointer ${broken ? 'bg-status-critical/10' : ''}`} onClick={() => setOpen(r)}>
                                        <TableCell className="tabular-nums">{r.seq}</TableCell>
                                        <TableCell className="whitespace-nowrap">{fmtTime(r.at)}</TableCell>
                                        <TableCell>{r.username || '—'}</TableCell>
                                        <TableCell className="font-mono text-xs">{r.action}{r.pre_existing && <StatusBadge tone="neutral" className="ml-2">{t('compliance.audit.pre_existing')}</StatusBadge>}</TableCell>
                                        <TableCell>{r.success ? <StatusBadge tone="good">{t('compliance.audit.succeeded')}</StatusBadge> : <StatusBadge tone="critical">{t('compliance.audit.failed')}</StatusBadge>}</TableCell>
                                        <TableCell className="max-w-xs truncate font-mono text-xs">{r.details ? JSON.stringify(r.details) : ''}</TableCell>
                                        <TableCell className="font-mono text-xs" title={r.hash}>{short(r.hash)}</TableCell>
                                    </TableRow>
                                );
                            })}
                        </TableBody>
                    </Table>
                </div>
            )}
            {records.length >= (filter.limit ?? 200) && (
                <Button variant="outline" onClick={() => setFilter({ ...filter, before_seq: records[records.length - 1].seq })}>{t('compliance.audit.older')}</Button>
            )}

            <Dialog open={open !== null} onOpenChange={(o) => { if (!o) setOpen(null); }}>
                <DialogContent className="sm:max-w-2xl">
                    <DialogHeader><DialogTitle>{t('compliance.audit.record')} #{open?.seq}</DialogTitle></DialogHeader>
                    {open && (
                        <div className="space-y-2 text-sm">
                            <div>{fmtTime(open.at)} — {open.username} — {open.action} — {open.ip_address}</div>
                            <pre className="max-h-64 overflow-auto rounded bg-muted p-2 text-xs">{JSON.stringify(open.details ?? {}, null, 2)}</pre>
                            <div className="break-all font-mono text-xs"><span className="text-muted-foreground">prev_hash </span>{open.prev_hash}</div>
                            <div className="break-all font-mono text-xs"><span className="text-muted-foreground">hash </span>{open.hash}</div>
                        </div>
                    )}
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default AuditTrailPage;
