import { useMemo, useState } from 'react';
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, ChevronRight, Download, Printer, ScrollText, ShieldAlert } from '@/components/icons';

import { complianceApi, type AuditEntry, type AuditFilter, type VerifyResult } from '@/api/compliance';
import AuditRecordDialog from '@/components/compliance/AuditRecordDialog';
import { auditChange, auditReason, auditSubject, auditValue, recordName } from '@/components/compliance/auditRecord';
import Hash from '@/components/compliance/Hash';
import PrintSheet from '@/components/compliance/PrintSheet';
import { usePrinting } from '@/components/compliance/usePrinting';
import { Field } from '@/components/mes/common';
import { auditActionName } from '@/components/settings/auditActions';
import { Alert } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { DataTablePagination } from '@/components/ui/data-table';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { MoreActions } from '@/components/ui/more-actions';
import { NativeSelect } from '@/components/ui/native-select';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton, QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { InfoTip } from '@/components/verticals/kit';
import { usePagination } from '@/hooks/useDataTable';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';

/** What the server returns at most for one question. */
const PAGE = 200;
const BREAKS = new Set(['hash_mismatch', 'link_mismatch', 'sequence_gap', 'head_mismatch', 'anchor_mismatch', 'unsealed']);

const None = () => <span className="text-muted-foreground">–</span>;

/** Midnight of a day on the clock of who reads; the server takes the end as not included, so "to" is the day after. */
const midnight = (day: string, plus = 0) => {
    const d = new Date(`${day}T00:00:00`);
    d.setDate(d.getDate() + plus);
    return d.toISOString();
};
const forServer = (f: AuditFilter): AuditFilter => ({ ...f, from: f.from && midnight(f.from), to: f.to && midnight(f.to, 1) });

