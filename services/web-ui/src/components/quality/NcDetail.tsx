import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, Plus, Trash2 } from '@/components/icons';
import { toast } from 'sonner';
import { qualityApi, DECISIONS, type Decision, type DispositionLine, type NcAction, type NcEvent, type NcStatus, type NonConformity } from '@/api/qualityNc';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { MoreActions } from '@/components/ui/more-actions';
import { NativeSelect } from '@/components/ui/native-select';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { CustomFieldsCard } from '@/components/custom-fields/CustomFieldsCard';
import { canPropose, dispositionCheck, lotPreview, money, ncActions } from '@/lib/qualityNc';
import { showApiError } from '@/lib/api-error-handler';
import { fmtNum, fmtWhen, toLocalInput } from '@/lib/mesFormat';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';
import { Attachments, CapaStatusBadge, DueDate, NcStatusBadge, Part, PersonSelect, SeverityBadge, StepStrip } from './common';
import { DecimalInput } from './DecimalInput';
import { useQualityRole } from './hooks';

const STEPS: NcStatus[] = ['open', 'investigating', 'disposition', 'approved', 'closed'];

/** The events whose name already says the state they lead to. */
const SAYS_STATE = ['create', 'investigate', 'propose', 'approve', 'close', 'cancel'];

/** Asking for the owner and due date (assign) or a note (reject, cancel). */
function ActDialog({ action, nc, onClose }: { action: NcAction; nc: NonConformity; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [owner, setOwner] = useState<number | ''>(nc.owner_id ?? '');
    const [due, setDue] = useState(nc.due_at ? toLocalInput(new Date(nc.due_at)).slice(0, 10) : '');
    const [note, setNote] = useState('');
    const act = useMutation({
        mutationFn: () => qualityApi.act(nc.id, action, {
            note, owner_id: owner || undefined, due_at: due ? new Date(`${due}T23:59:00`).toISOString() : undefined,
        }),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['qnc'] }); qc.invalidateQueries({ queryKey: ['qnc-list'] }); onClose(); },
        onError: (e) => showApiError(e, t('qnc.action_failed')),
    });
    const needsNote = action === 'cancel' || action === 'reject';
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-md">
                <DialogHeader>
                    <DialogTitle>{t(`qnc.act.${action}`)}</DialogTitle>
                    <DialogDescription>{nc.number}, {nc.title}</DialogDescription>
                </DialogHeader>
                {action === 'approve' && <p className="text-sm">{t('qnc.approve_hint')}</p>}
                {action === 'assign' && (
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('qnc.owner')} htmlFor="act-owner"><PersonSelect id="act-owner" value={owner} onChange={setOwner} allowNone={false} /></Field>
                        <Field label={t('qnc.due')} htmlFor="act-due"><Input id="act-due" type="date" value={due} onChange={(e) => setDue(e.target.value)} /></Field>
                    </div>
                )}
                <Field label={needsNote ? t('qnc.why') : t('qnc.note')} htmlFor="act-note" optional={!needsNote} hint={needsNote ? t('qnc.why_hint') : undefined}>
                    <Textarea id="act-note" rows={3} value={note} onChange={(e) => setNote(e.target.value)} />
                </Field>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{action === 'cancel' ? t('common.back') : t('common.cancel')}</Button>
                    <Button disabled={act.isPending || (needsNote && !note.trim()) || (action === 'assign' && !owner)} onClick={() => act.mutate()}
                        variant={action === 'cancel' ? 'destructive' : 'default'}>{t(`qnc.act.${action}`)}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

const LINE = 'sm:grid-cols-[minmax(0,1.3fr)_6.5rem_7.5rem_minmax(0,1.6fr)_2.25rem]';

/** A control of a line: its name above it on a phone, in the head of the columns from there up. */
function Cell({ label, children, className }: { label: string; children: ReactNode; className?: string }) {
    return <label className={cn('grid min-w-0 gap-1', className)}><span className="text-xs text-muted-foreground sm:hidden">{label}</span>{children}</label>;
}

/** The disposition: what is done with each quantity, the cost, and what
 * it will do to the lot. */
