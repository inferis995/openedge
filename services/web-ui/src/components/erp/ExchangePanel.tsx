import { useState } from 'react';
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ArrowLeftRight, CheckCircle2 } from '@/components/icons';
import { mesApi, type Connector, type ErpMessage, type ErpMessageStatus } from '@/api/mes';
import { Field } from '@/components/mes/common';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { SearchInput, Toolbar } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Section } from '@/components/verticals/kit';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { fmtNum, fmtWhen } from '@/lib/mesFormat';
import type { StatusTone } from '@/lib/status';

const TONE: Record<ErpMessageStatus, StatusTone> = { sending: 'info', sent: 'good', refused: 'critical', unknown: 'warning', queued: 'info', handled: 'neutral' };
const STATUSES = Object.keys(TONE) as ErpMessageStatus[];
const PAGE = 50;

const ErrorText = ({ children }: { children: string }) => <p className="mt-1 max-w-96 break-words text-xs text-muted-foreground max-sm:ml-auto">{children}</p>;

/** What was exchanged with the ERP: what is to sort out (open), or everything that was sent. */
export function ExchangePanel({ open, connectors, admin }: { open: boolean; connectors: Connector[]; admin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [connector, setConnector] = useState(0);
    const [status, setStatus] = useState('all');
    const [search, setSearch] = useState('');
    const [settle, setSettle] = useState<ErpMessage | null>(null);
    const [detail, setDetail] = useState<ErpMessage | null>(null);
    const filter = { status: open ? 'open' : status, connector_id: connector || undefined, q: search, limit: PAGE };
    const messages = useInfiniteQuery({
        queryKey: ['mes-erp-messages', filter], initialPageParam: 0, refetchInterval: 30_000,
        queryFn: ({ pageParam }) => mesApi.erpMessages({ ...filter, before: pageParam || undefined }),
        getNextPageParam: (last) => (last.length === PAGE ? last[last.length - 1].id : undefined),
    });
    const refused = useQuery({ queryKey: ['mes-erp-import-errors', connector], queryFn: () => mesApi.erpImportErrors(connector || undefined), enabled: open, refetchInterval: 30_000 });
    const refresh = () => {
        for (const k of ['mes-erp-messages', 'mes-erp-import-errors', 'mes-erp']) void qc.invalidateQueries({ queryKey: [k] });
    };
    const resend = useMutation({
        mutationFn: mesApi.resendErpMessage,
        onSuccess: (m) => {
            if (m.status === 'sent') showApiSuccess(t('erpx.resent', { order: m.order_code }));
            else if (m.status === 'queued' || m.connector_kind === 'csv') showApiSuccess(t('erpx.queued', { order: m.order_code }));
            else showApiError(new Error(m.error), t('erpx.resent_no', { order: m.order_code }));
        },
        onError: (e) => showApiError(e, t('erpx.resend_failed')),
        onSettled: refresh,
    });
    const dismiss = useMutation({ mutationFn: mesApi.dismissErpImportError, onSuccess: refresh, onError: (e) => showApiError(e) });
    const askResend = async (m: ErpMessage) => {
        if (m.status !== 'unknown' || await confirmAction({ title: t('erpx.resend_unknown', { order: m.order_code }), description: t('erpx.resend_unknown_hint'), confirmLabel: t('erpx.resend') })) resend.mutate(m.id);
    };
    const rows = messages.data?.pages.flat() ?? [];
    const notTaken = refused.data ?? [];
    const quantities = (m: ErpMessage) => t('erpx.quantities', { good: fmtNum(m.good), scrap: fmtNum(m.scrap) });

    const list = (
        <QueryState isLoading={messages.isLoading} error={messages.data ? undefined : messages.error} onRetry={() => void messages.refetch()}>
            {rows.length === 0 ? (
                <EmptyState className="rounded-lg border bg-card" icon={open ? CheckCircle2 : ArrowLeftRight} title={t(open ? 'erpx.none_open' : 'erpx.none')} description={t(open ? 'erpx.none_open_hint' : 'erpx.none_hint')} />
            ) : (
                <div className="overflow-hidden rounded-lg border bg-card max-sm:overflow-visible max-sm:border-0 max-sm:bg-transparent">
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('erpx.order')}</TableHead>
                            <TableHead>{t('erpx.message')}</TableHead>
                            <TableHead>{t('erpx.outcome')}</TableHead>
                            <TableHead>{t('erpx.last_try')}</TableHead>
                            <TableHead className="w-0"><span className="sr-only">{t('common.actions')}</span></TableHead>
                        </TableRow></TableHeader>
                        <TableBody>
                            {rows.map((m) => (
                                <TableRow key={m.id}>
                                    <TableCell className="align-top"><div className="min-w-0"><span className="font-medium">{m.order_code}</span>
                                        {m.operation && <p className="text-xs text-muted-foreground">{m.operation}</p>}
                                        {connectors.length > 1 && <p className="text-xs text-muted-foreground">{m.connector}</p>}</div></TableCell>
                                    <TableCell className="align-top"><div className="min-w-0">{t(`erpx.kind.${m.kind}`)}
                                        <p className="text-xs text-muted-foreground">{quantities(m)}</p></div></TableCell>
                                    <TableCell className="align-top"><div className="min-w-0">
                                        <StatusBadge tone={m.reversed ? 'neutral' : TONE[m.status]}>{t(m.reversed ? 'erpx.reversed' : `erpx.status.${m.status}`)}</StatusBadge>
                                        {m.status === 'unknown' ? <ErrorText>{t('erpx.unknown_hint')}</ErrorText> : m.error && m.status !== 'handled' && <ErrorText>{m.error}</ErrorText>}
                                        {m.status === 'handled' && <ErrorText>{[t('erpx.handled_by', { name: m.handled_by }), m.note].filter(Boolean).join('. ')}</ErrorText>}
                                        {m.external_id && <ErrorText>{t('erpx.erp_id', { id: m.external_id })}</ErrorText>}
                                    </div></TableCell>
                                    <TableCell className="align-top"><div>{fmtWhen(m.sent_at)}
                                        {m.attempts > 1 && <p className="text-xs text-muted-foreground">{t('erpx.attempts', { count: m.attempts })}</p>}</div></TableCell>
                                    <TableCell className="align-top"><RowActions label={m.order_code} actions={[
                                        ...(admin && ['refused', 'unknown', 'queued'].includes(m.status) ? [
                                            { id: 'resend', label: t('erpx.resend'), onSelect: () => void askResend(m), disabled: resend.isPending },
                                            { id: 'settle', label: t('erpx.settle'), onSelect: () => setSettle(m) },
                                        ] : []),
                                        { id: 'detail', label: t('erpx.detail'), onSelect: () => setDetail(m) },
                                    ]} /></TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
            )}
            {messages.hasNextPage && <div className="mt-3 flex justify-center"><Button variant="outline" disabled={messages.isFetchingNextPage} onClick={() => void messages.fetchNextPage()}>{t('erpx.more')}</Button></div>}
        </QueryState>
    );

    return (
        <div className="space-y-6">
            <Toolbar>
                <SearchInput value={search} onValueChange={setSearch} placeholder={t('erpx.search')} />
                {connectors.length > 1 && (
                    <NativeSelect aria-label={t('erpx.connector')} value={connector} onChange={(e) => setConnector(Number(e.target.value))}>
                        <option value={0}>{t('erpx.every_connector')}</option>
                        {connectors.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
                    </NativeSelect>
                )}
                {!open && (
                    <NativeSelect aria-label={t('erpx.outcome')} value={status} onChange={(e) => setStatus(e.target.value)}>
                        <option value="all">{t('erpx.every_status')}</option>
                        {STATUSES.map((s) => <option key={s} value={s}>{t(`erpx.status.${s}`)}</option>)}
                    </NativeSelect>
                )}
            </Toolbar>
            {open ? <Section title={t('erpx.out')} description={t('erpx.out_hint')}>{list}</Section> : list}
            {open && (
                <Section title={t('erpx.in')} description={t('erpx.in_hint')}>
                    <QueryState isLoading={refused.isLoading} error={refused.data ? undefined : refused.error} onRetry={() => void refused.refetch()}>
                        {notTaken.length === 0 ? (
                            <EmptyState className="rounded-lg border bg-card" icon={CheckCircle2} title={t('erpx.in_none')} />
                        ) : (
                            <div className="overflow-hidden rounded-lg border bg-card max-sm:overflow-visible max-sm:border-0 max-sm:bg-transparent">
                                <Table>
                                    <TableHeader><TableRow>
                                        <TableHead>{t('erpx.order')}</TableHead><TableHead>{t('erpx.why')}</TableHead><TableHead>{t('erpx.last_time')}</TableHead>
                                        <TableHead className="w-0"><span className="sr-only">{t('common.actions')}</span></TableHead>
                                    </TableRow></TableHeader>
                                    <TableBody>
                                        {notTaken.map((e) => (
                                            <TableRow key={e.id}>
                                                <TableCell className="align-top"><div className="min-w-0"><span className="font-medium">{e.order_code || e.external_ref}</span>
                                                    {connectors.length > 1 && <p className="text-xs text-muted-foreground">{e.connector}</p>}</div></TableCell>
                                                <TableCell className="align-top"><span className="break-words">{e.error}</span></TableCell>
                                                <TableCell className="align-top"><div>{fmtWhen(e.last_at)}<p className="text-xs text-muted-foreground">{t('erpx.times', { count: e.times })}</p></div></TableCell>
                                                <TableCell className="align-top">{admin && <RowActions label={e.order_code || e.external_ref} actions={[
                                                    { id: 'dismiss', label: t('erpx.dismiss'), onSelect: () => dismiss.mutate(e.id) }]} />}</TableCell>
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            </div>
                        )}
                    </QueryState>
                </Section>
            )}
            {settle && <SettleDialog message={settle} onClose={() => setSettle(null)} onDone={refresh} />}
            {detail && (
                <Dialog open onOpenChange={(o) => { if (!o) setDetail(null); }}>
                    <DialogContent className="max-h-[90dvh] max-w-xl overflow-y-auto">
                        <DialogHeader>
                            <DialogTitle>{t('erpx.detail_title', { order: detail.order_code })}</DialogTitle>
                            <DialogDescription>{t('erpx.detail_hint')}</DialogDescription>
                        </DialogHeader>
                        <pre className="overflow-x-auto rounded-md border bg-muted p-3 font-mono text-xs">{JSON.stringify(detail.payload, null, 2)}</pre>
                    </DialogContent>
                </Dialog>
            )}
        </div>
    );
}

function SettleDialog({ message, onClose, onDone }: { message: ErpMessage; onClose: () => void; onDone: () => void }) {
    const { t } = useTranslation();
    const [externalId, setExternalId] = useState('');
    const [note, setNote] = useState('');
    const save = useMutation({
        mutationFn: () => mesApi.settleErpMessage(message.id, { external_id: externalId.trim(), note: note.trim() }),
        onSuccess: onClose, onError: (e) => showApiError(e), onSettled: onDone,
    });
    return (
        <Dialog open onOpenChange={(o) => { if (!o) onClose(); }}>
            <DialogContent className="max-w-md">
                <form className="contents" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
                    <DialogHeader>
                        <DialogTitle>{t('erpx.settle_title', { order: message.order_code })}</DialogTitle>
                        <DialogDescription>{t('erpx.settle_hint', { good: fmtNum(message.good), scrap: fmtNum(message.scrap) })}</DialogDescription>
                    </DialogHeader>
                    <Field label={t('erpx.settle_id')} optional hint={t('erpx.settle_id_hint')}><Input maxLength={200} value={externalId} onChange={(e) => setExternalId(e.target.value)} /></Field>
                    <Field label={t('erpx.settle_note')} optional><Input maxLength={500} value={note} onChange={(e) => setNote(e.target.value)} /></Field>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={save.isPending}>{t('erpx.settle_do')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