/** The tamper-evident audit trail: the chain's state, the records, verification. */
const AuditTrailPage = () => {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { isAdmin } = useAuthStore();
    const printing = usePrinting();
    const [draft, setDraft] = useState<AuditFilter>({});
    const [filter, setFilter] = useState<AuditFilter>({});
    const [filtersOpen, setFiltersOpen] = useState(false);
    const [open, setOpen] = useState<AuditEntry | null>(null);
    const [verified, setVerified] = useState<VerifyResult | null>(null);
    const { data: status, error: statusError, refetch: refetchStatus } = useQuery({ queryKey: ['audit-status'], queryFn: complianceApi.auditStatus, refetchInterval: 60_000 });
    const list = useInfiniteQuery({
        queryKey: ['audit-records', filter],
        queryFn: ({ pageParam }) => complianceApi.auditRecords({ ...filter, limit: PAGE, before_seq: pageParam }),
        initialPageParam: undefined as number | undefined,
        getNextPageParam: (last) => (last.length >= PAGE ? last[last.length - 1].seq : undefined),
    });
    const records = useMemo(() => list.data?.pages.flat() ?? [], [list.data]);
    const pager = usePagination(records, 50);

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

    const lv = status?.last_verification;
    const last = verified ? { ok: verified.result.ok, at: verified.result.verified_at, n: verified.result.checked, head: verified.result.head_seq, seq: verified.result.broken?.seq, kind: verified.result.broken?.kind }
        : lv ? { ok: lv.ok, at: lv.verified_at, n: lv.checked, head: lv.head_seq, seq: lv.first_broken_seq, kind: lv.reason } : null;
    const since = last && status ? Math.max(0, status.head.seq - last.head) : 0;
    const time = (iso: string) => new Date(iso).toLocaleString(i18n.language, { day: '2-digit', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' });
    const num = (n: number) => n.toLocaleString(i18n.language);
    const broken = last && !last.ok ? t('compliance.audit.first_broken', { seq: last.seq ?? '?', kind: BREAKS.has(last.kind ?? '') ? t(`compliance.audit.break.${last.kind}`) : last.kind ?? '' }) : '';
    const isBroken = (r: AuditEntry) => !!last && !last.ok && last.seq === r.seq;
    const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
    const filtered = Object.values(filter).some(Boolean);
    const dirty = Object.values(draft).some(Boolean);
    const set = (p: AuditFilter) => setDraft({ ...draft, ...p });
    const reset = () => { setDraft({}); setFilter({}); };
    // The codes met so far, so that nobody has to know them by heart.
    const codes = useMemo(() => [...new Set(records.map((r) => r.action))].sort(), [records]);

    const actionName = (r: AuditEntry) => auditActionName(r.action, t) ?? r.action;
    const subject = (r: AuditEntry) => {
        const s = auditSubject(r);
        if (s.name) return s.name;
        return s.id ? (r.action === 'esign.sign' && s.kind ? `${recordName(s.kind, t)} ${s.id}` : t('compliance.audit.id_n', { id: s.id })) : '';
    };
    const row = (r: AuditEntry) => {
        const c = auditChange(r);
        return { subject: subject(r), before: c.before && auditValue(r.action, c.before, t), after: c.after && auditValue(r.action, c.after, t), reason: auditReason(r) };
    };
    const heads = <><TableHead>{t('compliance.audit.subject')}</TableHead><TableHead>{t('compliance.audit.before')}</TableHead><TableHead>{t('compliance.audit.after')}</TableHead><TableHead>{t('compliance.audit.reason')}</TableHead></>;

    return (
        <div className="space-y-6">
            <PageHeader
                title={t('compliance.audit.title')}
                description={t('compliance.audit.subtitle')}
                secondaryActions={<Button variant="outline" onClick={() => exportAudit('csv')}><Download size={16} /> {t('compliance.audit.export_csv')}</Button>}
                actions={<>
                    <Button onClick={() => verify.mutate()} disabled={verify.isPending}>{verify.isPending ? t('compliance.audit.verifying') : t('compliance.audit.verify')}</Button>
                    <MoreActions actions={[
                        { id: 'print', label: t('compliance.print.button'), icon: Printer, onSelect: () => window.setTimeout(() => window.print(), 100) },
                        { id: 'json', label: t('compliance.audit.export_json'), icon: Download, onSelect: () => void exportAudit('jsonl') },
                        isAdmin() && { id: 'anchor', label: t('compliance.audit.anchor_now'), onSelect: () => anchor.mutate(), disabled: anchor.isPending, separatorBefore: true },
                    ]} />
                </>}
            />

            {status?.sealing && <Alert variant="warning"><AlertTriangle /><p>{t('compliance.audit.sealing')}</p></Alert>}

            {!status && statusError ? <ErrorState error={statusError} onRetry={() => void refetchStatus()} className="py-6" /> : !status ? <PageSkeleton variant="form" rows={1} /> : (
                <section className="grid rounded-lg border bg-card max-lg:divide-y lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)] lg:divide-x">
                    <div className={cn('space-y-1 p-4', last && !last.ok && 'bg-status-critical/8')}>
                        <div className="flex items-center gap-1 text-sm text-muted-foreground">{t('compliance.audit.chain_state')}<InfoTip className="-my-1">{t('vx.audit.chain_help')}</InfoTip></div>
                        {!last ? <p className="text-2xl font-semibold">{t('compliance.audit.never_verified')}</p> : last.ok ? (
                            <>
                                <p className="flex items-center gap-2.5 text-2xl font-semibold"><span aria-hidden className="size-3 rounded-full bg-signal-good" />{t('compliance.audit.state_ok')}</p>
                                <p className="text-sm">{t('compliance.audit.checked', { n: num(last.n), at: time(last.at) })}</p>
                                {since > 0 && <p className="text-sm text-muted-foreground">{t('compliance.audit.since', { count: since })}</p>}
                            </>
                        ) : (
                            <div role="alert" className="text-status-critical">
                                <p className="flex items-center gap-2 text-2xl font-semibold"><ShieldAlert size={24} aria-hidden /> {t('compliance.audit.state_broken')}</p>
                                <p className="text-sm font-medium">{broken}</p>
                                <p className="text-sm text-muted-foreground">{time(last.at)}</p>
                            </div>
                        )}
                    </div>
                    <DetailList className="px-4 py-2">
                        <DetailItem label={t('compliance.audit.head')}>
                            {num(status.head.seq)}
                            <span className="block"><Hash value={status.head.hash} full /></span>
                            {!!status.head.purged_through_seq && <span className="block text-xs font-normal text-muted-foreground">{t('compliance.audit.purged', { seq: num(status.head.purged_through_seq) })}</span>}
                        </DetailItem>
                        <DetailItem label={t('compliance.audit.last_anchor')}>{status.last_anchor && t('compliance.audit.anchor_at', { seq: num(status.last_anchor.digest.seq), at: time(status.last_anchor.digest.anchored_at) })}</DetailItem>
                        <DetailItem label={<span className="inline-flex items-center gap-1">{t('compliance.audit.external_copy')}<InfoTip className="-my-1">{status.anchor_dir_configured ? t('compliance.audit.anchor_dir_on') : t('compliance.audit.anchor_dir_off')}</InfoTip></span>}>
                            {status.anchor_dir_configured ? t('compliance.audit.copy_auto') : t('compliance.audit.copy_manual')}
                        </DetailItem>
                        <DetailItem label={t('compliance.audit.key')}><Hash value={status.signing_key.fingerprint} full /></DetailItem>
                    </DetailList>
                </section>
            )}

            <div className="space-y-3">
                <Button variant="outline" className="w-full sm:hidden" aria-expanded={filtersOpen} onClick={() => setFiltersOpen(!filtersOpen)}>{filtersOpen ? t('compliance.audit.filters_hide') : t('compliance.audit.filters_show')}</Button>
                <form className={cn('grid-cols-2 items-end gap-3 sm:flex sm:flex-wrap', filtersOpen ? 'grid' : 'max-sm:hidden')} onSubmit={(e) => { e.preventDefault(); setFilter(forServer(draft)); pager.setPage(0); setFiltersOpen(false); }}>
                    <Field label={t('compliance.audit.search')} className="col-span-2 sm:w-48"><Input value={draft.q ?? ''} onChange={(e) => set({ q: e.target.value })} /></Field>
                    <Field label={t('compliance.audit.action')} className="col-span-2 sm:w-44"><Input list="audit-codes" placeholder={t('compliance.audit.action_hint')} value={draft.action ?? ''} onChange={(e) => set({ action: e.target.value })} /></Field>
                    <datalist id="audit-codes">{codes.map((c) => <option key={c} value={c}>{auditActionName(c, t) ?? c}</option>)}</datalist>
                    <Field label={t('compliance.audit.user')} className="sm:w-32"><Input value={draft.username ?? ''} onChange={(e) => set({ username: e.target.value })} /></Field>
                    <Field label={t('compliance.audit.outcome')} className="sm:w-32">
                        <NativeSelect className="w-full" value={draft.success ?? ''} onChange={(e) => set({ success: e.target.value })}>
                            <option value="">{t('compliance.all')}</option>
                            <option value="true">{t('compliance.audit.succeeded')}</option>
                            <option value="false">{t('compliance.audit.failed')}</option>
                        </NativeSelect>
                    </Field>
                    <Field label={t('compliance.from')} className="sm:w-40"><Input type="date" value={draft.from ?? ''} max={draft.to || undefined} onChange={(e) => set({ from: e.target.value })} /></Field>
                    <Field label={t('compliance.to')} className="sm:w-40"><Input type="date" value={draft.to ?? ''} min={draft.from || undefined} onChange={(e) => set({ to: e.target.value })} /></Field>
                    <Button type="submit" variant="outline">{t('compliance.audit.filter')}</Button>
                    {(dirty || filtered) && <Button type="button" variant="ghost" onClick={reset}>{t('compliance.audit.filter_reset')}</Button>}
                </form>

                <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                    <div className="rounded-lg border bg-card">
                        {records.length === 0 && <EmptyState icon={ScrollText} title={t('compliance.audit.empty')} description={t('vx.audit.empty_hint')}
                            action={filtered && <Button variant="outline" onClick={reset}>{t('compliance.audit.filter_reset')}</Button>} />}

                        <ul className="divide-y sm:hidden">
                            {pager.visible.map((r) => {
                                const c = row(r);
                                return (
                                    <li key={r.id} className={cn(isBroken(r) && 'bg-status-critical/10')}>
                                        <button type="button" onClick={() => setOpen(r)} className="flex min-h-14 w-full items-center gap-3 px-4 py-2 text-left text-sm">
                                            <span className="min-w-0 flex-1">
                                                <span className="flex items-center gap-2"><span className="min-w-0 truncate font-medium">{actionName(r)}</span>{!r.success && <StatusBadge tone="critical">{t('compliance.audit.failed')}</StatusBadge>}</span>
                                                {(c.subject || c.after) && <span className="block truncate">{c.subject}{c.subject && c.after && ': '}{c.before && c.after ? t('compliance.audit.from_to', { from: c.before, to: c.after }) : c.after}</span>}
                                                <span className="flex justify-between gap-3 text-xs text-muted-foreground"><span className="truncate">{r.username || t('auditPage.system')}</span><span className="shrink-0">{time(r.at)}</span></span>
                                            </span>
                                            <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden />
                                        </button>
                                    </li>
                                );
                            })}
                        </ul>

                        {records.length > 0 && (
                            <div className="max-sm:hidden">
                                <Table>
                                    <TableHeader>
                                        <TableRow>
                                            <TableHead className="text-right">{t('compliance.audit.seq')}</TableHead>
                                            <TableHead>{t('compliance.when')}</TableHead>
                                            <TableHead>{t('compliance.audit.user')}</TableHead>
                                            <TableHead>{t('compliance.audit.action')}</TableHead>
                                            {heads}
                                            <TableHead><span className="inline-flex items-center gap-1">{t('vx.audit.hash')}<InfoTip>{t('vx.audit.hash_help')}</InfoTip></span></TableHead>
                                        </TableRow>
                                    </TableHeader>
                                    <TableBody>
                                        {pager.visible.map((r) => {
                                            const c = row(r);
                                            return (
                                                <TableRow key={r.id} className={cn('cursor-pointer', isBroken(r) && 'bg-status-critical/10')} onClick={() => setOpen(r)}>
                                                    <TableCell className="text-right"><button type="button" className="hover:underline" aria-label={t('compliance.audit.record', { seq: r.seq })} onClick={() => setOpen(r)}>{num(r.seq)}</button></TableCell>
                                                    <TableCell className="whitespace-nowrap">{time(r.at)}</TableCell>
                                                    <TableCell className="max-w-36 truncate">{r.username || t('auditPage.system')}</TableCell>
                                                    <TableCell>
                                                        <span className="flex flex-wrap items-center gap-x-2"><span className="font-medium">{actionName(r)}</span>{!r.success && <StatusBadge tone="critical">{t('compliance.audit.failed')}</StatusBadge>}</span>
                                                    </TableCell>
                                                    <TableCell className="max-w-56 truncate" title={c.subject || undefined}>{c.subject || <None />}</TableCell>
                                                    <TableCell className="max-w-36 truncate" title={c.before || undefined}>{c.before || <None />}</TableCell>
                                                    <TableCell className="max-w-36 truncate" title={c.after || undefined}>{c.after || <None />}</TableCell>
                                                    <TableCell className="max-w-44 truncate" title={c.reason || undefined}>{c.reason || <None />}</TableCell>
                                                    <TableCell><Hash value={r.hash} /></TableCell>
                                                </TableRow>
                                            );
                                        })}
                                    </TableBody>
                                </Table>
                            </div>
                        )}
                        {records.length > 0 && <div className="border-t px-3"><DataTablePagination {...pager} more={{ hasMore: !!list.hasNextPage, loadingMore: list.isFetchingNextPage, loadMore: () => void list.fetchNextPage() }} /></div>}
                    </div>
                    {records.length > 0 && <p className="mt-2 text-xs text-muted-foreground">{t('compliance.audit.zone', { zone })}</p>}
                </QueryState>
            </div>

            <AuditRecordDialog record={open} onClose={() => setOpen(null)} />

            {printing && status && (
                <PrintSheet title={t('compliance.audit.title')} facts={[
                    [t('compliance.audit.chain_state'), !last ? t('compliance.audit.never_verified') : last.ok ? `${t('compliance.audit.state_ok')}, ${t('compliance.audit.checked', { n: num(last.n), at: time(last.at) })}` : broken],
                    [t('compliance.audit.head'), `${num(status.head.seq)}, ${status.head.hash}`],
                    [t('compliance.audit.printed_rows'), records.length ? t('compliance.audit.rows_from_to', { from: num(records[records.length - 1].seq), to: num(records[0].seq), n: num(records.length) }) : '0'],
                    [t('compliance.audit.key'), status.signing_key.fingerprint],
                    [t('compliance.audit.times'), zone],
                ]}>
                    <Table>
                        <TableHeader><TableRow><TableHead>{t('compliance.audit.seq')}</TableHead><TableHead>{t('compliance.when')}</TableHead><TableHead>{t('compliance.audit.user')}</TableHead><TableHead>{t('compliance.audit.action')}</TableHead>{heads}<TableHead>{t('vx.audit.hash')}</TableHead></TableRow></TableHeader>
                        <TableBody>
                            {records.map((r) => {
                                const c = row(r);
                                return (
                                    <TableRow key={r.id}>
                                        <TableCell>{r.seq}</TableCell><TableCell className="whitespace-nowrap">{time(r.at)}</TableCell><TableCell>{r.username || t('auditPage.system')}</TableCell>
                                        <TableCell>{actionName(r)}{!r.success && ` (${t('compliance.audit.failed')})`}</TableCell>
                                        <TableCell>{c.subject || '–'}</TableCell><TableCell>{c.before || '–'}</TableCell><TableCell>{c.after || '–'}</TableCell><TableCell>{c.reason || '–'}</TableCell>
                                        <TableCell className="font-mono">{r.hash.slice(0, 16)}</TableCell>
                                    </TableRow>
                                );
                            })}
                        </TableBody>
                    </Table>
                </PrintSheet>
            )}
        </div>
    );
};

export default AuditTrailPage;