export function DispositionEditor({ nc, currency, onDone }: { nc: NonConformity; currency: string; onDone: () => void }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const [lines, setLines] = useState<DispositionLine[]>(() => nc.dispositions?.length
        ? nc.dispositions.map((l) => ({ ...l }))
        : [{ decision: 'scrap', qty: nc.qty_affected, cost: 0 }]);
    const [note, setNote] = useState('');
    const check = dispositionCheck(lines, nc.qty_affected);
    const unread = lines.some((l) => Number.isNaN(l.qty) || Number.isNaN(l.cost));
    const preview = nc.lot_id && !unread ? lotPreview(nc.lot_qty ?? 0, lines) : null;
    const save = useMutation({
        mutationFn: () => qualityApi.propose(nc.id, lines.map((l) => ({ ...l, qty: Number(l.qty) || 0, cost: Number(l.cost) || 0 })), note),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['qnc'] }); qc.invalidateQueries({ queryKey: ['qnc-list'] }); toast.success(t('qnc.proposed')); onDone(); },
        onError: (e) => showApiError(e, t('qnc.propose_failed')),
    });
    const set = (i: number, patch: Partial<DispositionLine>) => setLines((ls) => ls.map((l, j) => (j === i ? { ...l, ...patch } : l)));
    return (
        <div className="space-y-3">
            <div className="space-y-2">
                <div className={cn('hidden gap-2 text-xs font-medium text-muted-foreground sm:grid', LINE)} aria-hidden>
                    <span>{t('qnc.decision')}</span><span>{t('qnc.qty')}</span><span>{t('qnc.cost')}</span><span>{t('qnc.note')}</span><span />
                </div>
                {lines.map((l, i) => (
                    <div key={i} className={cn('grid grid-cols-2 gap-2 border-b pb-3 sm:border-b-0 sm:pb-0', LINE)}>
                        <Cell label={t('qnc.decision')} className="col-span-2 sm:col-span-1">
                            <NativeSelect aria-label={t('qnc.decision')} className="w-full" value={l.decision} onChange={(e) => set(i, { decision: e.target.value as Decision })}>
                                {DECISIONS.map((d) => <option key={d} value={d}>{t(`qnc.decision_name.${d}`)}</option>)}
                            </NativeSelect>
                        </Cell>
                        <Cell label={t('qnc.qty')}>
                            <DecimalInput aria-label={t('qnc.qty')} placeholder="0" value={l.qty} onValueChange={(qty) => set(i, { qty })} />
                        </Cell>
                        <Cell label={t('qnc.cost')}>
                            <DecimalInput aria-label={t('qnc.cost')} value={l.cost} onValueChange={(cost) => set(i, { cost })}
                                placeholder={l.decision === 'scrap' || l.decision === 'return_to_supplier' ? money(l.qty * nc.unit_cost, currency, i18n.language) : '0'} />
                        </Cell>
                        <Cell label={t('qnc.note')} className="max-sm:col-span-2">
                            <Input aria-label={t('qnc.note')} value={l.notes ?? ''} onChange={(e) => set(i, { notes: e.target.value })} />
                        </Cell>
                        {lines.length > 1 && (
                            <IconButton icon={Trash2} label={t('qnc.remove_line')} className="max-sm:col-span-2 max-sm:justify-self-end" onClick={() => setLines((ls) => ls.filter((_, j) => j !== i))} />
                        )}
                    </div>
                ))}
                {unread && <p role="alert" className="text-xs font-medium text-status-critical">{t('tags.problem.bad_number')}</p>}
            </div>
            <div className="flex flex-wrap items-center justify-between gap-2">
                <Button type="button" variant="outline" size="sm" onClick={() => setLines((ls) => [...ls, { decision: 'use_as_is', qty: Math.max(0, check.missing), cost: 0 }])}>
                    <Plus className="size-4" aria-hidden />{t('qnc.add_line')}
                </Button>
                <span className={cn('text-sm', check.ok ? 'text-muted-foreground' : 'font-medium text-status-critical')} role="status">
                    {nc.qty_affected > 0 ? t('qnc.lines_total', { sum: fmtNum(check.sum, 2), qty: fmtNum(nc.qty_affected, 2) }) : t('qnc.lines_free')}
                </span>
            </div>
            {preview && <p className="text-sm">{t('qnc.lot_preview', { lot: nc.lot_code, status: t(`customFields.state.${preview.status}`, { defaultValue: preview.status }) })}</p>}
            <Field label={t('qnc.disposition_note')} htmlFor="disp-note" optional>
                <Textarea id="disp-note" rows={2} value={note} onChange={(e) => setNote(e.target.value)} />
            </Field>
            <div className="flex justify-end gap-2">
                <Button variant="outline" onClick={onDone}>{t('common.cancel')}</Button>
                <Button disabled={!check.ok || unread || save.isPending} onClick={() => save.mutate()}>{t('qnc.propose')}</Button>
            </div>
        </div>
    );
}

function Event({ e }: { e: NcEvent }) {
    const { t } = useTranslation();
    const moved = e.to && e.from !== e.to && !SAYS_STATE.includes(e.action);
    return (
        <li className="grid gap-x-4 py-2 text-sm sm:grid-cols-[11rem_minmax(0,1fr)]">
            <span className="text-muted-foreground">{fmtWhen(e.at)}</span>
            <div className="min-w-0">
                <span className="font-medium">{t(`qnc.event.${e.action}`, { defaultValue: e.action })}</span>
                <span className="text-muted-foreground">, {e.by}</span>
                {moved && <span className="block text-muted-foreground">{t('qnc.event_state', { status: t(`qnc.status.${e.to}`, { defaultValue: e.to }) })}</span>}
                {e.note && <span className="block whitespace-pre-wrap">{e.note}</span>}
            </div>
        </li>
    );
}

/** One NC in full, the content of its dialog: the sheet an auditor knows
 * (number, state, what, where, who, by when), then the steps in order. */
export default function NcDetail({ id, currency = 'EUR' }: { id: number; currency?: string }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const role = useQualityRole();
    const { user } = useAuthStore();
    const { data: nc, isLoading, error, refetch } = useQuery({ queryKey: ['qnc', id], queryFn: () => qualityApi.get(id), refetchInterval: 30_000 });
    const [acting, setActing] = useState<NcAction | null>(null);
    const [disposing, setDisposing] = useState(false);
    const disposition = useRef<HTMLDivElement>(null);
    useEffect(() => {
        if (disposing) disposition.current?.scrollIntoView?.({ block: 'nearest', behavior: 'smooth' });
    }, [disposing]);
    const act = useMutation({
        mutationFn: (a: NcAction) => qualityApi.act(id, a),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['qnc'] }); qc.invalidateQueries({ queryKey: ['qnc-list'] }); },
        onError: (e) => showApiError(e, t('qnc.action_failed')),
    });
    const capa = useMutation({
        mutationFn: () => qualityApi.createCapa({ title: nc?.title ?? '', nc_ids: [id], owner_id: nc?.owner_id ?? null, problem: nc?.description }),
        onSuccess: (c) => { qc.invalidateQueries({ queryKey: ['qnc'] }); toast.success(t('qnc.capa.created', { number: c.number })); },
        onError: (e) => showApiError(e, t('qnc.capa.create_failed')),
    });
    const actions = useMemo(() => (nc ? ncActions(nc, role) : []), [nc, role]);
    if (isLoading || error || !nc) {
        return (
            <>
                <DialogHeader><DialogTitle>{t('qnc.one')}</DialogTitle></DialogHeader>
                {isLoading ? <PageSkeleton variant="form" rows={6} /> : <ErrorState error={error} onRetry={() => void refetch()} />}
            </>
        );
    }
    const lang = i18n.language;
    const has = (a: NcAction) => actions.includes(a);
    const run = (a: NcAction) => (a === 'assign' || a === 'cancel' || a === 'reject' || a === 'approve' ? setActing(a) : act.mutate(a));
    const propose = canPropose(nc, role);
    // The step that carries the record on is the one main button.
    const main: NcAction | 'propose' | null = has('approve') ? 'approve'
        : has('close') && nc.status !== 'open' ? 'close'
            : has('investigate') ? 'investigate'
                : propose && nc.status !== 'disposition' ? 'propose' : null;
    const next = (a: NcAction) => a !== main && has(a) && (
        <Button variant="outline" disabled={act.isPending} onClick={() => run(a)}>{t(`qnc.act.${a}`)}</Button>
    );
    const unassigned = has('assign') && !nc.owner_id;
    const closed = nc.status === 'closed' || nc.status === 'cancelled';
    return (
        <>
            <DialogHeader>
                <DialogTitle className="text-xl">{nc.title}</DialogTitle>
                <DialogDescription>{t('qnc.opened_by', { number: nc.number, who: nc.created_by, at: fmtWhen(nc.created_at) })}</DialogDescription>
            </DialogHeader>
            {nc.status !== 'cancelled' && (
                <StepStrip label={t('qnc.steps')} current={STEPS.indexOf(nc.status)} done={nc.status === 'closed'}
                    steps={STEPS.map((s) => ({ key: s, name: t(`qnc.status.${s}`) }))} />
            )}
            <div className="flex flex-wrap items-center gap-x-5 gap-y-2">
                {nc.status === 'cancelled' && <NcStatusBadge status={nc.status} />}
                <SeverityBadge severity={nc.severity} active={!closed} />
                {nc.occurrences > 1 && <span className="text-sm">{t('qnc.occurrences', { count: nc.occurrences })}</span>}
            </div>
            {nc.overdue && (
                <Alert variant="warning"><AlertTriangle aria-hidden /><AlertDescription>{t('qnc.overdue_hint')}</AlertDescription></Alert>
            )}
            {nc.description && <p className="max-w-[80ch] whitespace-pre-wrap text-sm">{nc.description}</p>}
            <DetailList columns={2} className="border-t">
                <DetailItem label={t('qnc.machine')}>{nc.asset}</DetailItem>
                <DetailItem label={t('qnc.owner')}>{nc.owner}</DetailItem>
                <DetailItem label={t('qnc.order')}>
                    {nc.order_id && <>
                        <Link className="text-primary underline-offset-2 hover:underline" to={`/production-orders/${nc.order_id}`}>{nc.order_code}</Link>
                        {nc.operation_name && <span className="block font-normal text-muted-foreground">{nc.operation_name}</span>}
                    </>}
                </DetailItem>
                <DetailItem label={t('qnc.due')}>{nc.due_at && <DueDate at={nc.due_at} overdue={nc.overdue} />}</DetailItem>
                <DetailItem label={t('qnc.col.lot')}>
                    {nc.lot_code && <>{nc.lot_code}<span className="block font-normal text-muted-foreground">{t(`customFields.state.${nc.lot_status}`, { defaultValue: nc.lot_status })}</span></>}
                </DetailItem>
                <DetailItem label={t('qnc.article')}>{nc.article}</DetailItem>
                <DetailItem label={t('qnc.qty_affected')}>{fmtNum(nc.qty_affected, 2)} <span className="font-normal text-muted-foreground">{nc.uom}</span></DetailItem>
                <DetailItem label={t('qnc.copq')}>{money(nc.cost.total, currency, lang)}</DetailItem>
                <DetailItem label={t('qnc.source_field')}>{t(`qnc.source.${nc.source}`)}</DetailItem>
                {nc.characteristic && <DetailItem label={t('qnc.characteristic')}>{nc.characteristic}</DetailItem>}
                {(nc.supplier || nc.customer) && <DetailItem label={nc.supplier ? t('qnc.supplier') : t('qnc.customer')}>{nc.supplier || nc.customer}</DetailItem>}
            </DetailList>

            <Part id="nc-defects" title={t('qnc.defects')}>
                {nc.defects.length === 0 ? <p className="text-sm text-muted-foreground">{t('qnc.no_defects')}</p> : (
                    <ul className="max-w-xl divide-y text-sm">{nc.defects.map((d) => (
                        <li key={d.defect_id} className="flex items-baseline gap-3 py-1.5">
                            <span className="w-20 shrink-0 font-mono text-xs text-muted-foreground">{d.code}</span>
                            <span className="min-w-0 flex-1">{d.name}</span>
                            <span className="font-medium">{fmtNum(d.qty)} <span className="font-normal text-muted-foreground">{nc.uom}</span></span>
                        </li>
                    ))}</ul>
                )}
            </Part>

            <div ref={disposition}>
                <Part id="nc-disp" title={t('qnc.disposition')} action={propose && !disposing && nc.status === 'disposition' && (
                    <Button size="sm" variant="outline" onClick={() => setDisposing(true)}>{t('qnc.change_disposition')}</Button>
                )}>
                    {disposing ? <DispositionEditor nc={nc} currency={currency} onDone={() => setDisposing(false)} /> : (nc.dispositions ?? []).length === 0 ? (
                        <p className="text-sm text-muted-foreground">{t('qnc.no_disposition')}</p>
                    ) : (
                        <Table>
                            <TableHeader><TableRow>
                                <TableHead>{t('qnc.decision')}</TableHead><TableHead className="text-right">{t('qnc.qty')}</TableHead>
                                <TableHead className="text-right">{t('qnc.cost')}</TableHead><TableHead className="w-1/2">{t('qnc.note')}</TableHead>
                            </TableRow></TableHeader>
                            <TableBody>{(nc.dispositions ?? []).map((l) => (
                                <TableRow key={l.id}>
                                    <TableCell className="font-medium">{t(`qnc.decision_name.${l.decision}`)}</TableCell>
                                    <TableCell className="text-right"><span>{fmtNum(l.qty, 2)} <span className="text-muted-foreground">{nc.uom}</span></span></TableCell>
                                    <TableCell className="text-right">{money(l.cost, currency, lang)}</TableCell>
                                    <TableCell>{l.notes}</TableCell>
                                </TableRow>
                            ))}</TableBody>
                        </Table>
                    )}
                    {nc.approved_at && (
                        <p className="text-sm text-muted-foreground">
                            {t(nc.approval_signature_id ? 'qnc.approved_signed_by' : 'qnc.approved_by', { who: nc.approved_by, at: fmtWhen(nc.approved_at) })}
                        </p>
                    )}
                    {nc.lot_effect && (
                        <p className="text-sm">
                            {t('qnc.lot_effect', { lot: nc.lot_effect.lot_code, before: fmtNum(nc.lot_effect.qty_before, 2), after: fmtNum(nc.lot_effect.qty_after, 2),
                                status: t(`customFields.state.${nc.lot_effect.status_after}`, { defaultValue: nc.lot_effect.status_after }) })}
                            {nc.lot_effect.held && ` ${t('qnc.lot_held')}`}
                        </p>
                    )}
                </Part>
            </div>

            <Part id="nc-att" title={t('qnc.attachments')}>
                <Attachments path={`/nc/${nc.id}`} list={nc.attachments ?? []} queryKey={['qnc', id]} canRemove={(a) => role.manager || a.uploaded_by === user?.username} />
            </Part>

            <Part id="nc-capa" title="CAPA" action={role.manager && (nc.capas ?? []).length === 0 && nc.status !== 'cancelled' && (
                <Button size="sm" variant="outline" disabled={capa.isPending} onClick={() => capa.mutate()}>{t('qnc.capa.open_from_nc')}</Button>
            )}>
                {(nc.capas ?? []).length === 0 ? <p className="text-sm text-muted-foreground">{t('qnc.capa.none_for_nc')}</p> : (
                    <ul className="divide-y text-sm">{(nc.capas ?? []).map((c) => (
                        <li key={c.id} className="flex flex-wrap items-center gap-x-4 gap-y-1 py-1.5">
                            <span className="text-muted-foreground">{c.number}</span>
                            <Link className="min-w-0 flex-1 basis-48 font-medium text-primary underline-offset-2 hover:underline" to={`/quality/capa?capa=${c.id}`}>{c.title}</Link>
                            <CapaStatusBadge status={c.status as Parameters<typeof CapaStatusBadge>[0]['status']} />
                        </li>
                    ))}</ul>
                )}
            </Part>

            <CustomFieldsCard key={`${nc.id}-${nc.status}`} entity="nonconformity" id={nc.id} plain title={t('qnc.custom_fields')} />

            <Part id="nc-hist" title={t('qnc.history')}>
                <ol className="divide-y">{(nc.events ?? []).map((e, i) => <Event key={i} e={e} />)}</ol>
            </Part>

            {!disposing && (main || actions.length > 0) && (
                <DialogFooter className="max-sm:flex-row max-sm:flex-wrap max-sm:[&>button]:flex-1">
                    <div className="flex gap-2 max-sm:order-last sm:mr-auto">
                        {unassigned && next('assign')}
                        <MoreActions actions={[
                            has('assign') && !unassigned && { id: 'assign', label: t('qnc.act.assign'), onSelect: () => run('assign') },
                            has('cancel') && { id: 'cancel', label: t('qnc.act.cancel'), destructive: true, onSelect: () => run('cancel') },
                        ]} />
                    </div>
                    {next('reject')}
                    {next('close')}
                    {propose && main !== 'propose' && nc.status !== 'disposition' && <Button variant="outline" onClick={() => setDisposing(true)}>{t('qnc.dispose')}</Button>}
                    {main && (
                        <Button className="max-sm:order-first max-sm:basis-full" disabled={act.isPending} onClick={() => (main === 'propose' ? setDisposing(true) : run(main))}>
                            {main === 'propose' ? t('qnc.dispose') : t(`qnc.act.${main}`)}
                        </Button>
                    )}
                </DialogFooter>
            )}
            {acting && <ActDialog action={acting} nc={nc} onClose={() => setActing(null)} />}
        </>
    );
}
